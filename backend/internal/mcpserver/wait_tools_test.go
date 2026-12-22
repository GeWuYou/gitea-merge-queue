package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/GeWuYou/mergerail/internal/api/generated"
	"github.com/GeWuYou/mergerail/internal/railclient"
)

type recordingWaitBackend struct {
	Backend
	lastOwner string
	lastRepo  string
	lastPR    int
	lastOpts  railclient.WaitPROptions
	result    railclient.WaitPRResult
	err       error
}

func (b *recordingWaitBackend) WaitPR(_ context.Context, owner, repo string, pr int, opts railclient.WaitPROptions) (railclient.WaitPRResult, error) {
	b.lastOwner = owner
	b.lastRepo = repo
	b.lastPR = pr
	b.lastOpts = opts
	return b.result, b.err
}

func invokeMCPTool(t *testing.T, srv *Server, name, argsJSON string) toolCallResult {
	t.Helper()
	req := fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":%q,"arguments":%s}}`, name, argsJSON)
	respBytes, isNotif, _, _, parseErr := srv.HandleMessage(context.Background(), []byte(req))
	if isNotif || parseErr {
		t.Fatalf("unexpected HandleMessage flags: isNotif=%v parseErr=%v", isNotif, parseErr)
	}
	var decoded struct {
		Result toolCallResult `json:"result"`
	}
	if err := json.Unmarshal(respBytes, &decoded); err != nil {
		t.Fatalf("unmarshal MCP response: %v", err)
	}
	return decoded.Result
}

func TestMCPWaitPRTimeoutClampingAndValidation(t *testing.T) {
	rec := &recordingWaitBackend{
		result: railclient.WaitPRResult{Terminal: true, TimedOut: false, State: "MERGED"},
	}
	srv := New(rec, "v1.0.0-test")

	cases := []struct {
		name        string
		args        string
		wantTimeout time.Duration
	}{
		{"default 60s when omitted", `{"repo":"acme/app","pr":42}`, 60 * time.Second},
		{"clamps zero to 1s", `{"repo":"acme/app","pr":42,"timeout_sec":0}`, 1 * time.Second},
		{"clamps negative to 1s", `{"repo":"acme/app","pr":42,"timeout_sec":-15}`, 1 * time.Second},
		{"clamps over max to 300s", `{"repo":"acme/app","pr":42,"timeout_sec":999}`, 300 * time.Second},
		{"accepts in-range value", `{"repo":"acme/app","pr":42,"timeout_sec":120}`, 120 * time.Second},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := invokeMCPTool(t, srv, "mq_wait_pr", tc.args)
			if res.IsError {
				t.Fatalf("unexpected tool error: %+v", res)
			}
			if rec.lastOwner != "acme" || rec.lastRepo != "app" || rec.lastPR != 42 || rec.lastOpts.Timeout != tc.wantTimeout {
				t.Fatalf("recorded=(%s/%s #%d timeout=%v), want timeout=%v", rec.lastOwner, rec.lastRepo, rec.lastPR, rec.lastOpts.Timeout, tc.wantTimeout)
			}
		})
	}

	// Invalid repo / PR returns isError=true.
	for _, badArgs := range []string{`{"repo":"invalid","pr":1}`, `{"repo":"acme/app","pr":0}`} {
		res := invokeMCPTool(t, srv, "mq_wait_pr", badArgs)
		if !res.IsError {
			t.Fatalf("expected isError=true for %s, got %+v", badArgs, res)
		}
	}
}

func newMCPWaitRemoteTestServer(mu *sync.Mutex, pr1Merged *bool, connected, trigger chan struct{}, lastErr string) *httptest.Server {
	ejectCat := generated.EjectCategory("ci_failed")
	logTail := "FAIL TestLint\nmissing doc comment"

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
			merged := *pr1Merged
			mu.Unlock()
			items := []generated.QueueItem{
				{ID: "0195b4e2-3d9a-7000-8000-000000000603", RepoFullName: "acme/app", PrNumber: 3, State: generated.QueueStateWAITINGCI},
			}
			var head *generated.QueueItem
			if !merged {
				head = &generated.QueueItem{ID: "0195b4e2-3d9a-7000-8000-000000000601", RepoFullName: "acme/app", PrNumber: 1, State: generated.QueueStateWAITINGCI}
			}
			_ = json.NewEncoder(w).Encode(generated.RepoQueueView{RepoFullName: "acme/app", ActiveHead: head, Items: items})
		case "/api/v1/queues/history":
			mu.Lock()
			merged := *pr1Merged
			mu.Unlock()
			items := []generated.QueueHistoryItem{
				{ID: "0195b4e2-3d9a-7000-8000-000000000602", RepoFullName: "acme/app", PrNumber: 2, State: generated.QueueStateEJECTED, EjectCategory: &ejectCat, LastError: &lastErr},
			}
			if merged {
				items = append(items, generated.QueueHistoryItem{ID: "0195b4e2-3d9a-7000-8000-000000000601", RepoFullName: "acme/app", PrNumber: 1, State: generated.QueueStateMERGED, MergedByQueue: true})
			}
			_ = json.NewEncoder(w).Encode(generated.QueueHistoryResponse{Items: items, Total: len(items)})
		case "/api/v1/queues/acme/app/items/2/diagnostics":
			jobs := []generated.FailedJobSummary{{ID: 5, Name: "lint", Conclusion: "failure", LogTail: &logTail}}
			_ = json.NewEncoder(w).Encode(generated.QueueItemDiagnostics{
				AttemptID:    "0195b4e2-3d9a-7000-8000-000000000602",
				RepoFullName: "acme/app",
				PrNumber:     2,
				State:        generated.QueueStateEJECTED,
				Reason:       generated.QueueDiagnosticReasonCiFailed,
				NextAction:   generated.InspectCi,
				FailedJobs:   &jobs,
			})
		case "/api/v1/queues/acme/app/items/3/diagnostics":
			_ = json.NewEncoder(w).Encode(generated.QueueItemDiagnostics{
				AttemptID:    "0195b4e2-3d9a-7000-8000-000000000603",
				RepoFullName: "acme/app",
				PrNumber:     3,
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

func decodeWaitPRToolPayload(t *testing.T, res toolCallResult) railclient.WaitPRResult {
	t.Helper()
	if res.IsError || len(res.Content) == 0 {
		t.Fatalf("expected non-error tool result, got %+v", res)
	}
	var payload railclient.WaitPRResult
	if err := json.Unmarshal([]byte(res.Content[0].Text), &payload); err != nil {
		t.Fatalf("unmarshal WaitPRResult: %v", err)
	}
	return payload
}

func TestMCPWaitPRRemoteSSEMergeEjectAndTimeout(t *testing.T) {
	var mu sync.Mutex
	pr1Merged := false
	connected := make(chan struct{}, 1)
	trigger := make(chan struct{}, 1)
	lastErr := "CI check lint failed"

	apiSrv := newMCPWaitRemoteTestServer(&mu, &pr1Merged, connected, trigger, lastErr)
	defer apiSrv.Close()

	srv := New(railclient.New(apiSrv.URL, "mrk_test", apiSrv.Client()), "v1.0.0-test")

	ejectPayload := decodeWaitPRToolPayload(t, invokeMCPTool(t, srv, "mq_wait_pr", `{"repo":"acme/app","pr":2,"timeout_sec":5}`))
	if !ejectPayload.Terminal || ejectPayload.TimedOut || ejectPayload.State != "EJECTED" || ejectPayload.Item == nil || ejectPayload.Item.LastError != lastErr {
		t.Fatalf("unexpected EJECTED payload: %+v", ejectPayload)
	}
	if ejectPayload.Diagnostics == nil || ejectPayload.Diagnostics.FailedJobs == nil || !strings.Contains(*(*ejectPayload.Diagnostics.FailedJobs)[0].LogTail, "FAIL TestLint") {
		t.Fatalf("expected failed_jobs log_tail in EJECTED payload: %+v", ejectPayload.Diagnostics)
	}

	go func() {
		<-connected
		time.Sleep(25 * time.Millisecond)
		mu.Lock()
		pr1Merged = true
		mu.Unlock()
		trigger <- struct{}{}
	}()
	start := time.Now()
	mergePayload := decodeWaitPRToolPayload(t, invokeMCPTool(t, srv, "mq_wait_pr", `{"repo":"acme/app","pr":1,"timeout_sec":10}`))
	if time.Since(start) > 2*time.Second || !mergePayload.Terminal || mergePayload.TimedOut || mergePayload.State != "MERGED" {
		t.Fatalf("unexpected fast SSE merge result: elapsed=%v payload=%+v", time.Since(start), mergePayload)
	}

	timeoutPayload := decodeWaitPRToolPayload(t, invokeMCPTool(t, srv, "mq_wait_pr", `{"repo":"acme/app","pr":3,"timeout_sec":1}`))
	if timeoutPayload.Terminal || !timeoutPayload.TimedOut || timeoutPayload.State != "WAITING_CI" || timeoutPayload.Diagnostics == nil {
		t.Fatalf("unexpected timeout payload: %+v", timeoutPayload)
	}
}
