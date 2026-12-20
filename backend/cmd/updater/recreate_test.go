package main

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/GeWuYou/mergerail/internal/updater"
)

func TestExecutorHappyPathAndDocker29Negotiation(t *testing.T) {
	var mu sync.Mutex
	var calls []string
	var createdPayload map[string]any
	var deletedContainers []string
	var deletedImages []string
	inspectCount := 0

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
		case r.Method == http.MethodGet && r.URL.Path == "/v1.51/containers/mergerail/json":
			mu.Lock()
			inspectCount++
			n := inspectCount
			mu.Unlock()
			if n == 1 {
				_, _ = w.Write([]byte(`{
					"Id": "11112222333344445555",
					"Name": "/mergerail",
					"Image": "sha256:oldimageid0001",
					"Config": {"Hostname": "111122223333", "Image": "ghcr.io/gewuyou/mergerail:0.1.0", "Env": ["A=1"]},
					"HostConfig": {"Memory": 268435456},
					"NetworkSettings": {"Networks": {"gitea_gitea": {"Aliases": ["mergerail", "111122223333"]}}}
				}`))
			} else {
				_, _ = w.Write([]byte(`{
					"Id": "newcontainerid",
					"Name": "/mergerail",
					"Image": "sha256:newimageid0002",
					"Config": {"Image": "ghcr.io/gewuyou/mergerail:v0.2.0"}
				}`))
			}
		case r.Method == http.MethodGet && r.URL.Path == "/v1.51/containers/json":
			_, _ = w.Write([]byte(`[
				{"Id":"orphan-stopped","Names":["/mergerail-rollback-1700000000"],"State":"exited","ImageID":"sha256:olderimg"},
				{"Id":"orphan-running","Names":["/mergerail-rollback-1700000001"],"State":"running","ImageID":"sha256:olderimg"},
				{"Id":"other-svc","Names":["/gitea"],"State":"exited","ImageID":"sha256:giteaimg"}
			]`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1.51/images/json":
			_, _ = w.Write([]byte(`[
				{"Id":"sha256:newimageid0002","RepoTags":["ghcr.io/gewuyou/mergerail:v0.2.0","ghcr.io/gewuyou/mergerail:latest"],"RepoDigests":["ghcr.io/gewuyou/mergerail@sha256:newdigest"]},
				{"Id":"sha256:oldimageid0001","RepoTags":["ghcr.io/gewuyou/mergerail:v0.1.0"],"RepoDigests":["ghcr.io/gewuyou/mergerail@sha256:olddigest"]},
				{"Id":"sha256:danglingmr0003","RepoTags":["<none>:<none>"],"RepoDigests":["ghcr.io/gewuyou/mergerail@sha256:staledigest"]},
				{"Id":"sha256:sharedimg0004","RepoTags":["ghcr.io/gewuyou/mergerail:v0.0.9","custom/alias:keep"],"RepoDigests":[]},
				{"Id":"sha256:inuseimg0005","RepoTags":["ghcr.io/gewuyou/mergerail:v0.0.8"],"RepoDigests":[]},
				{"Id":"sha256:unrelated0006","RepoTags":["postgres:16"],"RepoDigests":["postgres@sha256:pg"]}
			]`))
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
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/v1.51/containers/"):
			name := strings.TrimPrefix(r.URL.Path, "/v1.51/containers/")
			mu.Lock()
			deletedContainers = append(deletedContainers, name)
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/v1.51/images/"):
			rawRef := strings.TrimPrefix(r.URL.EscapedPath(), "/v1.51/images/")
			ref, _ := url.PathUnescape(rawRef)
			mu.Lock()
			deletedImages = append(deletedImages, ref)
			mu.Unlock()
			switch ref {
			case "sha256:oldimageid0001":
				// Already deleted when final tag was removed.
				w.WriteHeader(http.StatusNotFound)
			case "ghcr.io/gewuyou/mergerail:v0.0.8", "sha256:inuseimg0005":
				w.WriteHeader(http.StatusConflict)
			default:
				w.WriteHeader(http.StatusOK)
			}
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
		ImageRef:      "ghcr.io/gewuyou/mergerail@" + digest,
		ImageDigest:   digest,
	}

	exec := &Executor{
		docker:          NewDockerClientWithHTTP(dockerSrv.URL, dockerSrv.Client()),
		healthClient:    healthSrv.Client(),
		targetContainer: "mergerail",
		allowedImage:    "ghcr.io/gewuyou/mergerail",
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
	if res.CleanupSummary == nil || res.CleanupSummary.Skipped {
		t.Fatalf("expected non-skipped cleanup summary, got %+v", res.CleanupSummary)
	}
	if res.CleanupSummary.RemovedContainers != 2 {
		t.Fatalf("expected 2 removed containers (current rollback + stopped orphan), got %+v (deleted=%v)", res.CleanupSummary, deletedContainers)
	}
	if res.CleanupSummary.RemovedImages != 2 {
		t.Fatalf("expected 2 removed images (old + dangling), got %+v (deleted=%v)", res.CleanupSummary, deletedImages)
	}
	for _, c := range deletedContainers {
		if c == "gitea" || c == "mergerail-rollback-1700000001" {
			t.Fatalf("must not delete running or unrelated container %q", c)
		}
	}
	for _, img := range deletedImages {
		if img == "sha256:newimageid0002" || img == "sha256:sharedimg0004" || img == "sha256:unrelated0006" || img == "postgres:16" {
			t.Fatalf("must not delete protected/foreign/unrelated image %q", img)
		}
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
		case r.URL.Path == "/v1.51/containers/mergerail/json":
			_, _ = w.Write([]byte(`{"Id":"abc123456789","Config":{"Image":"old"},"HostConfig":{},"NetworkSettings":{"Networks":{}}}`))
		case strings.HasSuffix(r.URL.Path, "/stop"):
			w.WriteHeader(http.StatusNoContent)
		case strings.HasSuffix(r.URL.Path, "/rename"):
			if strings.Contains(r.URL.Path, "rollback") && r.URL.Query().Get("name") == "mergerail" {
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
		targetContainer: "mergerail",
		allowedImage:    "ghcr.io/gewuyou/mergerail",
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
		ImageRef:      "ghcr.io/gewuyou/mergerail@" + digest,
		ImageDigest:   digest,
	})
	if res.State != updater.StateRolledBack || !rolledBackRename || !restartedOld {
		t.Fatalf("expected automatic rollback, got state=%s renamed=%v restarted=%v", res.State, rolledBackRename, restartedOld)
	}
	if res.CleanupSummary != nil {
		t.Fatalf("cleanup must not run on rollback, got %+v", res.CleanupSummary)
	}
}

func TestExecutorSkipsCleanupWhenDisabled(t *testing.T) {
	dockerSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/version":
			_, _ = w.Write([]byte(`{"ApiVersion":"1.51"}`))
		case r.Method == http.MethodPost && r.URL.Path == "/v1.51/images/create":
			_, _ = w.Write([]byte(`{"status":"ok"}` + "\n"))
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/tag"):
			w.WriteHeader(http.StatusCreated)
		case r.Method == http.MethodGet && r.URL.Path == "/v1.51/containers/mergerail/json":
			_, _ = w.Write([]byte(`{"Id":"old123","Image":"sha256:old","Config":{"Image":"old"},"HostConfig":{},"NetworkSettings":{"Networks":{}}}`))
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/stop"):
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/rename"):
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPost && r.URL.Path == "/v1.51/containers/create":
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"Id":"new123"}`))
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/start"):
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("cleanup disabled must not call %s %s", r.Method, r.URL.String())
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
	defer dockerSrv.Close()

	healthSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"status":"ok","version":"v0.2.0"}`))
	}))
	defer healthSrv.Close()

	digest := "sha256:" + strings.Repeat("e", 64)
	disable := false
	exec := &Executor{
		docker:          NewDockerClientWithHTTP(dockerSrv.URL, dockerSrv.Client()),
		healthClient:    healthSrv.Client(),
		targetContainer: "mergerail",
		allowedImage:    "ghcr.io/gewuyou/mergerail",
		healthURL:       healthSrv.URL,
		stateDir:        t.TempDir(),
		healthTimeout:   2 * time.Second,
		pollInterval:    20 * time.Millisecond,
		logger:          slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	res := exec.Execute(context.Background(), updater.ApplyPayload{
		OperationID:         "op-skip",
		FromVersion:         "v0.1.0",
		TargetVersion:       "0.2.0",
		TargetTag:           "v0.2.0",
		ImageRef:            "ghcr.io/gewuyou/mergerail@" + digest,
		ImageDigest:         digest,
		CleanupOldArtifacts: &disable,
	})
	if res.State != updater.StateSucceeded {
		t.Fatalf("expected succeeded, got %+v", res)
	}
	if res.CleanupSummary == nil || !res.CleanupSummary.Skipped || res.CleanupSummary.RemovedContainers != 0 || res.CleanupSummary.RemovedImages != 0 {
		t.Fatalf("expected skipped cleanup summary, got %+v", res.CleanupSummary)
	}
	if !strings.Contains(res.Message, "retained previous container & image") {
		t.Fatalf("expected retained notice in message, got %q", res.Message)
	}
}

func TestExecutorCleanupErrorsDoNotFailUpdate(t *testing.T) {
	dockerSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/version":
			_, _ = w.Write([]byte(`{"ApiVersion":"1.51"}`))
		case r.Method == http.MethodPost && r.URL.Path == "/v1.51/images/create":
			_, _ = w.Write([]byte(`{"status":"ok"}` + "\n"))
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/tag"):
			w.WriteHeader(http.StatusCreated)
		case r.Method == http.MethodGet && r.URL.Path == "/v1.51/containers/mergerail/json":
			_, _ = w.Write([]byte(`{"Id":"old123","Image":"sha256:old","Config":{"Image":"old"},"HostConfig":{},"NetworkSettings":{"Networks":{}}}`))
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/stop"):
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/rename"):
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPost && r.URL.Path == "/v1.51/containers/create":
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"Id":"new123"}`))
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/start"):
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/v1.51/containers/"):
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte("daemon busy"))
		case r.Method == http.MethodGet && r.URL.Path == "/v1.51/containers/json":
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte("list failed"))
		case r.Method == http.MethodGet && r.URL.Path == "/v1.51/images/json":
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte("images list failed"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer dockerSrv.Close()

	healthSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"status":"ok","version":"v0.2.0"}`))
	}))
	defer healthSrv.Close()

	digest := "sha256:" + strings.Repeat("f", 64)
	exec := &Executor{
		docker:          NewDockerClientWithHTTP(dockerSrv.URL, dockerSrv.Client()),
		healthClient:    healthSrv.Client(),
		targetContainer: "mergerail",
		allowedImage:    "ghcr.io/gewuyou/mergerail",
		healthURL:       healthSrv.URL,
		stateDir:        t.TempDir(),
		healthTimeout:   2 * time.Second,
		pollInterval:    20 * time.Millisecond,
		logger:          slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	res := exec.Execute(context.Background(), updater.ApplyPayload{
		OperationID:   "op-warn",
		FromVersion:   "v0.1.0",
		TargetVersion: "0.2.0",
		TargetTag:     "v0.2.0",
		ImageRef:      "ghcr.io/gewuyou/mergerail@" + digest,
		ImageDigest:   digest,
	})
	if res.State != updater.StateSucceeded {
		t.Fatalf("cleanup failure must never fail or roll back update, got %+v", res)
	}
	if res.CleanupSummary == nil || len(res.CleanupSummary.Warnings) < 3 {
		t.Fatalf("expected cleanup warnings recorded, got %+v", res.CleanupSummary)
	}
}

func TestExecutorCleanupContainerdDigestRepoTagsAndDanglingOCILabels(t *testing.T) {
	var mu sync.Mutex
	var deletedImages []string
	inspectCount := 0

	dockerSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/version":
			_, _ = w.Write([]byte(`{"ApiVersion":"1.55"}`))
		case r.Method == http.MethodPost && r.URL.Path == "/v1.55/images/create":
			_, _ = w.Write([]byte(`{"status":"Pull complete"}` + "\n"))
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/tag"):
			w.WriteHeader(http.StatusCreated)
		case r.Method == http.MethodGet && r.URL.Path == "/v1.55/containers/mergerail/json":
			mu.Lock()
			inspectCount++
			n := inspectCount
			mu.Unlock()
			if n == 1 {
				_, _ = w.Write([]byte(`{"Id":"oldctr","Name":"/mergerail","Image":"sha256:oldv11","Config":{"Image":"ghcr.io/gewuyou/mergerail@sha256:oldv11"},"HostConfig":{},"NetworkSettings":{"Networks":{}}}`))
			} else {
				_, _ = w.Write([]byte(`{"Id":"newctr","Name":"/mergerail","Image":"sha256:newv12","Config":{"Image":"ghcr.io/gewuyou/mergerail@sha256:newv12"}}`))
			}
		case r.Method == http.MethodGet && r.URL.Path == "/v1.55/containers/json":
			_, _ = w.Write([]byte(`[
				{"Id":"newctr","Names":["/mergerail"],"State":"running","ImageID":"sha256:newv12"},
				{"Id":"updctr","Names":["/mergerail-updater"],"State":"running","ImageID":"sha256:updateractive"}
			]`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1.55/images/json":
			_, _ = w.Write([]byte(`[
				{"Id":"sha256:newv12","RepoTags":["ghcr.io/gewuyou/mergerail:latest","ghcr.io/gewuyou/mergerail:v0.12.0","ghcr.io/gewuyou/mergerail@sha256:newv12"],"RepoDigests":["ghcr.io/gewuyou/mergerail@sha256:newv12"],"Labels":{"org.opencontainers.image.source":"https://github.com/GeWuYou/mergerail"}},
				{"Id":"sha256:oldv11","RepoTags":["ghcr.io/gewuyou/mergerail:v0.11.0","ghcr.io/gewuyou/mergerail@sha256:oldv11"],"RepoDigests":["ghcr.io/gewuyou/mergerail@sha256:oldv11"],"Labels":{"org.opencontainers.image.source":"https://github.com/GeWuYou/mergerail"}},
				{"Id":"sha256:danglingmr","RepoTags":[],"RepoDigests":[],"Labels":{"org.opencontainers.image.source":"https://github.com/GeWuYou/mergerail"}},
				{"Id":"sha256:updateractive","RepoTags":["ghcr.io/gewuyou/mergerail-updater:latest"],"RepoDigests":["ghcr.io/gewuyou/mergerail-updater@sha256:updateractive"],"Labels":{"org.opencontainers.image.source":"https://github.com/GeWuYou/mergerail"}},
				{"Id":"sha256:danglingother","RepoTags":[],"RepoDigests":[],"Labels":{"org.opencontainers.image.source":"https://github.com/other/repo"}},
				{"Id":"sha256:danglingunlabeled","RepoTags":[],"RepoDigests":[],"Labels":{}}
			]`))
		case r.Method == http.MethodPost && (strings.HasSuffix(r.URL.Path, "/stop") || strings.HasSuffix(r.URL.Path, "/rename") || strings.HasSuffix(r.URL.Path, "/start")):
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPost && r.URL.Path == "/v1.55/containers/create":
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"Id":"newctr"}`))
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/v1.55/containers/"):
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/v1.55/images/"):
			rawRef := strings.TrimPrefix(r.URL.EscapedPath(), "/v1.55/images/")
			ref, _ := url.PathUnescape(rawRef)
			mu.Lock()
			deletedImages = append(deletedImages, ref)
			mu.Unlock()
			if ref == "sha256:oldv11" {
				// Already removed after final digest ref deletion on containerd image store.
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.WriteHeader(http.StatusOK)
		default:
			t.Errorf("unexpected docker call: %s %s", r.Method, r.URL.String())
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer dockerSrv.Close()

	healthSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"status":"ok","version":"v0.12.0"}`))
	}))
	defer healthSrv.Close()

	digest := "sha256:" + strings.Repeat("a", 64)
	exec := &Executor{
		docker:          NewDockerClientWithHTTP(dockerSrv.URL, dockerSrv.Client()),
		healthClient:    healthSrv.Client(),
		targetContainer: "mergerail",
		allowedImage:    "ghcr.io/gewuyou/mergerail",
		healthURL:       healthSrv.URL,
		stateDir:        t.TempDir(),
		healthTimeout:   2 * time.Second,
		pollInterval:    20 * time.Millisecond,
		logger:          slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	res := exec.Execute(context.Background(), updater.ApplyPayload{
		OperationID:   "op-containerd",
		FromVersion:   "v0.11.0",
		TargetVersion: "0.12.0",
		TargetTag:     "v0.12.0",
		ImageRef:      "ghcr.io/gewuyou/mergerail@" + digest,
		ImageDigest:   digest,
	})
	if res.State != updater.StateSucceeded {
		t.Fatalf("expected succeeded, got %+v", res)
	}
	if res.CleanupSummary == nil || res.CleanupSummary.RemovedImages != 2 {
		t.Fatalf("expected 2 removed images (containerd oldv11 + dangling OCI mergerail), got %+v (deleted=%v)", res.CleanupSummary, deletedImages)
	}
	seen := make(map[string]bool, len(deletedImages))
	for _, ref := range deletedImages {
		seen[ref] = true
	}
	for _, want := range []string{
		"ghcr.io/gewuyou/mergerail:v0.11.0",
		"ghcr.io/gewuyou/mergerail@sha256:oldv11",
		"sha256:danglingmr",
	} {
		if !seen[want] {
			t.Fatalf("expected %q in deleted images %v", want, deletedImages)
		}
	}
	for _, forbidden := range []string{
		"sha256:newv12",
		"sha256:updateractive",
		"ghcr.io/gewuyou/mergerail-updater:latest",
		"sha256:danglingother",
		"sha256:danglingunlabeled",
	} {
		if seen[forbidden] {
			t.Fatalf("must not delete protected/unrelated image %q (deleted=%v)", forbidden, deletedImages)
		}
	}
}

func TestExecutorRejectsDisallowedImage(t *testing.T) {
	exec := &Executor{allowedImage: "ghcr.io/gewuyou/mergerail"}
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
