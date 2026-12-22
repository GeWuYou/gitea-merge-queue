package main

import (
	"bytes"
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
	"github.com/GeWuYou/mergerail/internal/railclient"
)

func newCLIWaitFixtureServer(lastErr string) *httptest.Server {
	ejectCat := generated.EjectCategory("ci_failed")
	jobURL := "https://forge.example/acme/app/actions/runs/77"
	logTail := "FAIL TestPayment\npanic: nil pointer"

	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
					ID:           "0195b4e2-3d9a-7000-8000-000000000504",
					RepoFullName: "acme/app",
					PrNumber:     40,
					Title:        "Slow PR",
					State:        generated.QueueStateWAITINGCI,
				},
			})
		case "/api/v1/queues/history":
			_ = json.NewEncoder(w).Encode(generated.QueueHistoryResponse{
				Items: []generated.QueueHistoryItem{
					{ID: "0195b4e2-3d9a-7000-8000-000000000501", RepoFullName: "acme/app", PrNumber: 10, Title: "Merged PR", State: generated.QueueStateMERGED, MergedByQueue: true},
					{ID: "0195b4e2-3d9a-7000-8000-000000000502", RepoFullName: "acme/app", PrNumber: 20, Title: "Ejected PR", State: generated.QueueStateEJECTED, EjectCategory: &ejectCat, LastError: &lastErr},
					{ID: "0195b4e2-3d9a-7000-8000-000000000503", RepoFullName: "acme/app", PrNumber: 30, Title: "Removed PR", State: generated.QueueStateREMOVED},
				},
				Total: 3,
			})
		case "/api/v1/queues/acme/app/items/20/diagnostics":
			jobs := []generated.FailedJobSummary{{ID: 1, Name: "backend-test", Conclusion: "failure", URL: &jobURL, LogTail: &logTail}}
			_ = json.NewEncoder(w).Encode(generated.QueueItemDiagnostics{
				AttemptID:    "0195b4e2-3d9a-7000-8000-000000000502",
				RepoFullName: "acme/app",
				PrNumber:     20,
				State:        generated.QueueStateEJECTED,
				Reason:       generated.QueueDiagnosticReasonCiFailed,
				NextAction:   generated.InspectCi,
				FailedJobs:   &jobs,
			})
		case "/api/v1/queues/acme/app/items/40/diagnostics":
			_ = json.NewEncoder(w).Encode(generated.QueueItemDiagnostics{
				AttemptID:    "0195b4e2-3d9a-7000-8000-000000000504",
				RepoFullName: "acme/app",
				PrNumber:     40,
				State:        generated.QueueStateWAITINGCI,
				Reason:       generated.QueueDiagnosticReasonChecksRunning,
				NextAction:   generated.InspectCi,
			})
		default:
			w.WriteHeader(http.StatusNotFound)
			_ = json.NewEncoder(w).Encode(generated.ErrorResponse{Code: "not_found", Message: "not found"})
		}
	}))
}

func assertCLIWaitExitCode(t *testing.T, err error, want int) {
	t.Helper()
	var exitErr *exitError
	if !errors.As(err, &exitErr) || exitErr.code != want {
		t.Fatalf("expected exit code %d, got err=%v", want, err)
	}
}

func TestCLIQueuesWaitMergedEjectedRemovedAndTimeout(t *testing.T) {
	lastErr := "CI workflow build failed"
	srv := newCLIWaitFixtureServer(lastErr)
	defer srv.Close()

	base := []string{"--url", srv.URL, "--token", "mrk_test"}

	var stdout, stderr bytes.Buffer
	if err := run(context.Background(), append(append([]string(nil), base...), "queues", "wait", "acme/app", "10", "--json"), &stdout, &stderr); err != nil {
		t.Fatalf("MERGED wait failed: %v", err)
	}
	var mergedOut railclient.WaitPRResult
	if err := json.Unmarshal(stdout.Bytes(), &mergedOut); err != nil {
		t.Fatalf("unmarshal merged JSON: %v\n%s", err, stdout.String())
	}
	if !mergedOut.Terminal || mergedOut.TimedOut || mergedOut.State != "MERGED" {
		t.Fatalf("unexpected merged JSON: %+v", mergedOut)
	}

	stdout.Reset()
	stderr.Reset()
	err := run(context.Background(), append(append([]string(nil), base...), "queues", "wait", "acme/app", "20"), &stdout, &stderr)
	assertCLIWaitExitCode(t, err, 2)
	for _, want := range []string{"EJECTED", "ci_failed", lastErr, "backend-test", "FAIL TestPayment"} {
		if !strings.Contains(stdout.String(), want) {
			t.Fatalf("EJECTED human output missing %q:\n%s", want, stdout.String())
		}
	}

	stdout.Reset()
	err = run(context.Background(), append(append([]string(nil), base...), "queues", "wait", "--json", "acme/app", "20"), &stdout, &stderr)
	assertCLIWaitExitCode(t, err, 2)
	var ejectedOut railclient.WaitPRResult
	if uErr := json.Unmarshal(stdout.Bytes(), &ejectedOut); uErr != nil {
		t.Fatalf("unmarshal ejected JSON: %v", uErr)
	}
	if !ejectedOut.Terminal || ejectedOut.State != "EJECTED" || ejectedOut.Diagnostics == nil || ejectedOut.Diagnostics.FailedJobs == nil {
		t.Fatalf("unexpected ejected JSON: %+v", ejectedOut)
	}

	stdout.Reset()
	err = run(context.Background(), append(append([]string(nil), base...), "queues", "wait", "acme/app", "30"), &stdout, &stderr)
	assertCLIWaitExitCode(t, err, 2)

	stdout.Reset()
	err = run(context.Background(), append(append([]string(nil), base...), "queues", "wait", "acme/app", "40", "--timeout", "60ms", "--poll-fallback", "5s", "--json"), &stdout, &stderr)
	assertCLIWaitExitCode(t, err, 124)
	var timedOut railclient.WaitPRResult
	if uErr := json.Unmarshal(stdout.Bytes(), &timedOut); uErr != nil {
		t.Fatalf("unmarshal timeout JSON: %v\n%s", uErr, stdout.String())
	}
	if timedOut.Terminal || !timedOut.TimedOut || timedOut.State != "WAITING_CI" || timedOut.Diagnostics == nil {
		t.Fatalf("unexpected timeout JSON: %+v", timedOut)
	}
}

func newCLISSEWaitServer(mu *sync.Mutex, merged *bool, connected, trigger chan struct{}) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/stream":
			flusher := w.(http.Flusher)
			w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
			w.WriteHeader(http.StatusOK)
			_, _ = fmt.Fprint(w, "event: connected\ndata: {\"topics\":[\"queues\"]}\n\n")
			flusher.Flush()
			select {
			case connected <- struct{}{}:
			default:
			}
			select {
			case <-trigger:
				_, _ = fmt.Fprint(w, "event: invalidate\ndata: {\"topics\":[\"queues\"]}\n\n")
				flusher.Flush()
			case <-r.Context().Done():
				return
			}
			<-r.Context().Done()
		case "/api/v1/queues/acme/app":
			mu.Lock()
			done := *merged
			mu.Unlock()
			view := generated.RepoQueueView{RepoFullName: "acme/app"}
			if !done {
				view.ActiveHead = &generated.QueueItem{ID: "0195b4e2-3d9a-7000-8000-000000000510", RepoFullName: "acme/app", PrNumber: 12, State: generated.QueueStateWAITINGCI}
			}
			_ = json.NewEncoder(w).Encode(view)
		case "/api/v1/queues/history":
			mu.Lock()
			done := *merged
			mu.Unlock()
			items := []generated.QueueHistoryItem{}
			if done {
				items = append(items, generated.QueueHistoryItem{ID: "0195b4e2-3d9a-7000-8000-000000000510", RepoFullName: "acme/app", PrNumber: 12, State: generated.QueueStateMERGED, MergedByQueue: true})
			}
			_ = json.NewEncoder(w).Encode(generated.QueueHistoryResponse{Items: items, Total: len(items)})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
}

func newCLIFallbackWaitServer(calls *atomic.Int32) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/stream":
			w.WriteHeader(http.StatusServiceUnavailable)
		case "/api/v1/queues/acme/app":
			view := generated.RepoQueueView{RepoFullName: "acme/app"}
			if calls.Add(1) < 3 {
				view.Items = []generated.QueueItem{{ID: "0195b4e2-3d9a-7000-8000-000000000511", RepoFullName: "acme/app", PrNumber: 13, State: generated.QueueStateQUEUED}}
			}
			_ = json.NewEncoder(w).Encode(view)
		case "/api/v1/queues/history":
			items := []generated.QueueHistoryItem{}
			if calls.Load() >= 3 {
				items = append(items, generated.QueueHistoryItem{ID: "0195b4e2-3d9a-7000-8000-000000000511", RepoFullName: "acme/app", PrNumber: 13, State: generated.QueueStateMERGED, MergedByQueue: true})
			}
			_ = json.NewEncoder(w).Encode(generated.QueueHistoryResponse{Items: items, Total: len(items)})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
}

func TestCLIQueuesWaitZeroPollingSSEAndFallback(t *testing.T) {
	t.Run("sse invalidate triggers immediate merge", func(t *testing.T) {
		var mu sync.Mutex
		merged := false
		connected := make(chan struct{}, 1)
		trigger := make(chan struct{}, 1)
		srv := newCLISSEWaitServer(&mu, &merged, connected, trigger)
		defer srv.Close()

		go func() {
			<-connected
			time.Sleep(25 * time.Millisecond)
			mu.Lock()
			merged = true
			mu.Unlock()
			trigger <- struct{}{}
		}()

		var stdout, stderr bytes.Buffer
		start := time.Now()
		err := run(context.Background(), []string{"--url", srv.URL, "--token", "mrk_test", "queues", "wait", "acme/app", "12", "--timeout", "5s", "--poll-fallback", "15s"}, &stdout, &stderr)
		if err != nil {
			t.Fatalf("SSE wait failed: %v", err)
		}
		if time.Since(start) > 2*time.Second || !strings.Contains(stdout.String(), "MERGED") {
			t.Fatalf("unexpected SSE wait completion: elapsed=%v out=%q", time.Since(start), stdout.String())
		}
	})

	t.Run("fallback polling recovers when stream fails", func(t *testing.T) {
		var calls atomic.Int32
		srv := newCLIFallbackWaitServer(&calls)
		defer srv.Close()

		var stdout, stderr bytes.Buffer
		err := run(context.Background(), []string{"--url", srv.URL, "--token", "mrk_test", "queues", "wait", "acme/app", "13", "--timeout", "2s", "--poll-fallback", "25ms"}, &stdout, &stderr)
		if err != nil || !strings.Contains(stdout.String(), "MERGED") {
			t.Fatalf("fallback poll wait failed: err=%v out=%q", err, stdout.String())
		}
	})
}

func TestCLIQueuesWaitValidationAndCancellation(t *testing.T) {
	invalidCases := [][]string{
		{"queues", "wait"},
		{"queues", "wait", "badrepo", "10"},
		{"queues", "wait", "acme/app", "0"},
		{"queues", "wait", "--timeout", "0s", "acme/app", "10"},
		{"queues", "wait", "--poll-fallback", "-1s", "acme/app", "10"},
	}
	for _, argv := range invalidCases {
		var stdout, stderr bytes.Buffer
		err := run(context.Background(), argv, &stdout, &stderr)
		if err == nil {
			t.Fatalf("expected error for %v", argv)
		}
		var exitErr *exitError
		if errors.As(err, &exitErr) {
			t.Fatalf("expected standard exit-1 error for invalid args %v, got exitError(%d)", argv, exitErr.code)
		}
	}

	// Context cancellation stops wait cleanly.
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
				ActiveHead:   &generated.QueueItem{ID: "0195b4e2-3d9a-7000-8000-000000000512", RepoFullName: "acme/app", PrNumber: 14, State: generated.QueueStateWAITINGCI},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(40 * time.Millisecond)
		cancel()
	}()
	var stdout, stderr bytes.Buffer
	err := run(ctx, []string{"--url", srv.URL, "--token", "mrk_test", "queues", "wait", "acme/app", "14", "--timeout", "5s"}, &stdout, &stderr)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
}
