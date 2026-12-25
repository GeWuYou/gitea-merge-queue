package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/GeWuYou/mergerail/internal/api/generated"
)

func TestQueuesListPrintsActiveHeadAndActiveBatchSummary(t *testing.T) {
	author := "alice"
	batchEnabled := true
	trainPos := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/v1/queues" {
			_ = json.NewEncoder(w).Encode(generated.QueueListResponse{
				Queues: []generated.RepoQueueView{
					{
						RepoFullName:   "acme/app",
						PoolName:       "default",
						EnrollmentMode: generated.EnrollmentModeLabel,
						BatchEnabled:   &batchEnabled,
						ActiveHead: &generated.QueueItem{
							PrNumber: 12,
							State:    generated.QueueStateWAITINGCI,
							Author:   &author,
							Title:    "Fix scheduler race",
						},
						ActiveBatch: &generated.ActiveBatchView{
							ID:            "01950000-0000-7000-8000-000000000001",
							State:         generated.ActiveBatchViewStateWAITINGCI,
							BatchPrNumber: 99,
							MemberPrs:     []int{12, 13},
							TrainPosition: &trainPos,
						},
						Items: []generated.QueueItem{
							{PrNumber: 12, State: generated.QueueStateWAITINGCI, Author: &author, Title: "Fix scheduler race"},
							{PrNumber: 13, State: generated.QueueStateQUEUED, Author: &author, Title: "Follow-up"},
						},
					},
				},
			})
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	var stdout, stderr bytes.Buffer
	err := run(context.Background(), []string{"--url", srv.URL, "--token", "tok", "queues", "list"}, &stdout, &stderr)
	if err != nil {
		t.Fatalf("queues list failed: %v (stderr=%s)", err, stderr.String())
	}
	out := stdout.String()
	for _, want := range []string{
		"acme/app (pool=default, mode=label, paused=false, batch=true): 2 item(s)",
		"active_head: #12",
		"Fix scheduler race",
		"active_batch: 01950000-0000-7000-8000-000000000001 state=WAITING_CI train=0 batch_pr=#99 members=[12 13]",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("expected %q in queues list output:\n%s", want, out)
		}
	}
}

func TestQueuesSubcommandsSupportTrailingJSONFlag(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(generated.ActionResult{
			Ok:      true,
			Message: "handled " + r.URL.Path,
		})
	}))
	defer srv.Close()

	cases := [][]string{
		{"queues", "reconcile-all", "--json"},
		{"queues", "reconcile", "acme/app", "--json"},
		{"queues", "pause", "acme/app", "--json"},
		{"queues", "resume", "acme/app", "--json"},
		{"queues", "abort-batch", "acme/app", "--json"},
		{"queues", "pause", "--json", "acme/app"},
		{"queues", "retry", "--json", "acme/app", "42"},
		{"queues", "eject", "acme/app", "42", "--reason", "manual", "--json"},
	}

	for _, tc := range cases {
		t.Run(strings.Join(tc, "_"), func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			args := append([]string{"--url", srv.URL, "--token", "tok"}, tc...)
			if err := run(context.Background(), args, &stdout, &stderr); err != nil {
				t.Fatalf("run %v failed: %v (stderr=%s)", tc, err, stderr.String())
			}
			var decoded generated.ActionResult
			if err := json.Unmarshal(stdout.Bytes(), &decoded); err != nil {
				t.Fatalf("expected valid JSON output for %v, got %q: %v", tc, stdout.String(), err)
			}
			if !decoded.Ok {
				t.Fatalf("expected ok=true for %v, got %+v", tc, decoded)
			}
		})
	}
}

func TestSettingsSetHelpIncludesRunnerOffline(t *testing.T) {
	var stdout, stderr bytes.Buffer
	err := run(context.Background(), []string{"--url", "http://127.0.0.1:1", "--token", "tok", "settings", "set", "--help"}, &stdout, &stderr)
	if err != nil {
		t.Fatalf("settings set --help returned unexpected error: %v", err)
	}
	if !strings.Contains(stderr.String(), "runner_offline") {
		t.Fatalf("expected --notify-events help to mention runner_offline, got:\n%s", stderr.String())
	}
}

func TestQueuesListPrintsLaneBadgesAndPolicyRepoSetLanes(t *testing.T) {
	author := "alice"
	headLane := "backend"
	batchLane := "frontend"
	sharedLane := "shared"
	var savedOverride generated.RepoOverride

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/queues":
			_ = json.NewEncoder(w).Encode(generated.QueueListResponse{
				Queues: []generated.RepoQueueView{
					{
						RepoFullName:   "acme/mono",
						PoolName:       "default",
						EnrollmentMode: generated.EnrollmentModeLabel,
						ActiveHead: &generated.QueueItem{
							PrNumber: 21,
							State:    generated.QueueStateWAITINGCI,
							Author:   &author,
							Lane:     &headLane,
							Title:    "API change",
						},
						ActiveBatch: &generated.ActiveBatchView{
							ID:        "01950000-0000-7000-8000-000000000002",
							State:     generated.ActiveBatchViewStateWAITINGCI,
							Lane:      &batchLane,
							MemberPrs: []int{22, 23},
						},
						Items: []generated.QueueItem{
							{PrNumber: 24, State: generated.QueueStateQUEUED, Author: &author, Lane: &sharedLane, Title: "Shared dep bump"},
							{PrNumber: 25, State: generated.QueueStateQUEUED, Author: &author, Title: "No lane PR"},
						},
					},
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/policies/repos":
			_ = json.NewEncoder(w).Encode(generated.RepoOverrideListResponse{Overrides: []generated.RepoOverride{}})
		case r.Method == http.MethodPut && r.URL.Path == "/api/v1/policies/repos/acme/mono":
			_ = json.NewDecoder(r.Body).Decode(&savedOverride)
			_ = json.NewEncoder(w).Encode(savedOverride)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	var stdout, stderr bytes.Buffer
	if err := run(context.Background(), []string{"--url", srv.URL, "--token", "tok", "queues", "list"}, &stdout, &stderr); err != nil {
		t.Fatalf("queues list failed: %v (stderr=%s)", err, stderr.String())
	}
	out := stdout.String()
	for _, want := range []string{
		"[lane:backend] API change",
		"state=WAITING_CI [lane:frontend] members=[22 23]",
		"[lane:shared] Shared dep bump",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("expected %q in output:\n%s", want, out)
		}
	}
	if strings.Contains(out, "[lane:]") {
		t.Fatalf("unexpected empty lane badge in output:\n%s", out)
	}

	stdout.Reset()
	stderr.Reset()
	if err := run(context.Background(), []string{
		"--url", srv.URL, "--token", "tok",
		"policy", "repo", "set", "acme/mono",
		"--lanes", `[{"name":"frontend","paths":["web/**"]}]`,
		"--json",
	}, &stdout, &stderr); err != nil {
		t.Fatalf("policy repo set --lanes failed: %v (stderr=%s)", err, stderr.String())
	}
	if savedOverride.Lanes == nil || len(*savedOverride.Lanes) != 1 || (*savedOverride.Lanes)[0].Name != "frontend" {
		t.Fatalf("expected lanes saved via CLI, got %+v", savedOverride.Lanes)
	}
}
