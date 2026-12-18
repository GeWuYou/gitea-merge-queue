package main

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/GeWuYou/gitea-merge-queue/internal/updater"
)

func TestExecutorHappyPathAndDocker29Negotiation(t *testing.T) {
	var mu sync.Mutex
	var calls []string
	var createdPayload map[string]any

	dockerSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		calls = append(calls, r.Method+" "+r.URL.Path)
		mu.Unlock()

		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/version":
			_, _ = w.Write([]byte(`{"ApiVersion":"1.51"}`))
		case r.Method == http.MethodPost && r.URL.Path == "/v1.51/images/create":
			_, _ = w.Write([]byte(`{"status":"Pull complete"}` + "\n"))
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/tag"):
			w.WriteHeader(http.StatusCreated)
		case r.Method == http.MethodGet && r.URL.Path == "/v1.51/containers/gitea-merge-queue/json":
			_, _ = w.Write([]byte(`{
				"Id": "11112222333344445555",
				"Name": "/gitea-merge-queue",
				"Config": {"Hostname": "111122223333", "Image": "ghcr.io/gewuyou/gitea-merge-queue:0.1.0", "Env": ["A=1"]},
				"HostConfig": {"Memory": 268435456},
				"NetworkSettings": {"Networks": {"gitea_gitea": {"Aliases": ["gitea-merge-queue", "111122223333"]}}}
			}`))
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/stop"):
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/rename"):
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPost && r.URL.Path == "/v1.51/containers/create":
			raw, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(raw, &createdPayload)
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"Id":"newcontainerid"}`))
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/start"):
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodDelete && strings.Contains(r.URL.Path, "rollback"):
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("unexpected docker call: %s %s", r.Method, r.URL.String())
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer dockerSrv.Close()

	healthSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"status":"ok","version":"v0.2.0"}`))
	}))
	defer healthSrv.Close()

	digest := "sha256:" + strings.Repeat("b", 64)
	payload := updater.ApplyPayload{
		OperationID:   "op-1",
		FromVersion:   "v0.1.0",
		TargetVersion: "0.2.0",
		TargetTag:     "v0.2.0",
		ImageRef:      "ghcr.io/gewuyou/gitea-merge-queue@" + digest,
		ImageDigest:   digest,
	}

	exec := &Executor{
		docker:          NewDockerClientWithHTTP(dockerSrv.URL, dockerSrv.Client()),
		healthClient:    healthSrv.Client(),
		targetContainer: "gitea-merge-queue",
		allowedImage:    "ghcr.io/gewuyou/gitea-merge-queue",
		healthURL:       healthSrv.URL,
		stateDir:        t.TempDir(),
		healthTimeout:   2 * time.Second,
		pollInterval:    20 * time.Millisecond,
		logger:          slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	if err := exec.ValidatePayload(payload); err != nil {
		t.Fatalf("validate payload: %v", err)
	}
	res := exec.Execute(context.Background(), payload)
	if res.State != updater.StateSucceeded {
		t.Fatalf("expected succeeded, got %+v", res)
	}
	if createdPayload["Image"] != payload.ImageRef {
		t.Fatalf("expected recreated image %s, got %v", payload.ImageRef, createdPayload["Image"])
	}
	if _, hasOldHost := createdPayload["Hostname"]; hasOldHost {
		t.Fatalf("expected old container short-ID Hostname to be stripped, got %v", createdPayload["Hostname"])
	}
}

func TestExecutorAutomaticRollbackOnUnhealthyNewContainer(t *testing.T) {
	var rolledBackRename, restartedOld bool
	dockerSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/version":
			_, _ = w.Write([]byte(`{"ApiVersion":"1.51"}`))
		case r.URL.Path == "/v1.51/images/create":
			_, _ = w.Write([]byte(`{"status":"ok"}` + "\n"))
		case strings.HasSuffix(r.URL.Path, "/tag"):
			w.WriteHeader(http.StatusCreated)
		case r.URL.Path == "/v1.51/containers/gitea-merge-queue/json":
			_, _ = w.Write([]byte(`{"Id":"abc123456789","Config":{"Image":"old"},"HostConfig":{},"NetworkSettings":{"Networks":{}}}`))
		case strings.HasSuffix(r.URL.Path, "/stop"):
			w.WriteHeader(http.StatusNoContent)
		case strings.HasSuffix(r.URL.Path, "/rename"):
			if strings.Contains(r.URL.Path, "rollback") && r.URL.Query().Get("name") == "gitea-merge-queue" {
				rolledBackRename = true
			}
			w.WriteHeader(http.StatusNoContent)
		case r.URL.Path == "/v1.51/containers/create":
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"Id":"badnew"}`))
		case strings.HasSuffix(r.URL.Path, "/start"):
			if rolledBackRename {
				restartedOld = true
			}
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodDelete:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	defer dockerSrv.Close()

	badHealth := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer badHealth.Close()

	digest := "sha256:" + strings.Repeat("c", 64)
	exec := &Executor{
		docker:          NewDockerClientWithHTTP(dockerSrv.URL, dockerSrv.Client()),
		healthClient:    badHealth.Client(),
		targetContainer: "gitea-merge-queue",
		allowedImage:    "ghcr.io/gewuyou/gitea-merge-queue",
		healthURL:       badHealth.URL,
		stateDir:        t.TempDir(),
		healthTimeout:   120 * time.Millisecond,
		pollInterval:    20 * time.Millisecond,
		logger:          slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	res := exec.Execute(context.Background(), updater.ApplyPayload{
		OperationID:   "op-2",
		FromVersion:   "v0.1.0",
		TargetVersion: "0.2.0",
		TargetTag:     "v0.2.0",
		ImageRef:      "ghcr.io/gewuyou/gitea-merge-queue@" + digest,
		ImageDigest:   digest,
	})
	if res.State != updater.StateRolledBack || !rolledBackRename || !restartedOld {
		t.Fatalf("expected automatic rollback, got state=%s renamed=%v restarted=%v", res.State, rolledBackRename, restartedOld)
	}
}

func TestExecutorRejectsDisallowedImage(t *testing.T) {
	exec := &Executor{allowedImage: "ghcr.io/gewuyou/gitea-merge-queue"}
	err := exec.ValidatePayload(updater.ApplyPayload{
		OperationID:   "op-3",
		TargetVersion: "0.2.0",
		ImageDigest:   "sha256:" + strings.Repeat("d", 64),
		ImageRef:      "evil.io/other/image@sha256:" + strings.Repeat("d", 64),
	})
	if err == nil {
		t.Fatal("expected disallowed image to fail validation")
	}
}
