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
	"strings"
	"testing"
	"time"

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

type sseFrame struct {
	event string
	data  string
}

func readNextSSEFrame(t *testing.T, r *bufio.Reader) sseFrame {
	t.Helper()
	var frame sseFrame
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			t.Fatalf("read SSE line: %v", err)
		}
		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			if frame.event != "" || frame.data != "" {
				return frame
			}
			continue
		}
		if v, ok := strings.CutPrefix(line, "event: "); ok {
			frame.event = v
		} else if v, ok := strings.CutPrefix(line, "data: "); ok {
			frame.data = v
		}
	}
}

func TestStreamAuthCapabilityFilteringAndRealtimeEvents(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx := context.Background()
	rawStore, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "stream.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer func() { _ = rawStore.Close() }()

	broker := realtime.NewBroker(realtime.WithCoalesceWindow(15 * time.Millisecond))
	defer broker.Close()

	st := realtime.ObserveStore(rawStore, broker)
	fc := stubForge{}
	pm, err := policy.NewManager(ctx, st, fc, nil)
	if err != nil {
		t.Fatalf("new policy manager: %v", err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	eng := scheduler.NewEngine(st, fc, pm, nil, logger)
	_, _ = eng.ProbeForge(ctx)

	srv := handler.NewServer("test", "http://gitea:3000", "admin-secret", st, pm, eng, nil).
		WithRealtimeBroker(broker).
		WithStreamHeartbeat(80 * time.Millisecond)
	r := router.New(srv, nil, httpresponse.NewWriter(logger), router.Options{WebEnabled: false})

	ts := httptest.NewServer(r)
	defer ts.Close()

	// 1. Unauthenticated request must return 401 and reject query-string tokens.
	resp, err := http.Get(ts.URL + "/api/v1/stream?token=admin-secret")
	if err != nil {
		t.Fatalf("unauth GET: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without Bearer header, got %d", resp.StatusCode)
	}

	// 2. Create a metrics.read-only scoped API token -> must return 403.
	adminUser, err := rawStore.EnsureBreakGlassUser(ctx)
	if err != nil {
		t.Fatalf("ensure break-glass user: %v", err)
	}
	adminActor := auth.Actor{
		UserID:       adminUser.ID,
		Username:     adminUser.Username,
		Role:         auth.RoleAdmin,
		Capabilities: auth.CapabilitiesForRole(auth.RoleAdmin),
	}
	_, metricsTok, err := srv.AuthService().CreateServiceAPIToken(
		ctx, adminActor, "metrics-only", auth.RoleViewer, []string{string(auth.CapMetricsRead)}, 7,
	)
	if err != nil {
		t.Fatalf("create metrics token: %v", err)
	}
	req403, _ := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL+"/api/v1/stream", nil)
	req403.Header.Set("Authorization", "Bearer "+metricsTok)
	resp403, err := http.DefaultClient.Do(req403)
	if err != nil {
		t.Fatalf("metrics token GET: %v", err)
	}
	_ = resp403.Body.Close()
	if resp403.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for metrics.read-only token, got %d", resp403.StatusCode)
	}

	// 3. Create a queues.read-only scoped API token -> only receives queues invalidations (R1).
	_, queuesTok, err := srv.AuthService().CreateServiceAPIToken(
		ctx, adminActor, "queues-only", auth.RoleViewer, []string{string(auth.CapQueuesRead)}, 7,
	)
	if err != nil {
		t.Fatalf("create queues token: %v", err)
	}

	streamCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(streamCtx, http.MethodGet, ts.URL+"/api/v1/stream", nil)
	req.Header.Set("Authorization", "Bearer "+queuesTok)
	streamResp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("stream GET: %v", err)
	}
	defer func() { _ = streamResp.Body.Close() }()

	if streamResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d", streamResp.StatusCode)
	}
	if ct := streamResp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Fatalf("unexpected Content-Type: %q", ct)
	}
	if buf := streamResp.Header.Get("X-Accel-Buffering"); buf != "no" {
		t.Fatalf("expected X-Accel-Buffering=no, got %q", buf)
	}

	reader := bufio.NewReader(streamResp.Body)
	first := readNextSSEFrame(t, reader)
	if first.event != "connected" {
		t.Fatalf("expected connected frame first, got %+v", first)
	}
	var connPayload struct {
		Topics []string `json:"topics"`
	}
	if err := json.Unmarshal([]byte(first.data), &connPayload); err != nil {
		t.Fatalf("unmarshal connected: %v", err)
	}
	if !slices.Equal(connPayload.Topics, []string{"queues"}) {
		t.Fatalf("connected topics = %v, want [queues]", connPayload.Topics)
	}

	// Publish unauthorized settings topic, then real store queue write; only queues must arrive.
	broker.Publish(realtime.TopicSettings)
	if _, err := st.UpsertQueueItem(ctx, domain.QueueItem{
		RepoFullName: "acme/demo",
		PRNumber:     42,
		BaseBranch:   "main",
		HeadSHA:      "deadbeef",
		State:        domain.StateQueued,
	}); err != nil {
		t.Fatalf("UpsertQueueItem: %v", err)
	}

	var gotInvalidate, gotHeartbeat bool
	for !gotInvalidate || !gotHeartbeat {
		f := readNextSSEFrame(t, reader)
		switch f.event {
		case "invalidate":
			var p struct {
				Topics []string `json:"topics"`
			}
			if err := json.Unmarshal([]byte(f.data), &p); err != nil {
				t.Fatalf("unmarshal invalidate: %v", err)
			}
			if !slices.Equal(p.Topics, []string{"queues"}) {
				t.Fatalf("invalidate topics = %v, want [queues]", p.Topics)
			}
			gotInvalidate = true
		case "heartbeat":
			gotHeartbeat = true
		}
	}

	// Broker close terminates the SSE stream cleanly so http.Server.Shutdown never hangs.
	broker.Close()
	buf := make([]byte, 16)
	for {
		_, err := reader.Read(buf)
		if err == io.EOF {
			break
		}
		if err != nil {
			break
		}
	}
}
