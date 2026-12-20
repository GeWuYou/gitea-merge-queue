// Package notify delivers asynchronous outbound operational webhook notifications.
package notify

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/GeWuYou/mergerail/internal/domain"
)

const (
	defaultQueueSize   = 64
	defaultHTTPTimeout = 5 * time.Second
	// SignatureHeader is the HTTP header carrying the HMAC-SHA256 payload signature.
	SignatureHeader = "X-MergeRail-Signature-256"
)

// Payload is the JSON body posted to the configured notification webhook endpoint.
type Payload struct {
	Event     string         `json:"event"`
	Timestamp time.Time      `json:"timestamp"`
	Summary   string         `json:"summary"`
	Details   map[string]any `json:"details,omitempty"`
}

// TestResult reports the outcome of a synchronous SendTest probe.
type TestResult struct {
	OK         bool   `json:"ok"`
	StatusCode int    `json:"status_code"`
	LatencyMs  int64  `json:"latency_ms"`
	Error      string `json:"error,omitempty"`
}

type deliveryJob struct {
	targetURL string
	secret    string
	payload   Payload
}

// WebhookNotifier delivers outbound operational webhook notifications asynchronously
// over a bounded queue so scheduler and inbound webhook hot paths are never blocked.
type WebhookNotifier struct {
	client *http.Client
	logger *slog.Logger
	queue  chan deliveryJob

	mu                 sync.RWMutex
	url                string
	secret             string
	events             map[string]bool
	sentUpdateVersions map[string]bool

	startOnce sync.Once
	stopCh    chan struct{}
	stopOnce  sync.Once
}

// NewWebhookNotifier creates an async webhook notifier with a bounded queue and 5s HTTP timeout.
func NewWebhookNotifier(logger *slog.Logger, client *http.Client) *WebhookNotifier {
	return NewWebhookNotifierWithQueue(logger, client, defaultQueueSize)
}

// NewWebhookNotifierWithQueue creates an async webhook notifier with a custom queue size.
func NewWebhookNotifierWithQueue(logger *slog.Logger, client *http.Client, queueSize int) *WebhookNotifier {
	if logger == nil {
		logger = slog.Default()
	}
	if client == nil {
		client = &http.Client{Timeout: defaultHTTPTimeout}
	}
	if queueSize <= 0 {
		queueSize = defaultQueueSize
	}
	return &WebhookNotifier{
		client:             client,
		logger:             logger,
		queue:              make(chan deliveryJob, queueSize),
		events:             make(map[string]bool),
		sentUpdateVersions: make(map[string]bool),
		stopCh:             make(chan struct{}),
	}
}

// Start launches the background delivery goroutine bound to ctx.
func (n *WebhookNotifier) Start(ctx context.Context) {
	n.startOnce.Do(func() {
		go n.worker(ctx)
	})
}

// Close signals the background worker to stop.
func (n *WebhookNotifier) Close() {
	n.stopOnce.Do(func() {
		close(n.stopCh)
	})
}

// ApplySettings updates the active webhook URL, secret, and subscribed events live.
func (n *WebhookNotifier) ApplySettings(s domain.SystemSettings) {
	norm := s.Normalized()
	evMap := make(map[string]bool, len(norm.NotifyEvents))
	for _, ev := range norm.NotifyEvents {
		evMap[ev] = true
	}
	n.mu.Lock()
	n.url = norm.NotifyWebhookURL
	n.secret = norm.NotifyWebhookSecret
	n.events = evMap
	n.mu.Unlock()
}

// Notify enqueues a notification if the webhook URL is configured and event is subscribed.
// It never blocks; if the queue is full it drops the event and logs a warning.
func (n *WebhookNotifier) Notify(event, summary string, details map[string]any) {
	if n == nil {
		return
	}
	ev := strings.ToLower(strings.TrimSpace(event))
	n.mu.Lock()
	targetURL := n.url
	secret := n.secret
	allowed := targetURL != "" && n.events[ev]
	if allowed && ev == domain.NotifyEventUpdateAvailable && details != nil {
		if v, ok := details["version"].(string); ok && strings.TrimSpace(v) != "" {
			if n.sentUpdateVersions[v] {
				n.mu.Unlock()
				return
			}
			n.sentUpdateVersions[v] = true
		}
	}
	n.mu.Unlock()

	if !allowed {
		return
	}

	detailsCopy := make(map[string]any, len(details))
	for k, v := range details {
		detailsCopy[k] = v
	}

	job := deliveryJob{
		targetURL: targetURL,
		secret:    secret,
		payload: Payload{
			Event:     ev,
			Timestamp: time.Now().UTC(),
			Summary:   summary,
			Details:   detailsCopy,
		},
	}

	select {
	case n.queue <- job:
	default:
		n.logger.Warn("notification webhook queue full; dropping event", "event", ev)
	}
}

// SendTest synchronously posts a test notification using the current saved settings.
func (n *WebhookNotifier) SendTest(ctx context.Context) (TestResult, error) {
	if n == nil {
		return TestResult{}, fmt.Errorf("%w: notifier unavailable", domain.ErrInvalidPolicy)
	}
	n.mu.RLock()
	targetURL := n.url
	secret := n.secret
	n.mu.RUnlock()

	if strings.TrimSpace(targetURL) == "" {
		return TestResult{}, fmt.Errorf("%w: notify_webhook_url is not configured", domain.ErrInvalidPolicy)
	}

	job := deliveryJob{
		targetURL: targetURL,
		secret:    secret,
		payload: Payload{
			Event:     "test",
			Timestamp: time.Now().UTC(),
			Summary:   "MergeRail test notification",
			Details: map[string]any{
				"source": "system_settings",
			},
		},
	}
	return n.deliver(ctx, job), nil
}

// SignBody returns "sha256=<hex>" HMAC-SHA256 signature for body and secret.
func SignBody(body []byte, secret string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

func (n *WebhookNotifier) worker(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-n.stopCh:
			return
		case job := <-n.queue:
			res := n.deliver(ctx, job)
			if !res.OK {
				n.logger.Warn("notification webhook delivery failed",
					"event", job.payload.Event,
					"status_code", res.StatusCode,
					"latency_ms", res.LatencyMs,
					"error", res.Error,
				)
			}
		}
	}
}

func (n *WebhookNotifier) deliver(ctx context.Context, job deliveryJob) TestResult {
	start := time.Now()
	body, err := json.Marshal(job.payload)
	if err != nil {
		return TestResult{OK: false, LatencyMs: time.Since(start).Milliseconds(), Error: err.Error()}
	}

	reqCtx, cancel := context.WithTimeout(ctx, defaultHTTPTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, job.targetURL, bytes.NewReader(body))
	if err != nil {
		return TestResult{OK: false, LatencyMs: time.Since(start).Milliseconds(), Error: err.Error()}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "MergeRail-Notifier/1.0")
	req.Header.Set("X-MergeRail-Event", job.payload.Event)
	if job.secret != "" {
		req.Header.Set(SignatureHeader, SignBody(body, job.secret))
	}

	resp, err := n.client.Do(req)
	latency := time.Since(start).Milliseconds()
	if err != nil {
		return TestResult{OK: false, LatencyMs: latency, Error: err.Error()}
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return TestResult{
			OK:         false,
			StatusCode: resp.StatusCode,
			LatencyMs:  latency,
			Error:      fmt.Sprintf("webhook returned HTTP %d", resp.StatusCode),
		}
	}
	return TestResult{
		OK:         true,
		StatusCode: resp.StatusCode,
		LatencyMs:  latency,
	}
}
