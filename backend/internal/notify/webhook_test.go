package notify_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/notify"
)

func TestWebhookNotifierHMACFilteringDedupAndSendTest(t *testing.T) {
	var mu sync.Mutex
	type receivedReq struct {
		sig     string
		event   string
		body    []byte
		payload notify.Payload
	}
	var received []receivedReq

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var p notify.Payload
		_ = json.Unmarshal(raw, &p)
		mu.Lock()
		received = append(received, receivedReq{
			sig:     r.Header.Get(notify.SignatureHeader),
			event:   r.Header.Get("X-MergeRail-Event"),
			body:    raw,
			payload: p,
		})
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	n := notify.NewWebhookNotifier(logger, srv.Client())

	// Unconfigured URL returns ErrInvalidPolicy on SendTest.
	if _, err := n.SendTest(context.Background()); !errors.Is(err, domain.ErrInvalidPolicy) {
		t.Fatalf("expected ErrInvalidPolicy when URL unset, got %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	n.Start(ctx)
	defer n.Close()

	s := domain.DefaultSystemSettings()
	s.NotifyWebhookURL = srv.URL
	s.NotifyWebhookSecret = "test-hmac-key"
	s.NotifyEvents = []string{domain.NotifyEventPREjected, domain.NotifyEventUpdateAvailable}
	n.ApplySettings(s)

	// SendTest verifies HMAC header & 200 status.
	res, err := n.SendTest(context.Background())
	if err != nil {
		t.Fatalf("SendTest failed: %v", err)
	}
	if !res.OK || res.StatusCode != http.StatusOK {
		t.Fatalf("unexpected SendTest result: %+v", res)
	}

	// Unsubscribed event should be filtered out.
	n.Notify(domain.NotifyEventBatchFallback, "filtered", map[string]any{"batch_id": 1})

	// Subscribed event delivered asynchronously.
	n.Notify(domain.NotifyEventPREjected, "PR #42 ejected", map[string]any{"pr_number": 42})

	// update_available deduplicated per version.
	n.Notify(domain.NotifyEventUpdateAvailable, "v1.2.3 available", map[string]any{"version": "1.2.3"})
	n.Notify(domain.NotifyEventUpdateAvailable, "v1.2.3 duplicate", map[string]any{"version": "1.2.3"})
	n.Notify(domain.NotifyEventUpdateAvailable, "v1.2.4 available", map[string]any{"version": "1.2.4"})

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		cnt := len(received)
		mu.Unlock()
		if cnt >= 4 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond)

	mu.Lock()
	defer mu.Unlock()
	// Expected: 1 test + 1 pr_ejected + 2 unique update_available = 4 total.
	if len(received) != 4 {
		t.Fatalf("expected 4 delivered webhooks, got %d: %+v", len(received), received)
	}
	for _, r := range received {
		expectedSig := notify.SignBody(r.body, "test-hmac-key")
		if r.sig != expectedSig {
			t.Fatalf("HMAC mismatch for event %s: got %q want %q", r.event, r.sig, expectedSig)
		}
		if r.event == domain.NotifyEventBatchFallback {
			t.Fatal("unsubscribed batch_fallback should not have been sent")
		}
	}
}

func TestWebhookNotifierQueueFullNeverBlocks(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	// Do not start worker so bounded queue fills immediately; Notify must remain non-blocking.
	n := notify.NewWebhookNotifierWithQueue(logger, nil, 2)
	s := domain.DefaultSystemSettings()
	s.NotifyWebhookURL = "https://hooks.example.invalid/drop"
	s.NotifyEvents = []string{domain.NotifyEventPREjected}
	n.ApplySettings(s)

	done := make(chan struct{})
	go func() {
		for i := range 20 {
			n.Notify(domain.NotifyEventPREjected, "burst", map[string]any{"i": i})
		}
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(500 * time.Millisecond):
		t.Fatal("Notify blocked when queue was full")
	}
}

func TestWebhookNotifierBlocksRedirects(t *testing.T) {
	var targetHits atomic.Int32
	targetSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		targetHits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer targetSrv.Close()

	var redirectHits atomic.Int32
	redirectSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		redirectHits.Add(1)
		http.Redirect(w, r, targetSrv.URL+"/secret", http.StatusFound)
	}))
	defer redirectSrv.Close()

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	n := notify.NewWebhookNotifier(logger, redirectSrv.Client())
	s := domain.DefaultSystemSettings()
	s.NotifyWebhookURL = redirectSrv.URL
	s.NotifyEvents = []string{domain.NotifyEventPREjected}
	n.ApplySettings(s)

	res, err := n.SendTest(context.Background())
	if err != nil {
		t.Fatalf("SendTest returned unexpected error: %v", err)
	}
	if res.OK || res.StatusCode != http.StatusFound {
		t.Fatalf("expected non-followed 302 failure, got %+v", res)
	}
	if got := targetHits.Load(); got != 0 {
		t.Fatalf("redirect target must never be contacted, got %d hits", got)
	}
	if got := redirectHits.Load(); got != 1 {
		t.Fatalf("3xx response must not be retried, got %d hits", got)
	}
}

func TestWebhookNotifierBlocksLinkLocalAndMetadataIPs(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	n := notify.NewWebhookNotifier(logger, nil)

	for _, rawURL := range []string{
		"http://169.254.169.254/latest/meta-data/",
		"http://169.254.0.1/hook",
		"http://[fe80::1]/hook",
		"http://[::ffff:169.254.169.254]/hook",
	} {
		s := domain.DefaultSystemSettings()
		s.NotifyWebhookURL = rawURL
		n.ApplySettings(s)

		res, err := n.SendTest(context.Background())
		if err != nil {
			t.Fatalf("SendTest(%s) returned err: %v", rawURL, err)
		}
		if res.OK || !strings.Contains(strings.ToLower(res.Error), "blocked") {
			t.Fatalf("expected %s to be blocked, got %+v", rawURL, res)
		}
	}
}

func TestWebhookNotifierRetriesTransient5xxAndRespectsContext(t *testing.T) {
	var attempts atomic.Int32
	flakySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		n := attempts.Add(1)
		if n < 3 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer flakySrv.Close()

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	n := notify.NewWebhookNotifier(logger, flakySrv.Client())
	s := domain.DefaultSystemSettings()
	s.NotifyWebhookURL = flakySrv.URL
	n.ApplySettings(s)

	res, err := n.SendTest(context.Background())
	if err != nil {
		t.Fatalf("SendTest failed: %v", err)
	}
	if !res.OK || res.StatusCode != http.StatusOK || attempts.Load() != 3 {
		t.Fatalf("expected success on 3rd attempt, got res=%+v attempts=%d", res, attempts.Load())
	}

	// Permanent 502 stops at 3 attempts.
	var always502 atomic.Int32
	badSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		always502.Add(1)
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer badSrv.Close()

	s.NotifyWebhookURL = badSrv.URL
	n.ApplySettings(s)
	res, err = n.SendTest(context.Background())
	if err != nil {
		t.Fatalf("SendTest 502 err: %v", err)
	}
	if res.OK || res.StatusCode != http.StatusBadGateway || always502.Load() != 3 {
		t.Fatalf("expected 3 bounded retries on 502, got res=%+v attempts=%d", res, always502.Load())
	}

	// Context cancellation aborts retry backoff promptly.
	var cancelHits atomic.Int32
	cancelCtx, cancel := context.WithCancel(context.Background())
	cancelSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		cancelHits.Add(1)
		cancel()
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer cancelSrv.Close()

	s.NotifyWebhookURL = cancelSrv.URL
	n.ApplySettings(s)
	res, err = n.SendTest(cancelCtx)
	if err != nil {
		t.Fatalf("SendTest cancelled err: %v", err)
	}
	if res.OK || cancelHits.Load() != 1 {
		t.Fatalf("expected cancelled context to stop after 1 attempt, got res=%+v hits=%d", res, cancelHits.Load())
	}
}

func TestWebhookNotifierWaitDrainsInFlightDelivery(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		close(started)
		<-release
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	n := notify.NewWebhookNotifier(logger, srv.Client())
	s := domain.DefaultSystemSettings()
	s.NotifyWebhookURL = srv.URL
	s.NotifyEvents = []string{domain.NotifyEventPREjected}
	n.ApplySettings(s)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	n.Start(ctx)
	n.Notify(domain.NotifyEventPREjected, "in-flight", nil)

	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("in-flight delivery did not start")
	}

	waitDone := make(chan error, 1)
	go func() {
		wCtx, wCancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer wCancel()
		waitDone <- n.Wait(wCtx)
	}()

	select {
	case err := <-waitDone:
		t.Fatalf("Wait returned while HTTP delivery was still in flight: %v", err)
	case <-time.After(50 * time.Millisecond):
	}

	close(release)
	select {
	case err := <-waitDone:
		if err != nil {
			t.Fatalf("Wait failed: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Wait timed out after releasing delivery")
	}
}
