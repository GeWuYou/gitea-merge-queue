package handler_test

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/GeWuYou/mergerail/internal/api/generated"
	"github.com/GeWuYou/mergerail/internal/auth"
	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/handler"
	"github.com/GeWuYou/mergerail/internal/httpresponse"
	"github.com/GeWuYou/mergerail/internal/policy"
	"github.com/GeWuYou/mergerail/internal/realtime"
	"github.com/GeWuYou/mergerail/internal/router"
	"github.com/GeWuYou/mergerail/internal/scheduler"
	"github.com/GeWuYou/mergerail/internal/store/sqlite"
	"github.com/gin-gonic/gin"
)

func TestListSecurityAuditLogsRBACAndStreamTopicIsolation(t *testing.T) {
	r, viewerTok, operatorTok := newAuditRBACTestStack(t)
	assertAuditLogRBACResponses(t, r, viewerTok, operatorTok)

	// 2. SSE stream: operator does NOT receive "audit" topic; admin DOES receive "audit" topic.
	ts := httptest.NewServer(r)
	defer ts.Close()

	opTopics := readStreamConnectedTopics(t, ts.URL, operatorTok)
	if slices.Contains(opTopics, "audit") {
		t.Fatalf("operator stream must NOT include audit topic: %v", opTopics)
	}
	adminTopics := readStreamConnectedTopics(t, ts.URL, "admin-secret")
	if !slices.Contains(adminTopics, "audit") {
		t.Fatalf("admin stream must include audit topic: %v", adminTopics)
	}
}

func newAuditRBACTestStack(t *testing.T) (http.Handler, string, string) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	ctx := context.Background()
	rawStore, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "audit-rbac.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = rawStore.Close() })

	broker := realtime.NewBroker(realtime.WithCoalesceWindow(0))
	t.Cleanup(broker.Close)
	st := realtime.ObserveStore(rawStore, broker)

	fc := stubForge{}
	pm, err := policy.NewManager(ctx, st, fc, nil)
	if err != nil {
		t.Fatalf("policy manager: %v", err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	eng := scheduler.NewEngine(st, fc, pm, nil, logger)
	srv := handler.NewServer("test", "http://gitea:3000", "admin-secret", st, pm, eng, nil).
		WithRealtimeBroker(broker)
	r := router.New(srv, nil, httpresponse.NewWriter(logger), router.Options{WebEnabled: false})

	adminUser, err := rawStore.EnsureBreakGlassUser(ctx)
	if err != nil {
		t.Fatal(err)
	}
	adminActor := auth.Actor{
		UserID:       adminUser.ID,
		Username:     adminUser.Username,
		Role:         auth.RoleAdmin,
		Capabilities: auth.CapabilitiesForRole(auth.RoleAdmin),
	}
	_, viewerTok, err := srv.AuthService().CreateServiceAPIToken(ctx, adminActor, "viewer-tok", auth.RoleViewer, nil, 7)
	if err != nil {
		t.Fatal(err)
	}
	_, operatorTok, err := srv.AuthService().CreateServiceAPIToken(ctx, adminActor, "operator-tok", auth.RoleOperator, nil, 7)
	if err != nil {
		t.Fatal(err)
	}

	_ = st.AppendSecurityAudit(ctx, domain.SecurityAuditLog{
		Category:   domain.AuditCategoryAuth,
		Action:     domain.AuditActionTokenReplayRevoked,
		Result:     domain.AuditResultDenied,
		ActorType:  domain.AuditActorSystem,
		TargetType: "session",
		TargetID:   "abc12345",
		IPAddress:  "203.0.113.9",
		RequestID:  "req-audit-1",
		Summary:    "Revoked session family abc12345 after refresh token replay",
	})
	return r, viewerTok, operatorTok
}

func assertAuditLogRBACResponses(t *testing.T, r http.Handler, viewerTok, operatorTok string) {
	t.Helper()
	for _, tc := range []struct {
		name  string
		token string
		want  int
	}{
		{"unauthenticated", "", http.StatusUnauthorized},
		{"viewer", viewerTok, http.StatusForbidden},
		{"operator", operatorTok, http.StatusForbidden},
		{"admin", "admin-secret", http.StatusOK},
	} {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/audit-logs?category=auth&result=denied", nil)
		if tc.token != "" {
			req.Header.Set("Authorization", "Bearer "+tc.token)
		}
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != tc.want {
			t.Fatalf("%s GET /api/v1/audit-logs expected %d, got %d body=%s", tc.name, tc.want, rec.Code, rec.Body.String())
		}
		if tc.want == http.StatusOK {
			var body generated.SecurityAuditListResponse
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatalf("unmarshal audit response: %v", err)
			}
			if body.Total != 1 || len(body.Items) != 1 || body.Items[0].Action != string(domain.AuditActionTokenReplayRevoked) {
				t.Fatalf("unexpected audit response: %+v", body)
			}
		}
	}
}

func readStreamConnectedTopics(t *testing.T, tsURL, tok string) []string {
	t.Helper()
	sCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(sCtx, http.MethodGet, tsURL+"/api/v1/stream", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("stream GET: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	frame := readNextSSEFrame(t, bufio.NewReader(resp.Body))
	var payload struct {
		Topics []string `json:"topics"`
	}
	if err := json.Unmarshal([]byte(frame.data), &payload); err != nil {
		t.Fatalf("unmarshal connected frame: %v", err)
	}
	return payload.Topics
}
