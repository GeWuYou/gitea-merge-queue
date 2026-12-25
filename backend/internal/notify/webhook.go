// Package notify delivers asynchronous outbound operational webhook notifications.
package notify

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/GeWuYou/mergerail/internal/domain"
)

const (
	defaultQueueSize   = 64
	defaultHTTPTimeout = 5 * time.Second
	defaultMaxAttempts = 3
	defaultRetryBase   = 200 * time.Millisecond
	// SignatureHeader is the HTTP header carrying the HMAC-SHA256 payload signature.
	SignatureHeader = "X-MergeRail-Signature-256"
)

var (
	errBlockedWebhookTarget = errors.New("notification webhook target is blocked")
	linkLocalIPv4Prefix     = netip.MustParsePrefix("169.254.0.0/16")
	linkLocalIPv6Prefix     = netip.MustParsePrefix("fe80::/10")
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

	startOnce      sync.Once
	stopCh         chan struct{}
	stopOnce       sync.Once
	wg             sync.WaitGroup
	retryBaseDelay time.Duration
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
	hardened := hardenHTTPClient(client)
	if queueSize <= 0 {
		queueSize = defaultQueueSize
	}
	return &WebhookNotifier{
		client:             hardened,
		logger:             logger,
		queue:              make(chan deliveryJob, queueSize),
		events:             make(map[string]bool),
		sentUpdateVersions: make(map[string]bool),
		stopCh:             make(chan struct{}),
		retryBaseDelay:     defaultRetryBase,
	}
}

func hardenHTTPClient(client *http.Client) *http.Client {
	noRedirect := func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	if client != nil {
		cp := *client
		cp.CheckRedirect = noRedirect
		return &cp
	}
	dialer := &net.Dialer{
		Timeout:   3 * time.Second,
		KeepAlive: 30 * time.Second,
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.DialContext = safeDialContext(dialer)
	return &http.Client{
		Timeout:       defaultHTTPTimeout,
		Transport:     tr,
		CheckRedirect: noRedirect,
	}
}

func safeDialContext(dialer *net.Dialer) func(ctx context.Context, network, addr string) (net.Conn, error) {
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, err
		}
		if ip, parseErr := netip.ParseAddr(host); parseErr == nil {
			if isBlockedTargetAddr(ip) {
				return nil, fmt.Errorf("%w: link-local or metadata IP %s", errBlockedWebhookTarget, ip)
			}
			return dialer.DialContext(ctx, network, addr)
		}
		ips, err := resolveSafeTargetIPs(ctx, host)
		if err != nil {
			return nil, err
		}
		return dialResolvedIPs(ctx, dialer, network, port, ips)
	}
}

func resolveSafeTargetIPs(ctx context.Context, host string) ([]netip.Addr, error) {
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return nil, err
	}
	if len(ips) == 0 {
		return nil, fmt.Errorf("no IP addresses resolved for %q", host)
	}
	for _, ip := range ips {
		if isBlockedTargetAddr(ip) {
			return nil, fmt.Errorf("%w: host %q resolved to link-local or metadata IP %s", errBlockedWebhookTarget, host, ip)
		}
	}
	return ips, nil
}

func dialResolvedIPs(ctx context.Context, dialer *net.Dialer, network, port string, ips []netip.Addr) (net.Conn, error) {
	var lastErr error
	for _, ip := range ips {
		conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
		if err == nil {
			return conn, nil
		}
		lastErr = err
	}
	return nil, lastErr
}

func isBlockedTargetAddr(addr netip.Addr) bool {
	if !addr.IsValid() {
		return true
	}
	norm := addr.WithZone("").Unmap()
	return linkLocalIPv4Prefix.Contains(norm) ||
		linkLocalIPv6Prefix.Contains(norm) ||
		norm.IsLinkLocalUnicast() ||
		norm.IsLinkLocalMulticast()
}

func validateTargetURL(rawURL string) error {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return fmt.Errorf("invalid notification webhook url: %w", err)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return fmt.Errorf("%w: unsupported scheme %q", errBlockedWebhookTarget, u.Scheme)
	}
	host := strings.TrimSpace(u.Hostname())
	if host == "" {
		return fmt.Errorf("%w: missing host", errBlockedWebhookTarget)
	}
	if ip, err := netip.ParseAddr(host); err == nil && isBlockedTargetAddr(ip) {
		return fmt.Errorf("%w: link-local or metadata IP %s", errBlockedWebhookTarget, ip)
	}
	return nil
}

// Start launches the background delivery goroutine bound to ctx.
func (n *WebhookNotifier) Start(ctx context.Context) {
	n.startOnce.Do(func() {
		n.wg.Add(1)
		go func() {
			defer n.wg.Done()
			n.worker(ctx)
		}()
	})
}

// Close signals the background worker to stop.
func (n *WebhookNotifier) Close() {
	n.stopOnce.Do(func() {
		close(n.stopCh)
	})
}

// Wait signals the background worker to stop and waits for any in-flight delivery
// to finish cleanly until ctx expires.
func (n *WebhookNotifier) Wait(ctx context.Context) error {
	n.Close()
	done := make(chan struct{})
	go func() {
		n.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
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
		default:
		}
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
	if err := validateTargetURL(job.targetURL); err != nil {
		return TestResult{OK: false, LatencyMs: time.Since(start).Milliseconds(), Error: err.Error()}
	}
	body, err := json.Marshal(job.payload)
	if err != nil {
		return TestResult{OK: false, LatencyMs: time.Since(start).Milliseconds(), Error: err.Error()}
	}

	var last TestResult
	baseDelay := n.retryBaseDelay
	if baseDelay <= 0 {
		baseDelay = defaultRetryBase
	}
	for attempt := range defaultMaxAttempts {
		res, retryable := n.deliverAttempt(ctx, job, body, start)
		if res.OK || !retryable || attempt == defaultMaxAttempts-1 || ctx.Err() != nil {
			return res
		}
		last = res
		backoff := baseDelay * time.Duration(1<<attempt)
		timer := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
			timer.Stop()
			last.LatencyMs = time.Since(start).Milliseconds()
			return last
		case <-timer.C:
		}
	}
	return last
}

func (n *WebhookNotifier) deliverAttempt(ctx context.Context, job deliveryJob, body []byte, start time.Time) (TestResult, bool) {
	reqCtx, cancel := context.WithTimeout(ctx, defaultHTTPTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, job.targetURL, bytes.NewReader(body))
	if err != nil {
		return TestResult{OK: false, LatencyMs: time.Since(start).Milliseconds(), Error: err.Error()}, false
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
		retryable := !errors.Is(err, errBlockedWebhookTarget) && ctx.Err() == nil
		return TestResult{OK: false, LatencyMs: latency, Error: err.Error()}, retryable
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))

	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return TestResult{
			OK:         true,
			StatusCode: resp.StatusCode,
			LatencyMs:  latency,
		}, false
	}
	retryable := resp.StatusCode >= 500 && resp.StatusCode <= 599
	return TestResult{
		OK:         false,
		StatusCode: resp.StatusCode,
		LatencyMs:  latency,
		Error:      fmt.Sprintf("webhook returned HTTP %d", resp.StatusCode),
	}, retryable
}
