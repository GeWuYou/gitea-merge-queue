package notify_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync"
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
