package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/GeWuYou/mergerail/internal/api/generated"
	"github.com/GeWuYou/mergerail/internal/railclient"
)

func newStdioTestAPIServer() *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/diagnostics/brief":
			_ = json.NewEncoder(w).Encode(generated.DiagnosticBriefResponse{
				Version:   "v0.7.0",
				BotLogin:  "merge-queue-bot",
				ForgeType: "gitea",
				ForgeURL:  "https://forge.example.com",
				Window:    "7d",
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/queues/acme/app/items/9/diagnostics" &&
			r.URL.Query().Get("attempt_id") == "0195b4e2-3d9a-7000-8000-000000000010":
			_ = json.NewEncoder(w).Encode(generated.QueueItemDiagnostics{
				AttemptID: "0195b4e2-3d9a-7000-8000-000000000010", RepoFullName: "acme/app", PrNumber: 9,
				Reason: generated.QueueDiagnosticReasonMergeConfirmationPending,
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/policies/global":
			_ = json.NewEncoder(w).Encode(generated.GlobalPolicy{Version: 2, Enabled: true})
		case r.Method == http.MethodPut && r.URL.Path == "/api/v1/policies/global":
			var body generated.GlobalPolicy
			_ = json.NewDecoder(r.Body).Decode(&body)
			body.Version = 3
			_ = json.NewEncoder(w).Encode(body)
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/repos/acme/app/link":
			_ = json.NewEncoder(w).Encode(generated.LinkRepoResponse{Ok: true, RepoFullName: "acme/app", Managed: true})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/queues/acme/app/items/9/retry":
			_ = json.NewEncoder(w).Encode(generated.ActionResult{Ok: true, Message: "retried #9"})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/policies/repos":
			_ = json.NewEncoder(w).Encode(generated.RepoOverrideListResponse{Overrides: []generated.RepoOverride{}})
		case r.Method == http.MethodPut && r.URL.Path == "/api/v1/policies/repos/acme/app":
			var ov generated.RepoOverride
			_ = json.NewDecoder(r.Body).Decode(&ov)
			_ = json.NewEncoder(w).Encode(ov)
		default:
			http.NotFound(w, r)
		}
	}))
}

func TestMCPServerStdioProtocolAndTools(t *testing.T) {
	apiSrv := newStdioTestAPIServer()
	defer apiSrv.Close()

	cli := railclient.New(apiSrv.URL, "mrk_test", apiSrv.Client())
	srv := New(cli, "v0.6.0-test")

	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"mq_diagnose","arguments":{"window":"7d"}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"mq_patch_policy","arguments":{"batch_enabled":true,"cancel_queued_pr_ci":true}}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"mq_link_repo","arguments":{"repo":"acme/app"}}}`,
		`{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"mq_operate_queue","arguments":{"action":"retry","repo":"acme/app","pr":9}}}`,
		`{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"mq_set_repo_override","arguments":{"repo":"acme/app","ci_timeout_min":35,"delete_branch_after_merge":"true"}}}`,
		`{"jsonrpc":"2.0","id":8,"method":"tools/call","params":{"name":"mq_get_queue_item_diagnostics","arguments":{"repo":"acme/app","pr":9,"attempt_id":"0195b4e2-3d9a-7000-8000-000000000010"}}}`,
		`{"jsonrpc":"2.0","id":9,"method":"tools/call","params":{"name":"unknown_tool","arguments":{}}}`,
	}, "\n") + "\n"

	var out bytes.Buffer
	if err := srv.Serve(context.Background(), strings.NewReader(input), &out); err != nil {
		t.Fatalf("Serve: %v", err)
	}

	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 9 {
		t.Fatalf("expected 9 responses (notification produces no reply), got %d:\n%s", len(lines), out.String())
	}

	// Verify initialize.
	var initResp struct {
		Result struct {
			ProtocolVersion string `json:"protocolVersion"`
		} `json:"result"`
	}
	_ = json.Unmarshal([]byte(lines[0]), &initResp)
	if initResp.Result.ProtocolVersion != protocolVersion {
		t.Fatalf("unexpected protocolVersion: %q", initResp.Result.ProtocolVersion)
	}

	// Verify tools/list includes the diagnostic tool.
	var listResp struct {
		Result struct {
			Tools []toolDefinition `json:"tools"`
		} `json:"result"`
	}
	_ = json.Unmarshal([]byte(lines[1]), &listResp)
	if len(listResp.Result.Tools) != 70 {
		t.Fatalf("expected 70 MCP tools, got %d", len(listResp.Result.Tools))
	}

	// Verify each known tool returns the downstream response without isError.
	for i, wantSubstr := range []string{`"v0.7.0"`, `"batch_enabled": true`, `"acme/app"`, `"retried #9"`, `"ci_timeout_min": 35`, `"merge_confirmation_pending"`} {
		var callResp struct {
			Result toolCallResult `json:"result"`
		}
		_ = json.Unmarshal([]byte(lines[2+i]), &callResp)
		if callResp.Result.IsError || len(callResp.Result.Content) == 0 || !strings.Contains(callResp.Result.Content[0].Text, wantSubstr) {
			t.Fatalf("tool call #%d failed: %+v", i+1, callResp.Result)
		}
	}

	// Verify unknown tool sets isError=true.
	var errResp struct {
		Result toolCallResult `json:"result"`
	}
	_ = json.Unmarshal([]byte(lines[8]), &errResp)
	if !errResp.Result.IsError {
		t.Fatalf("expected isError=true for unknown tool, got %+v", errResp.Result)
	}
}

func TestMCPServerInitializeVersionNegotiationAndHandleMessage(t *testing.T) {
	srv := New(nil, "v0.9.0-test")

	cases := []struct {
		name           string
		params         string
		wantNegotiated string
	}{
		{"omitted defaults to legacy 2024-11-05", `{}`, "2024-11-05"},
		{"explicit 2024-11-05 echoed", `{"protocolVersion":"2024-11-05"}`, "2024-11-05"},
		{"explicit 2025-03-26 echoed", `{"protocolVersion":"2025-03-26"}`, "2025-03-26"},
		{"explicit 2025-06-18 echoed", `{"protocolVersion":"2025-06-18"}`, "2025-06-18"},
		{"newer unknown version falls back to 2025-06-18", `{"protocolVersion":"2025-11-25"}`, "2025-06-18"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":` + tc.params + `}`
			respBytes, isNotif, method, negotiated, parseErr := srv.HandleMessage(context.Background(), []byte(raw))
			if isNotif || parseErr || method != "initialize" || negotiated != tc.wantNegotiated {
				t.Fatalf("HandleMessage = (notif=%v, method=%q, ver=%q, parseErr=%v), want ver=%q", isNotif, method, negotiated, parseErr, tc.wantNegotiated)
			}
			var decoded struct {
				Result struct {
					ProtocolVersion string `json:"protocolVersion"`
				} `json:"result"`
			}
			if err := json.Unmarshal(respBytes, &decoded); err != nil {
				t.Fatalf("unmarshal response: %v", err)
			}
			if decoded.Result.ProtocolVersion != tc.wantNegotiated {
				t.Fatalf("payload protocolVersion=%q, want %q", decoded.Result.ProtocolVersion, tc.wantNegotiated)
			}
		})
	}

	// Notification returns isNotification=true and nil respBytes.
	respBytes, isNotif, method, _, parseErr := srv.HandleMessage(context.Background(), []byte(`{"jsonrpc":"2.0","method":"notifications/initialized"}`))
	if !isNotif || parseErr || method != "notifications/initialized" || len(respBytes) != 0 {
		t.Fatalf("expected notification handling, got notif=%v parseErr=%v method=%q bytes=%q", isNotif, parseErr, method, string(respBytes))
	}

	// Malformed JSON returns parseErr=true with -32700.
	respBytes, _, _, _, parseErr = srv.HandleMessage(context.Background(), []byte(`{bad json`))
	if !parseErr || !strings.Contains(string(respBytes), "-32700") {
		t.Fatalf("expected parse error -32700, got parseErr=%v body=%s", parseErr, string(respBytes))
	}
}

func TestMCPSetRepoOverrideLanes(t *testing.T) {
	apiSrv := newStdioTestAPIServer()
	defer apiSrv.Close()

	cli := railclient.New(apiSrv.URL, "mrk_test", apiSrv.Client())
	srv := New(cli, "v0.9.0-test")

	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"mq_set_repo_override","arguments":{"repo":"acme/app","dry_run":true,"lanes":[{"name":"frontend","paths":["web/**"]}]}}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"mq_set_repo_override","arguments":{"repo":"acme/app","lanes":[{"name":"frontend","paths":["web/**"]},{"name":"backend","paths":["api/**"]}]}}}`,
	}, "\n") + "\n"

	var out bytes.Buffer
	if err := srv.Serve(context.Background(), strings.NewReader(input), &out); err != nil {
		t.Fatalf("Serve: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected 2 responses, got %d:\n%s", len(lines), out.String())
	}
	for i, want := range []string{`"dry_run": true`, `"backend"`} {
		var callResp struct {
			Result toolCallResult `json:"result"`
		}
		_ = json.Unmarshal([]byte(lines[i]), &callResp)
		if callResp.Result.IsError || len(callResp.Result.Content) == 0 || !strings.Contains(callResp.Result.Content[0].Text, want) {
			t.Fatalf("call #%d failed: %+v", i+1, callResp.Result)
		}
	}
}
