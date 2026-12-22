package railclient

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const (
	defaultStreamInitialBackoff = 250 * time.Millisecond
	defaultStreamMaxBackoff     = 5 * time.Second
	maxSSEEventDataBytes        = 1 << 20 // 1 MiB safety cap per frame
)

// SSEEvent represents a single decoded Server-Sent Events frame from GET /api/v1/stream.
type SSEEvent struct {
	ID     string   `json:"id,omitempty"`
	Event  string   `json:"event"`
	Data   string   `json:"data"`
	Topics []string `json:"topics,omitempty"`
}

// HasTopic reports whether the SSE event applies to topic (case-insensitive).
// An invalidate frame with an empty topics list is treated as a global invalidation.
func (e SSEEvent) HasTopic(topic string) bool {
	target := strings.TrimSpace(topic)
	if target == "" {
		return false
	}
	if len(e.Topics) == 0 && strings.EqualFold(strings.TrimSpace(e.Event), "invalidate") {
		return true
	}
	for _, t := range e.Topics {
		if strings.EqualFold(strings.TrimSpace(t), target) {
			return true
		}
	}
	return false
}

// StreamOptions configures GET /api/v1/stream subscription and reconnect behavior.
type StreamOptions struct {
	InitialBackoff time.Duration
	MaxBackoff     time.Duration
	OnError        func(error)
}

func (o StreamOptions) normalized() StreamOptions {
	if o.InitialBackoff <= 0 {
		o.InitialBackoff = defaultStreamInitialBackoff
	}
	if o.MaxBackoff <= 0 {
		o.MaxBackoff = defaultStreamMaxBackoff
	}
	if o.MaxBackoff < o.InitialBackoff {
		o.MaxBackoff = o.InitialBackoff
	}
	return o
}

// SubscribeStream subscribes to GET /api/v1/stream and emits decoded SSE frames until ctx is cancelled.
// Transient network, EOF, and 5xx errors trigger bounded exponential backoff reconnects while ctx is active.
// Non-retryable HTTP auth/permission/not-found errors are reported to opts.OnError and close the stream cleanly.
func (c *Client) SubscribeStream(ctx context.Context, opts StreamOptions) <-chan SSEEvent {
	cfg := opts.normalized()
	ch := make(chan SSEEvent, 16)
	go c.runStreamLoop(ctx, cfg, ch)
	return ch
}

func (c *Client) runStreamLoop(ctx context.Context, cfg StreamOptions, ch chan<- SSEEvent) {
	defer close(ch)
	streamClient := c.streamHTTPClient()
	backoff := cfg.InitialBackoff

	for {
		if ctx.Err() != nil {
			return
		}
		resp, err := c.openStream(ctx, streamClient)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			reportStreamErr(cfg.OnError, err)
			if isPermanentStreamError(err) {
				return
			}
			if !sleepWithContext(ctx, backoff) {
				return
			}
			backoff = nextBackoff(backoff, cfg.MaxBackoff)
			continue
		}

		// Reset backoff once a valid 200 stream connection is established.
		backoff = cfg.InitialBackoff
		readErr := consumeSSEBody(ctx, resp.Body, ch)
		_ = resp.Body.Close()

		if ctx.Err() != nil {
			return
		}
		if readErr != nil {
			reportStreamErr(cfg.OnError, readErr)
		}
		if !sleepWithContext(ctx, backoff) {
			return
		}
		backoff = nextBackoff(backoff, cfg.MaxBackoff)
	}
}

func (c *Client) streamHTTPClient() *http.Client {
	if c.httpClient == nil {
		return &http.Client{Timeout: 0}
	}
	cloned := *c.httpClient
	cloned.Timeout = 0
	return &cloned
}

func (c *Client) openStream(ctx context.Context, streamClient *http.Client) (*http.Response, error) {
	if c.needsProactiveRefresh() {
		if _, err := c.refreshCLISession(ctx, ""); err != nil && c.isAccessTokenMissingOrExpired() {
			return nil, err
		}
	}

	bearer := c.currentBearerToken()
	resp, err := c.doStreamRequest(ctx, streamClient, bearer)
	if err == nil {
		return resp, nil
	}

	var apiErr *APIError
	if errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusUnauthorized && c.canRefreshCLI() {
		refreshed, rErr := c.refreshCLISession(ctx, bearer)
		if rErr != nil {
			return nil, rErr
		}
		if refreshed {
			return c.doStreamRequest(ctx, streamClient, c.currentBearerToken())
		}
	}
	return nil, err
}

func (c *Client) doStreamRequest(ctx context.Context, streamClient *http.Client, bearer string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/api/v1/stream", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("Cache-Control", "no-cache")
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	resp, err := streamClient.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		_ = resp.Body.Close()
		return nil, parseAPIError(resp.StatusCode, raw)
	}
	return resp, nil
}

type sseFrameBuilder struct {
	id        string
	event     string
	dataLines []string
	dataBytes int
}

func (b *sseFrameBuilder) reset() {
	b.id = ""
	b.event = ""
	b.dataLines = b.dataLines[:0]
	b.dataBytes = 0
}

func (b *sseFrameBuilder) hasPayload() bool {
	return b.event != "" || len(b.dataLines) > 0
}

func (b *sseFrameBuilder) build() SSEEvent {
	evName := b.event
	if evName == "" {
		evName = "message"
	}
	data := strings.Join(b.dataLines, "\n")
	ev := SSEEvent{
		ID:    b.id,
		Event: evName,
		Data:  data,
	}
	if strings.TrimSpace(data) != "" {
		var payload struct {
			Topics []string `json:"topics"`
		}
		if json.Unmarshal([]byte(data), &payload) == nil && len(payload.Topics) > 0 {
			ev.Topics = payload.Topics
		}
	}
	return ev
}

func (b *sseFrameBuilder) applyLine(line string) error {
	if strings.HasPrefix(line, ":") {
		return nil
	}
	field, value, hasColon := strings.Cut(line, ":")
	if hasColon && strings.HasPrefix(value, " ") {
		value = value[1:]
	}
	switch field {
	case "event":
		b.event = strings.TrimSpace(value)
	case "id":
		if !strings.ContainsRune(value, '\x00') {
			b.id = value
		}
	case "data":
		b.dataBytes += len(value) + 1
		if b.dataBytes > maxSSEEventDataBytes {
			return fmt.Errorf("SSE frame data exceeds %d bytes", maxSSEEventDataBytes)
		}
		b.dataLines = append(b.dataLines, value)
	}
	return nil
}

func consumeSSEBody(ctx context.Context, body io.Reader, ch chan<- SSEEvent) error {
	reader := bufio.NewReaderSize(body, 32*1024)
	var frame sseFrameBuilder

	for {
		line, err := reader.ReadString('\n')
		if len(line) > 0 {
			if pErr := processSSELine(ctx, line, &frame, ch); pErr != nil {
				return pErr
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return io.ErrUnexpectedEOF
			}
			return err
		}
	}
}

func processSSELine(ctx context.Context, rawLine string, frame *sseFrameBuilder, ch chan<- SSEEvent) error {
	trimmed := strings.TrimRight(rawLine, "\r\n")
	if trimmed != "" {
		return frame.applyLine(trimmed)
	}
	if !frame.hasPayload() {
		return nil
	}
	ev := frame.build()
	frame.reset()
	select {
	case ch <- ev:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func isPermanentStreamError(err error) bool {
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		return false
	}
	switch apiErr.StatusCode {
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusMethodNotAllowed:
		return true
	default:
		return false
	}
}

func reportStreamErr(fn func(error), err error) {
	if fn != nil && err != nil {
		fn(err)
	}
}

func nextBackoff(current, limit time.Duration) time.Duration {
	next := current * 2
	if next > limit {
		return limit
	}
	return next
}

func sleepWithContext(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}
