package railclient

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/GeWuYou/mergerail/internal/api/generated"
)

func TestSubscribeStreamParsesFramesLargeLinesAndReconnects(t *testing.T) {
	var attempts atomic.Int32
	largeValue := strings.Repeat("x", 80*1024)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/stream" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Authorization") != "Bearer mrk_stream_tok" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if !strings.Contains(r.Header.Get("Accept"), "text/event-stream") {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		flusher, ok := w.(http.Flusher)
		if !ok {
			http.Error(w, "no flusher", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
		w.WriteHeader(http.StatusOK)

		n := attempts.Add(1)
		if n == 1 {
			_, _ = fmt.Fprint(w, ": heartbeat comment\n")
			_, _ = fmt.Fprint(w, "id: evt-1\nevent: connected\ndata: {\"topics\":[\"queues\",\"overview\"]}\n\n")
			flusher.Flush()
			// Drop connection to verify reconnect with backoff.
			return
		}
		_, _ = fmt.Fprintf(w, "id: evt-2\nevent: invalidate\ndata: {\"topics\":[\"queues\"],\"pad\":%q}\n\n", largeValue)
		flusher.Flush()
		<-r.Context().Done()
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	var errCount atomic.Int32
	cli := New(srv.URL, "mrk_stream_tok", srv.Client())
	ch := cli.SubscribeStream(ctx, StreamOptions{
		InitialBackoff: 15 * time.Millisecond,
		MaxBackoff:     50 * time.Millisecond,
		OnError: func(error) {
			errCount.Add(1)
		},
	})

	ev1 := <-ch
	if ev1.Event != "connected" || ev1.ID != "evt-1" || !ev1.HasTopic("queues") || !ev1.HasTopic("overview") {
		t.Fatalf("unexpected first SSE frame: %+v", ev1)
	}
	ev2 := <-ch
	if ev2.Event != "invalidate" || ev2.ID != "evt-2" || !ev2.HasTopic("queues") || len(ev2.Data) < len(largeValue) {
		t.Fatalf("unexpected second SSE frame: event=%q id=%q topics=%v dataLen=%d", ev2.Event, ev2.ID, ev2.Topics, len(ev2.Data))
	}
	if errCount.Load() == 0 {
		t.Fatalf("expected reconnect error callback to fire after EOF")
	}
	cancel()
	for range ch {
	}
}

func TestWaitPRImmediateMergedAndEjectedWithFailedJobs(t *testing.T) {
	var streamHits atomic.Int32
	ejectCat := generated.EjectCategory("ci_failed")
	lastErr := "CI check unit-tests failed"
	jobURL := "https://forge.example/acme/app/actions/runs/9"
	logTail := "FAIL TestCheckout\nexpected 200 got 500"

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/stream":
			streamHits.Add(1)
			w.WriteHeader(http.StatusServiceUnavailable)
		case "/api/v1/queues/acme/app":
			_ = json.NewEncoder(w).Encode(generated.RepoQueueView{RepoFullName: "acme/app", Items: []generated.QueueItem{}})
		case "/api/v1/queues/history":
			_ = json.NewEncoder(w).Encode(generated.QueueHistoryResponse{
				Items: []generated.QueueHistoryItem{
					{
						ID:            "0195b4e2-3d9a-7000-8000-000000000401",
						RepoFullName:  "acme/app",
						PrNumber:      10,
						Title:         "Add feature",
						State:         generated.QueueStateMERGED,
						MergedByQueue: true,
					},
					{
						ID:            "0195b4e2-3d9a-7000-8000-000000000402",
						RepoFullName:  "acme/app",
						PrNumber:      11,
						Title:         "Broken PR",
						State:         generated.QueueStateEJECTED,
						EjectCategory: &ejectCat,
						LastError:     &lastErr,
					},
				},
				Total: 2,
			})
		case "/api/v1/queues/acme/app/items/10/diagnostics":
			_ = json.NewEncoder(w).Encode(generated.QueueItemDiagnostics{
				AttemptID:    "0195b4e2-3d9a-7000-8000-000000000401",
				RepoFullName: "acme/app",
				PrNumber:     10,
				State:        generated.QueueStateMERGED,
				Reason:       generated.QueueDiagnosticReasonMerged,
				NextAction:   generated.None,
			})
		case "/api/v1/queues/acme/app/items/11/diagnostics":
			jobs := []generated.FailedJobSummary{{
				ID:         99,
				Name:       "unit-tests",
				Conclusion: "failure",
				URL:        &jobURL,
				LogTail:    &logTail,
			}}
			_ = json.NewEncoder(w).Encode(generated.QueueItemDiagnostics{
				AttemptID:    "0195b4e2-3d9a-7000-8000-000000000402",
				RepoFullName: "acme/app",
				PrNumber:     11,
				State:        generated.QueueStateEJECTED,
				Reason:       generated.QueueDiagnosticReasonCiFailed,
				NextAction:   generated.InspectCi,
				FailedJobs:   &jobs,
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	cli := New(srv.URL, "mrk_test", srv.Client())
	resMerged, err := cli.WaitPR(context.Background(), "acme", "app", 10, WaitPROptions{Timeout: time.Second, PollFallback: time.Second})
	if err != nil {
		t.Fatalf("WaitPR merged: %v", err)
	}
	if !resMerged.Terminal || resMerged.TimedOut || resMerged.State != "MERGED" || resMerged.Item == nil || !*resMerged.Item.MergedByQueue {
		t.Fatalf("unexpected merged result: %+v", resMerged)
	}
	if streamHits.Load() != 0 {
		t.Fatalf("expected 0 SSE stream opens for already-terminal PR, got %d", streamHits.Load())
	}

	resEjected, err := cli.WaitPR(context.Background(), "acme", "app", 11, WaitPROptions{Timeout: time.Second, PollFallback: time.Second})
	if err != nil {
		t.Fatalf("WaitPR ejected: %v", err)
	}
	if !resEjected.Terminal || resEjected.TimedOut || resEjected.State != "EJECTED" {
		t.Fatalf("unexpected ejected result: %+v", resEjected)
	}
	if resEjected.Item == nil || resEjected.Item.EjectCategory == nil || *resEjected.Item.EjectCategory != "ci_failed" || resEjected.Item.LastError != lastErr {
		t.Fatalf("missing ejection metadata: %+v", resEjected.Item)
	}
	if resEjected.Diagnostics == nil || resEjected.Diagnostics.FailedJobs == nil || len(*resEjected.Diagnostics.FailedJobs) != 1 {
		t.Fatalf("expected C1 failed_jobs diagnostics, got %+v", resEjected.Diagnostics)
	}
	job := (*resEjected.Diagnostics.FailedJobs)[0]
	if job.Name != "unit-tests" || job.LogTail == nil || !strings.Contains(*job.LogTail, "FAIL TestCheckout") {
		t.Fatalf("unexpected failed job details: %+v", job)
	}
}

func TestWaitPRZeroPollingSSEInvalidate(t *testing.T) {
	var mu sync.Mutex
	merged := false
	triggerSSE := make(chan struct{}, 1)
	streamConnected := make(chan struct{}, 1)
	var queueReads atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/stream":
			flusher := w.(http.Flusher)
			w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
			w.WriteHeader(http.StatusOK)
			_, _ = fmt.Fprint(w, "event: connected\ndata: {\"topics\":[\"queues\"]}\n\n")
			flusher.Flush()
			select {
			case streamConnected <- struct{}{}:
			default:
			}
			select {
			case <-triggerSSE:
				_, _ = fmt.Fprint(w, "event: invalidate\ndata: {\"topics\":[\"queues\"]}\n\n")
				flusher.Flush()
			case <-r.Context().Done():
				return
			}
			<-r.Context().Done()
		case "/api/v1/queues/acme/app":
			queueReads.Add(1)
			mu.Lock()
			isMerged := merged
			mu.Unlock()
			view := generated.RepoQueueView{RepoFullName: "acme/app", Items: []generated.QueueItem{}}
			if !isMerged {
				view.ActiveHead = &generated.QueueItem{
					ID:           "0195b4e2-3d9a-7000-8000-000000000403",
					RepoFullName: "acme/app",
					PrNumber:     42,
					Title:        "Zero-polling PR",
					State:        generated.QueueStateWAITINGCI,
				}
			}
			_ = json.NewEncoder(w).Encode(view)
		case "/api/v1/queues/history":
			mu.Lock()
			isMerged := merged
			mu.Unlock()
			items := []generated.QueueHistoryItem{}
			if isMerged {
				items = append(items, generated.QueueHistoryItem{
					ID:            "0195b4e2-3d9a-7000-8000-000000000403",
					RepoFullName:  "acme/app",
					PrNumber:      42,
					Title:         "Zero-polling PR",
					State:         generated.QueueStateMERGED,
					MergedByQueue: true,
				})
			}
			_ = json.NewEncoder(w).Encode(generated.QueueHistoryResponse{Items: items, Total: len(items)})
		case "/api/v1/queues/acme/app/items/42/diagnostics":
			_ = json.NewEncoder(w).Encode(generated.QueueItemDiagnostics{
				AttemptID:    "0195b4e2-3d9a-7000-8000-000000000403",
				RepoFullName: "acme/app",
				PrNumber:     42,
				State:        generated.QueueStateMERGED,
				Reason:       generated.QueueDiagnosticReasonMerged,
				NextAction:   generated.None,
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	go func() {
		<-streamConnected
		time.Sleep(30 * time.Millisecond)
		mu.Lock()
		merged = true
		mu.Unlock()
		triggerSSE <- struct{}{}
	}()

	cli := New(srv.URL, "mrk_test", srv.Client())
	start := time.Now()
	res, err := cli.WaitPR(context.Background(), "acme", "app", 42, WaitPROptions{
		Timeout:      5 * time.Second,
		PollFallback: 10 * time.Second, // Much longer than wait duration to prove SSE drove completion.
	})
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("WaitPR SSE: %v", err)
	}
	if !res.Terminal || res.TimedOut || res.State != "MERGED" {
		t.Fatalf("unexpected SSE wait result: %+v", res)
	}
	if elapsed > 2*time.Second {
		t.Fatalf("expected immediate SSE completion well before 10s poll fallback, took %v", elapsed)
	}
	if reads := queueReads.Load(); reads > 4 {
		t.Fatalf("expected minimal zero-polling queue reads, got %d", reads)
	}
}

func TestWaitPRFallbackPollingWhenSSEUnavailable(t *testing.T) {
	var polls atomic.Int32
	var streamErrs atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/stream":
			w.WriteHeader(http.StatusServiceUnavailable)
			_ = json.NewEncoder(w).Encode(generated.ErrorResponse{Code: "stream_unavailable", Message: "broker unavailable"})
		case "/api/v1/queues/acme/app":
			view := generated.RepoQueueView{RepoFullName: "acme/app", Items: []generated.QueueItem{}}
			if polls.Add(1) < 3 {
				view.Items = []generated.QueueItem{{
					ID:           "0195b4e2-3d9a-7000-8000-000000000404",
					RepoFullName: "acme/app",
					PrNumber:     7,
					State:        generated.QueueStateQUEUED,
				}}
			}
			_ = json.NewEncoder(w).Encode(view)
		case "/api/v1/queues/history":
			items := []generated.QueueHistoryItem{}
			if polls.Load() >= 3 {
				items = append(items, generated.QueueHistoryItem{
					ID:            "0195b4e2-3d9a-7000-8000-000000000404",
					RepoFullName:  "acme/app",
					PrNumber:      7,
					State:         generated.QueueStateMERGED,
					MergedByQueue: true,
				})
			}
			_ = json.NewEncoder(w).Encode(generated.QueueHistoryResponse{Items: items, Total: len(items)})
		case "/api/v1/queues/acme/app/items/7/diagnostics":
			w.WriteHeader(http.StatusNotFound)
			_ = json.NewEncoder(w).Encode(generated.ErrorResponse{Code: "not_found", Message: "not found"})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	cli := New(srv.URL, "mrk_test", srv.Client())
	res, err := cli.WaitPR(context.Background(), "acme", "app", 7, WaitPROptions{
		Timeout:      2 * time.Second,
		PollFallback: 25 * time.Millisecond,
		OnStreamErr:  func(error) { streamErrs.Add(1) },
	})
	if err != nil {
		t.Fatalf("WaitPR fallback: %v", err)
	}
	if !res.Terminal || res.TimedOut || res.State != "MERGED" {
		t.Fatalf("unexpected fallback result: %+v", res)
	}
	if streamErrs.Load() == 0 {
		t.Fatalf("expected non-fatal SSE stream error callback to be invoked")
	}
}

func TestWaitPRTimeoutNotQueuedAndContextCancellation(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/stream":
			flusher := w.(http.Flusher)
			w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
			w.WriteHeader(http.StatusOK)
			_, _ = fmt.Fprint(w, "event: connected\ndata: {\"topics\":[\"queues\"]}\n\n")
			flusher.Flush()
			<-r.Context().Done()
		case "/api/v1/queues/acme/app":
			_ = json.NewEncoder(w).Encode(generated.RepoQueueView{
				RepoFullName: "acme/app",
				ActiveHead: &generated.QueueItem{
					ID:           "0195b4e2-3d9a-7000-8000-000000000405",
					RepoFullName: "acme/app",
					PrNumber:     55,
					State:        generated.QueueStateWAITINGCI,
				},
			})
		case "/api/v1/queues/history":
			_ = json.NewEncoder(w).Encode(generated.QueueHistoryResponse{Items: []generated.QueueHistoryItem{}, Total: 0})
		case "/api/v1/queues/acme/app/items/55/diagnostics":
			waitSec := 120
			waiting := true
			_ = json.NewEncoder(w).Encode(generated.QueueItemDiagnostics{
				AttemptID:        "0195b4e2-3d9a-7000-8000-000000000405",
				RepoFullName:     "acme/app",
				PrNumber:         55,
				State:            generated.QueueStateWAITINGCI,
				Reason:           generated.QueueDiagnosticReasonChecksRunning,
				NextAction:       generated.InspectCi,
				WaitingForRunner: &waiting,
				QueueWaitSec:     &waitSec,
			})
		case "/api/v1/queues/acme/app/items/999/diagnostics":
			w.WriteHeader(http.StatusNotFound)
			_ = json.NewEncoder(w).Encode(generated.ErrorResponse{Code: "not_found", Message: "queue attempt not found"})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	cli := New(srv.URL, "mrk_test", srv.Client())

	// 1. Timeout on active PR returns terminal=false, timed_out=true with diagnostics.
	res, err := cli.WaitPR(context.Background(), "acme", "app", 55, WaitPROptions{
		Timeout:      60 * time.Millisecond,
		PollFallback: time.Second,
	})
	if err != nil {
		t.Fatalf("WaitPR timeout: %v", err)
	}
	if res.Terminal || !res.TimedOut || res.State != "WAITING_CI" || res.Diagnostics == nil || res.Diagnostics.Reason != generated.QueueDiagnosticReasonChecksRunning {
		t.Fatalf("unexpected timeout snapshot: %+v", res)
	}

	// 2. Timeout on never-queued PR reports NOT_QUEUED cleanly.
	notQueuedRes, err := cli.WaitPR(context.Background(), "acme", "app", 999, WaitPROptions{
		Timeout:      50 * time.Millisecond,
		PollFallback: time.Second,
	})
	if err != nil {
		t.Fatalf("WaitPR NOT_QUEUED: %v", err)
	}
	if notQueuedRes.Terminal || !notQueuedRes.TimedOut || notQueuedRes.State != StateNotQueued {
		t.Fatalf("unexpected NOT_QUEUED result: %+v", notQueuedRes)
	}

	// 3. Parent context cancellation returns context.Canceled.
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(40 * time.Millisecond)
		cancel()
	}()
	if _, err := cli.WaitPR(ctx, "acme", "app", 55, WaitPROptions{Timeout: 5 * time.Second, PollFallback: time.Second}); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
}
