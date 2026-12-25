package main

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/GeWuYou/mergerail/internal/updater"
)

type happyPathDockerMock struct {
	mu                sync.Mutex
	calls             []string
	createdPayload    map[string]any
	deletedContainers []string
	deletedImages     []string
	inspectCount      int
}

func (m *happyPathDockerMock) serveHTTP(t *testing.T, w http.ResponseWriter, r *http.Request) {
	m.mu.Lock()
	m.calls = append(m.calls, r.Method+" "+r.URL.Path)
	m.mu.Unlock()

	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/version":
		_, _ = w.Write([]byte(`{"ApiVersion":"1.51"}`))
	case r.Method == http.MethodPost && r.URL.Path == "/v1.51/images/create":
		_, _ = w.Write([]byte(`{"status":"Pull complete"}` + "\n"))
	case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/tag"):
		w.WriteHeader(http.StatusCreated)
	case r.Method == http.MethodGet && r.URL.Path == "/v1.51/containers/mergerail/json":
		m.serveInspect(w)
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
	case r.Method == http.MethodPost && (strings.HasSuffix(r.URL.Path, "/stop") || strings.HasSuffix(r.URL.Path, "/rename") || strings.HasSuffix(r.URL.Path, "/start")):
		w.WriteHeader(http.StatusNoContent)
	case r.Method == http.MethodPost && r.URL.Path == "/v1.51/containers/create":
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &m.createdPayload)
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"Id":"newcontainerid"}`))
	case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/v1.51/containers/"):
		m.serveDeleteContainer(w, r)
	case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/v1.51/images/"):
		m.serveDeleteImage(w, r)
	default:
		t.Errorf("unexpected docker call: %s %s", r.Method, r.URL.String())
		w.WriteHeader(http.StatusNotFound)
	}
}

func (m *happyPathDockerMock) serveInspect(w http.ResponseWriter) {
	m.mu.Lock()
	m.inspectCount++
	n := m.inspectCount
	m.mu.Unlock()
	if n == 1 {
		_, _ = w.Write([]byte(`{
			"Id": "11112222333344445555",
			"Name": "/mergerail",
			"Image": "sha256:oldimageid0001",
			"Config": {"Hostname": "111122223333", "Image": "ghcr.io/gewuyou/mergerail:0.1.0", "Env": ["A=1"]},
			"HostConfig": {"Memory": 268435456},
			"NetworkSettings": {"Networks": {"gitea_gitea": {"Aliases": ["mergerail", "111122223333"]}}}
		}`))
		return
	}
	_, _ = w.Write([]byte(`{
		"Id": "newcontainerid",
		"Name": "/mergerail",
		"Image": "sha256:newimageid0002",
		"Config": {"Image": "ghcr.io/gewuyou/mergerail:v0.2.0"}
	}`))
}

func (m *happyPathDockerMock) serveDeleteContainer(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(r.URL.Path, "/v1.51/containers/")
	m.mu.Lock()
	m.deletedContainers = append(m.deletedContainers, name)
	m.mu.Unlock()
	w.WriteHeader(http.StatusNoContent)
}

func (m *happyPathDockerMock) serveDeleteImage(w http.ResponseWriter, r *http.Request) {
	rawRef := strings.TrimPrefix(r.URL.EscapedPath(), "/v1.51/images/")
	ref, _ := url.PathUnescape(rawRef)
	m.mu.Lock()
	m.deletedImages = append(m.deletedImages, ref)
	m.mu.Unlock()
	switch ref {
	case "sha256:oldimageid0001":
		// Already deleted when final tag was removed.
		w.WriteHeader(http.StatusNotFound)
	case "ghcr.io/gewuyou/mergerail:v0.0.8", "sha256:inuseimg0005":
		w.WriteHeader(http.StatusConflict)
	default:
		w.WriteHeader(http.StatusOK)
	}
}

func TestExecutorHappyPathAndDocker29Negotiation(t *testing.T) {
	mock := &happyPathDockerMock{}
	dockerSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mock.serveHTTP(t, w, r)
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
	assertHappyPathResult(t, res, payload, mock)
}

func assertHappyPathResult(t *testing.T, res updater.OperationStatus, payload updater.ApplyPayload, mock *happyPathDockerMock) {
	t.Helper()
	if res.State != updater.StateSucceeded {
		t.Fatalf("expected succeeded, got %+v", res)
	}
	if mock.createdPayload["Image"] != payload.ImageRef {
		t.Fatalf("expected recreated image %s, got %v", payload.ImageRef, mock.createdPayload["Image"])
	}
	if _, hasOldHost := mock.createdPayload["Hostname"]; hasOldHost {
		t.Fatalf("expected old container short-ID Hostname to be stripped, got %v", mock.createdPayload["Hostname"])
	}
	if res.CleanupSummary == nil || res.CleanupSummary.Skipped {
		t.Fatalf("expected non-skipped cleanup summary, got %+v", res.CleanupSummary)
	}
	if res.CleanupSummary.RemovedContainers != 2 {
		t.Fatalf("expected 2 removed containers (current rollback + stopped orphan), got %+v (deleted=%v)", res.CleanupSummary, mock.deletedContainers)
	}
	if res.CleanupSummary.RemovedImages != 2 {
		t.Fatalf("expected 2 removed images (old + dangling), got %+v (deleted=%v)", res.CleanupSummary, mock.deletedImages)
	}
	assertNoneInSlice(t, "container", mock.deletedContainers, "gitea", "mergerail-rollback-1700000001")
	assertNoneInSlice(t, "image", mock.deletedImages, "sha256:newimageid0002", "sha256:sharedimg0004", "sha256:unrelated0006", "postgres:16")
}

func assertNoneInSlice(t *testing.T, label string, items []string, forbidden ...string) {
	t.Helper()
	for _, item := range items {
		for _, f := range forbidden {
			if item == f {
				t.Fatalf("must not delete protected/unrelated %s %q", label, item)
			}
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

type containerdDockerMock struct {
	mu            sync.Mutex
	deletedImages []string
	inspectCount  int
}

func (m *containerdDockerMock) serveHTTP(t *testing.T, w http.ResponseWriter, r *http.Request) {
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/version":
		_, _ = w.Write([]byte(`{"ApiVersion":"1.55"}`))
	case r.Method == http.MethodPost && r.URL.Path == "/v1.55/images/create":
		_, _ = w.Write([]byte(`{"status":"Pull complete"}` + "\n"))
	case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/tag"):
		w.WriteHeader(http.StatusCreated)
	case r.Method == http.MethodGet && r.URL.Path == "/v1.55/containers/mergerail/json":
		m.serveInspect(w)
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
		m.serveDeleteImage(w, r)
	default:
		t.Errorf("unexpected docker call: %s %s", r.Method, r.URL.String())
		w.WriteHeader(http.StatusNotFound)
	}
}

func (m *containerdDockerMock) serveInspect(w http.ResponseWriter) {
	m.mu.Lock()
	m.inspectCount++
	n := m.inspectCount
	m.mu.Unlock()
	if n == 1 {
		_, _ = w.Write([]byte(`{"Id":"oldctr","Name":"/mergerail","Image":"sha256:oldv11","Config":{"Image":"ghcr.io/gewuyou/mergerail@sha256:oldv11"},"HostConfig":{},"NetworkSettings":{"Networks":{}}}`))
		return
	}
	_, _ = w.Write([]byte(`{"Id":"newctr","Name":"/mergerail","Image":"sha256:newv12","Config":{"Image":"ghcr.io/gewuyou/mergerail@sha256:newv12"}}`))
}

func (m *containerdDockerMock) serveDeleteImage(w http.ResponseWriter, r *http.Request) {
	rawRef := strings.TrimPrefix(r.URL.EscapedPath(), "/v1.55/images/")
	ref, _ := url.PathUnescape(rawRef)
	m.mu.Lock()
	m.deletedImages = append(m.deletedImages, ref)
	m.mu.Unlock()
	if ref == "sha256:oldv11" {
		// Already removed after final digest ref deletion on containerd image store.
		w.WriteHeader(http.StatusNotFound)
		return
	}
	w.WriteHeader(http.StatusOK)
}

func TestExecutorCleanupContainerdDigestRepoTagsAndDanglingOCILabels(t *testing.T) {
	mock := &containerdDockerMock{}
	dockerSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mock.serveHTTP(t, w, r)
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
		t.Fatalf("expected 2 removed images (containerd oldv11 + dangling OCI mergerail), got %+v (deleted=%v)", res.CleanupSummary, mock.deletedImages)
	}
	assertDeletedImageSet(t, mock.deletedImages,
		[]string{"ghcr.io/gewuyou/mergerail:v0.11.0", "ghcr.io/gewuyou/mergerail@sha256:oldv11", "sha256:danglingmr"},
		[]string{"sha256:newv12", "sha256:updateractive", "ghcr.io/gewuyou/mergerail-updater:latest", "sha256:danglingother", "sha256:danglingunlabeled"},
	)
}

func assertDeletedImageSet(t *testing.T, deletedImages, wantList, forbiddenList []string) {
	t.Helper()
	seen := make(map[string]bool, len(deletedImages))
	for _, ref := range deletedImages {
		seen[ref] = true
	}
	for _, want := range wantList {
		if !seen[want] {
			t.Fatalf("expected %q in deleted images %v", want, deletedImages)
		}
	}
	for _, forbidden := range forbiddenList {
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

func TestExecutorWriteStatusConcurrentRace(t *testing.T) {
	stateDir := filepath.Join(t.TempDir(), "update")
	exec := &Executor{
		stateDir: stateDir,
		logger:   slog.New(slog.NewTextHandler(io.Discard, nil)),
	}

	var wg sync.WaitGroup
	for g := range 16 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := range 15 {
				exec.writeStatus(updater.OperationStatus{
					OperationID:   "op-exec-race",
					State:         updater.StatePulling,
					Progress:      (id + i) % 100,
					FromVersion:   "v0.12.0",
					TargetVersion: "v0.13.0",
					Message:       "concurrent executor status",
				})
			}
		}(g)
	}
	wg.Wait()

	raw, err := os.ReadFile(filepath.Join(stateDir, "status.json"))
	if err != nil {
		t.Fatalf("read final status.json: %v", err)
	}
	var st updater.OperationStatus
	if err := json.Unmarshal(raw, &st); err != nil {
		t.Fatalf("final status.json is invalid JSON: %v", err)
	}
	if st.OperationID != "op-exec-race" {
		t.Fatalf("unexpected operation_id: %+v", st)
	}
	matches, err := filepath.Glob(filepath.Join(stateDir, "status.json.*.tmp"))
	if err != nil {
		t.Fatalf("glob temp files: %v", err)
	}
	if len(matches) != 0 {
		t.Fatalf("expected zero leftover temp status files, got %v", matches)
	}
}

func TestExecutorReadyVerificationAndFallback(t *testing.T) {
	// 1. /api/v1/ready returns 503 twice then 200 ready -> probe succeeds after retry.
	var readyHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/health":
			_, _ = w.Write([]byte(`{"status":"ok","version":"v0.2.0"}`))
		case "/api/v1/ready":
			if readyHits.Add(1) < 3 {
				w.WriteHeader(http.StatusServiceUnavailable)
				_, _ = w.Write([]byte(`{"code":"not_ready"}`))
				return
			}
			_, _ = w.Write([]byte(`{"status":"ready","db_ok":true,"forge_ok":true}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	exec := &Executor{
		healthClient:  srv.Client(),
		healthURL:     srv.URL + "/api/v1/health",
		healthTimeout: 2 * time.Second,
		pollInterval:  10 * time.Millisecond,
	}
	if err := exec.waitForHealthyVersion(context.Background(), "0.2.0"); err != nil {
		t.Fatalf("expected ready verification to pass on 3rd attempt, got %v", err)
	}
	if got := readyHits.Load(); got != 3 {
		t.Fatalf("expected 3 /api/v1/ready probes, got %d", got)
	}

	// 2. /api/v1/ready stays 503 -> waitForHealthyVersion fails so caller rolls back.
	notReadySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/health":
			_, _ = w.Write([]byte(`{"status":"ok","version":"v0.2.0"}`))
		case "/api/v1/ready":
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	}))
	defer notReadySrv.Close()

	exec2 := &Executor{
		healthClient:  notReadySrv.Client(),
		healthURL:     notReadySrv.URL + "/api/v1/health",
		healthTimeout: 120 * time.Millisecond,
		pollInterval:  15 * time.Millisecond,
	}
	if err := exec2.waitForHealthyVersion(context.Background(), "0.2.0"); err == nil {
		t.Fatal("expected persistent 503 on /api/v1/ready to fail health verification")
	}

	// 3. /api/v1/ready returns 404 (legacy target) -> falls back gracefully to /api/v1/health.
	legacySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/health" {
			_, _ = w.Write([]byte(`{"status":"ok","version":"v0.2.0"}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer legacySrv.Close()

	exec3 := &Executor{
		healthClient:  legacySrv.Client(),
		healthURL:     legacySrv.URL + "/api/v1/health",
		healthTimeout: time.Second,
		pollInterval:  10 * time.Millisecond,
	}
	if err := exec3.waitForHealthyVersion(context.Background(), "0.2.0"); err != nil {
		t.Fatalf("expected 404 /api/v1/ready to fall back to /api/v1/health, got %v", err)
	}
}

func TestExecutorStartAsyncAndWaitDrainsInFlightUpdate(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	dockerSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/version" {
			close(started)
			<-release
			_, _ = w.Write([]byte(`{"ApiVersion":"1.51"}`))
			return
		}
		// Return error after version check so Execute completes quickly once released.
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer dockerSrv.Close()

	digest := "sha256:" + strings.Repeat("9", 64)
	exec := &Executor{
		docker:          NewDockerClientWithHTTP(dockerSrv.URL, dockerSrv.Client()),
		healthClient:    dockerSrv.Client(),
		targetContainer: "mergerail",
		allowedImage:    "ghcr.io/gewuyou/mergerail",
		healthURL:       dockerSrv.URL + "/api/v1/health",
		stateDir:        t.TempDir(),
		logger:          slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	payload := updater.ApplyPayload{
		OperationID:   "op-drain",
		FromVersion:   "v0.1.0",
		TargetVersion: "0.2.0",
		TargetTag:     "v0.2.0",
		ImageRef:      "ghcr.io/gewuyou/mergerail@" + digest,
		ImageDigest:   digest,
	}
	if !exec.StartAsync(payload) {
		t.Fatal("expected StartAsync to accept initial payload")
	}

	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("async update did not start")
	}

	waitDone := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		waitDone <- exec.Wait(ctx)
	}()

	select {
	case err := <-waitDone:
		t.Fatalf("Wait returned while update was still in flight: %v", err)
	case <-time.After(50 * time.Millisecond):
	}

	// After Wait has started, new StartAsync must be rejected.
	if exec.StartAsync(payload) {
		t.Fatal("expected StartAsync rejected while shutting down")
	}

	close(release)
	select {
	case err := <-waitDone:
		if err != nil {
			t.Fatalf("Wait failed: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Wait timed out after releasing in-flight update")
	}
}
