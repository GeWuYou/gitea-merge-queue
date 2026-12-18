package handler_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/GeWuYou/gitea-merge-queue/internal/domain"
	"github.com/GeWuYou/gitea-merge-queue/internal/forge"
	"github.com/GeWuYou/gitea-merge-queue/internal/handler"
	"github.com/GeWuYou/gitea-merge-queue/internal/httpresponse"
	"github.com/GeWuYou/gitea-merge-queue/internal/policy"
	"github.com/GeWuYou/gitea-merge-queue/internal/router"
	"github.com/GeWuYou/gitea-merge-queue/internal/scheduler"
	"github.com/GeWuYou/gitea-merge-queue/internal/store/sqlite"
	"github.com/gin-gonic/gin"
)

type stubForge struct {
	forge.Client
}

func (stubForge) GetCurrentUser(context.Context) (forge.User, error) {
	return forge.User{ID: 1, Login: "merge-queue-bot"}, nil
}
func (stubForge) ListAccessibleRepos(context.Context) ([]forge.Repository, error) {
	return nil, nil
}
func (stubForge) GetFileContent(context.Context, string, string, string, string) ([]byte, bool, error) {
	return nil, false, nil
}

func TestHandlerAuthAndPolicyHotReload(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx := context.Background()
	st, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "api.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer func() { _ = st.Close() }()

	fc := stubForge{}
	pm, err := policy.NewManager(ctx, st, fc, nil)
	if err != nil {
		t.Fatalf("new policy manager: %v", err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	eng := scheduler.NewEngine(st, fc, pm, nil, logger)
	_, _ = eng.ProbeForge(ctx)

	srv := handler.NewServer("test", "http://gitea:3000", "admin-secret", st, pm, eng, nil)
	r := router.New(srv, nil, httpresponse.NewWriter(logger), router.Options{WebEnabled: false})

	// Unauthenticated health succeeds.
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/health", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("health expected 200, got %d", rec.Code)
	}

	// Protected endpoint without token -> 401.
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/overview", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("overview without auth expected 401, got %d", rec.Code)
	}

	// Protected endpoint with Bearer token -> 200.
	req := httptest.NewRequest(http.MethodGet, "/api/v1/policies/global", nil)
	req.Header.Set("Authorization", "Bearer admin-secret")
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("get global policy expected 200, got %d body=%s", rec.Code, rec.Body.String())
	}

	var gp domain.GlobalPolicy
	if err := json.Unmarshal(rec.Body.Bytes(), &gp); err != nil {
		t.Fatalf("decode global policy: %v", err)
	}
	gp.DryRun = false
	body, _ := json.Marshal(gp)
	putReq := httptest.NewRequest(http.MethodPut, "/api/v1/policies/global", bytes.NewReader(body))
	putReq.Header.Set("Authorization", "Bearer admin-secret")
	putReq.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, putReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("update global policy expected 200, got %d body=%s", rec.Code, rec.Body.String())
	}
	if pm.Global().DryRun {
		t.Fatal("expected hot-reloaded DryRun=false")
	}

	// System update endpoint requires auth and returns 200 with token.
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/system/update", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("system update without auth expected 401, got %d", rec.Code)
	}
	updReq := httptest.NewRequest(http.MethodGet, "/api/v1/system/update", nil)
	updReq.Header.Set("Authorization", "Bearer admin-secret")
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, updReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("system update with auth expected 200, got %d body=%s", rec.Code, rec.Body.String())
	}
}
