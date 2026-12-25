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
	"github.com/GeWuYou/mergerail/internal/forge"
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

func mustCreateStreamAPIToken(t *testing.T, srv *handler.Server, rawStore *sqlite.Store, name string, role auth.Role, scopes []string) string {
	t.Helper()
	ctx := context.Background()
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
	_, tok, err := srv.AuthService().CreateServiceAPIToken(ctx, adminActor, name, role, scopes, 7)
	if err != nil {
		t.Fatalf("create %s token: %v", name, err)
	}
	return tok
}

func assertSSEFrameTopics(t *testing.T, frame sseFrame, wantEvent string, wantTopics []string) {
	t.Helper()
	if wantEvent != "" && frame.event != wantEvent {
		t.Fatalf("expected %s frame, got %+v", wantEvent, frame)
	}
	var payload struct {
		Topics []string `json:"topics"`
	}
	if err := json.Unmarshal([]byte(frame.data), &payload); err != nil {
		t.Fatalf("unmarshal %s frame: %v", frame.event, err)
	}
	if !slices.Equal(payload.Topics, wantTopics) {
		t.Fatalf("%s topics = %v, want %v", frame.event, payload.Topics, wantTopics)
	}
}

func assertStreamGuardRejections(t *testing.T, baseURL, metricsTok string) {
	t.Helper()
	resp, err := http.Get(baseURL + "/api/v1/stream?token=admin-secret")
	if err != nil {
		t.Fatalf("unauth GET: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without Bearer header, got %d", resp.StatusCode)
	}
	req403, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, baseURL+"/api/v1/stream", nil)
	req403.Header.Set("Authorization", "Bearer "+metricsTok)
	resp403, err := http.DefaultClient.Do(req403)
	if err != nil {
		t.Fatalf("metrics token GET: %v", err)
	}
	_ = resp403.Body.Close()
	if resp403.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for metrics.read-only token, got %d", resp403.StatusCode)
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

	metricsTok := mustCreateStreamAPIToken(t, srv, rawStore, "metrics-only", auth.RoleViewer, []string{string(auth.CapMetricsRead)})
	assertStreamGuardRejections(t, ts.URL, metricsTok)

	queuesTok := mustCreateStreamAPIToken(t, srv, rawStore, "queues-only", auth.RoleViewer, []string{string(auth.CapQueuesRead)})
	streamCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(streamCtx, http.MethodGet, ts.URL+"/api/v1/stream", nil)
	req.Header.Set("Authorization", "Bearer "+queuesTok)
	streamResp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("stream GET: %v", err)
	}
	defer func() { _ = streamResp.Body.Close() }()

	if streamResp.StatusCode != http.StatusOK || !strings.HasPrefix(streamResp.Header.Get("Content-Type"), "text/event-stream") || streamResp.Header.Get("X-Accel-Buffering") != "no" {
		t.Fatalf("unexpected stream headers/status: code=%d ct=%q buf=%q", streamResp.StatusCode, streamResp.Header.Get("Content-Type"), streamResp.Header.Get("X-Accel-Buffering"))
	}

	reader := bufio.NewReader(streamResp.Body)
	assertSSEFrameTopics(t, readNextSSEFrame(t, reader), "connected", []string{"queues"})

	broker.Publish(realtime.TopicSettings)
	if _, err := st.UpsertQueueItem(ctx, domain.QueueItem{
		RepoFullName: "acme/demo", PRNumber: 42, BaseBranch: "main", HeadSHA: "deadbeef", State: domain.StateQueued,
	}); err != nil {
		t.Fatalf("UpsertQueueItem: %v", err)
	}

	var gotInvalidate, gotHeartbeat bool
	for !gotInvalidate || !gotHeartbeat {
		f := readNextSSEFrame(t, reader)
		switch f.event {
		case "invalidate":
			assertSSEFrameTopics(t, f, "invalidate", []string{"queues"})
			gotInvalidate = true
		case "heartbeat":
			gotHeartbeat = true
		}
	}

	broker.Close()
	buf := make([]byte, 16)
	for {
		if _, err := reader.Read(buf); err != nil {
			break
		}
	}
}

type mutableReposForge struct {
	stubForge
	repos []forge.Repository
}

func (f *mutableReposForge) ListAccessibleRepos(context.Context) ([]forge.Repository, error) {
	out := make([]forge.Repository, len(f.repos))
	copy(out, f.repos)
	return out, nil
}
func (f *mutableReposForge) ListBranchProtections(context.Context, string, string) ([]forge.BranchProtection, error) {
	return nil, nil
}
func (f *mutableReposForge) CreateLabel(_ context.Context, _, _, name, color, _ string) (forge.Label, error) {
	return forge.Label{ID: 99, Name: name, Color: color}, nil
}
func (f *mutableReposForge) UpdateRepoSettings(_ context.Context, owner, repo string, _ forge.RepoSettingsPatch) (forge.Repository, error) {
	return forge.Repository{FullName: owner + "/" + repo, DefaultBranch: "main", AllowFastForwardOnlyMerge: true, AllowManualMerge: true, AutodetectManualMerge: true}, nil
}

func expectBrokerTopics(t *testing.T, sub *realtime.Subscriber, want []realtime.Topic, msg string) {
	t.Helper()
	select {
	case got := <-sub.Events():
		if !slices.Equal(got, want) {
			t.Fatalf("%s: got %v, want %v", msg, got, want)
		}
	case <-time.After(200 * time.Millisecond):
		t.Fatalf("%s: timed out waiting for broadcast", msg)
	}
}

func expectNoBrokerTopics(t *testing.T, sub *realtime.Subscriber, msg string) {
	t.Helper()
	select {
	case got := <-sub.Events():
		t.Fatalf("%s: got unexpected broadcast %v", msg, got)
	case <-time.After(50 * time.Millisecond):
	}
}

func assertDashboardReadStreamTopics(t *testing.T, r http.Handler, srv *handler.Server, rawStore *sqlite.Store, broker *realtime.Broker) {
	t.Helper()
	ts := httptest.NewServer(r)
	defer ts.Close()

	dashTok := mustCreateStreamAPIToken(t, srv, rawStore, "dash-only", auth.RoleViewer, []string{string(auth.CapDashboardRead)})
	streamCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(streamCtx, http.MethodGet, ts.URL+"/api/v1/stream", nil)
	req.Header.Set("Authorization", "Bearer "+dashTok)
	streamResp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("stream GET: %v", err)
	}
	defer func() { _ = streamResp.Body.Close() }()

	reader := bufio.NewReader(streamResp.Body)
	assertSSEFrameTopics(t, readNextSSEFrame(t, reader), "", []string{"access", "analytics", "overview", "update"})
	broker.Publish(realtime.TopicAccess, realtime.TopicUpdate)
	assertSSEFrameTopics(t, readNextSSEFrame(t, reader), "", []string{"access", "update"})
}

func TestReposGetDoesNotSelfTriggerSSEAndMutationsPublishTopics(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx := context.Background()
	rawStore, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "repos-sse.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer func() { _ = rawStore.Close() }()

	broker := realtime.NewBroker(realtime.WithCoalesceWindow(0))
	defer broker.Close()

	st := realtime.ObserveStore(rawStore, broker)
	fc := &mutableReposForge{
		repos: []forge.Repository{
			{FullName: "acme/app", DefaultBranch: "main", DefaultMergeStyle: "merge", HTMLURL: "https://forge.example/acme/app"},
		},
	}
	pm, err := policy.NewManager(ctx, st, fc, nil)
	if err != nil {
		t.Fatalf("new policy manager: %v", err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	eng := scheduler.NewEngine(st, fc, pm, nil, logger)
	_, _ = eng.ProbeForge(ctx)

	srv := handler.NewServer("test", "http://gitea:3000", "admin-secret", st, pm, eng, nil).
		WithRealtimeBroker(broker)
	r := router.New(srv, nil, httpresponse.NewWriter(logger), router.Options{WebEnabled: false})

	pair, err := srv.AuthService().LoginWithAdminToken(ctx, "admin-secret", "TestUA", "127.0.0.1")
	if err != nil {
		t.Fatalf("LoginWithAdminToken: %v", err)
	}

	all := make(map[realtime.Topic]bool, len(realtime.AllTopics()))
	for _, tp := range realtime.AllTopics() {
		all[tp] = true
	}
	sub, err := broker.Subscribe(all)
	if err != nil {
		t.Fatalf("subscribe: %v", err)
	}
	defer broker.Unsubscribe(sub)

	doReq := func(method, path string) {
		t.Helper()
		req := httptest.NewRequest(method, path, nil)
		req.Header.Set("Authorization", "Bearer "+pair.AccessToken)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s %s expected 200, got %d body=%s", method, path, rec.Code, rec.Body.String())
		}
	}

	doReq(http.MethodGet, "/api/v1/repos")
	expectBrokerTopics(t, sub, []realtime.Topic{realtime.TopicOverview, realtime.TopicRepos}, "first GET /repos")

	for range 3 {
		doReq(http.MethodGet, "/api/v1/repos")
	}
	expectNoBrokerTopics(t, sub, "repeated unchanged GET /repos")

	fc.repos[0].DefaultBranch = "trunk"
	doReq(http.MethodGet, "/api/v1/repos")
	expectBrokerTopics(t, sub, []realtime.Topic{realtime.TopicOverview, realtime.TopicRepos}, "metadata-changed GET /repos")

	doReq(http.MethodGet, "/api/v1/repos")
	expectNoBrokerTopics(t, sub, "stabilized GET /repos")

	doReq(http.MethodPost, "/api/v1/repos/acme/app/sync-labels")
	expectBrokerTopics(t, sub, []realtime.Topic{realtime.TopicRepos}, "sync-labels")

	doReq(http.MethodPost, "/api/v1/repos/acme/app/enable-batch-prerequisites")
	seenRepos := false
	deadline := time.After(300 * time.Millisecond)
	for !seenRepos {
		select {
		case got := <-sub.Events():
			if slices.Contains(got, realtime.TopicRepos) {
				seenRepos = true
			}
		case <-deadline:
			t.Fatal("expected TopicRepos on enable-batch-prerequisites")
		}
	}

	assertDashboardReadStreamTopics(t, r, srv, rawStore, broker)
}

func waitForStreamEOF(t *testing.T, r *bufio.Reader, timeout time.Duration) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		buf := make([]byte, 256)
		for {
			if _, err := r.Read(buf); err != nil {
				return
			}
		}
	}()
	select {
	case <-done:
	case <-time.After(timeout):
		t.Fatal("timed out waiting for SSE stream to close")
	}
}

func TestStreamPerUserCapEnforcement(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx := context.Background()
	rawStore, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "stream-cap.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer func() { _ = rawStore.Close() }()

	broker := realtime.NewBroker(
		realtime.WithMaxSubscribers(16),
		realtime.WithMaxSubscribersPerUser(2),
		realtime.WithCoalesceWindow(10*time.Millisecond),
	)
	defer broker.Close()

	fc := stubForge{}
	pm, err := policy.NewManager(ctx, rawStore, fc, nil)
	if err != nil {
		t.Fatalf("policy manager: %v", err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	eng := scheduler.NewEngine(rawStore, fc, pm, nil, logger)
	srv := handler.NewServer("test", "http://gitea:3000", "admin-secret", rawStore, pm, eng, nil).
		WithRealtimeBroker(broker).
		WithStreamHeartbeat(200 * time.Millisecond)
	r := router.New(srv, nil, httpresponse.NewWriter(logger), router.Options{WebEnabled: false})
	ts := httptest.NewServer(r)
	defer ts.Close()

	tokA := mustCreateStreamAPIToken(t, srv, rawStore, "user-a-tok", auth.RoleViewer, []string{string(auth.CapQueuesRead)})

	// Create a second user with their own API token.
	userB, err := rawStore.CreateUser(ctx, domain.User{Username: "user-b", Role: "viewer"})
	if err != nil {
		t.Fatalf("create user-b: %v", err)
	}
	_, tokB, err := srv.AuthService().CreateServiceAPIToken(ctx, auth.Actor{
		UserID:       userB.ID,
		Username:     userB.Username,
		Role:         auth.RoleViewer,
		Capabilities: auth.CapabilitiesForRole(auth.RoleViewer),
	}, "user-b-tok", auth.RoleViewer, []string{string(auth.CapQueuesRead)}, 7)
	if err != nil {
		t.Fatalf("create user-b token: %v", err)
	}

	openStream := func(tok string) (*http.Response, context.CancelFunc) {
		t.Helper()
		sCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		req, _ := http.NewRequestWithContext(sCtx, http.MethodGet, ts.URL+"/api/v1/stream", nil)
		req.Header.Set("Authorization", "Bearer "+tok)
		resp, reqErr := http.DefaultClient.Do(req)
		if reqErr != nil {
			cancel()
			t.Fatalf("stream GET: %v", reqErr)
		}
		return resp, cancel
	}

	resp1, cancel1 := openStream(tokA)
	defer cancel1()
	defer func() { _ = resp1.Body.Close() }()
	readNextSSEFrame(t, bufio.NewReader(resp1.Body))

	resp2, cancel2 := openStream(tokA)
	defer cancel2()
	defer func() { _ = resp2.Body.Close() }()
	readNextSSEFrame(t, bufio.NewReader(resp2.Body))

	// 3rd concurrent stream for user A must be rejected with 503 stream_capacity_exceeded.
	resp3, cancel3 := openStream(tokA)
	defer cancel3()
	_ = resp3.Body.Close()
	if resp3.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 on 3rd stream for same user, got %d", resp3.StatusCode)
	}

	// User B can still open a stream cleanly.
	respB, cancelB := openStream(tokB)
	defer cancelB()
	defer func() { _ = respB.Body.Close() }()
	if respB.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for distinct user-b, got %d", respB.StatusCode)
	}
	readNextSSEFrame(t, bufio.NewReader(respB.Body))
}

func withConnectedStream(t *testing.T, baseURL, bearer string, fn func(*bufio.Reader)) {
	t.Helper()
	sCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(sCtx, http.MethodGet, baseURL+"/api/v1/stream", nil)
	req.Header.Set("Authorization", "Bearer "+bearer)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("stream GET: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	reader := bufio.NewReader(resp.Body)
	if frame := readNextSSEFrame(t, reader); frame.event != "connected" {
		t.Fatalf("expected connected frame, got %+v", frame)
	}
	fn(reader)
}

func TestStreamHeartbeatDisconnectsOnRevocationAndRoleDowngrade(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx := context.Background()
	rawStore, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "stream-revoke.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer func() { _ = rawStore.Close() }()

	broker := realtime.NewBroker(realtime.WithCoalesceWindow(10 * time.Millisecond))
	defer broker.Close()

	fc := stubForge{}
	pm, err := policy.NewManager(ctx, rawStore, fc, nil)
	if err != nil {
		t.Fatalf("policy manager: %v", err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	eng := scheduler.NewEngine(rawStore, fc, pm, nil, logger)
	srv := handler.NewServer("test", "http://gitea:3000", "admin-secret", rawStore, pm, eng, nil).
		WithRealtimeBroker(broker).
		WithStreamHeartbeat(40 * time.Millisecond)
	ts := httptest.NewServer(router.New(srv, nil, httpresponse.NewWriter(logger), router.Options{WebEnabled: false}))
	defer ts.Close()

	// 1. JWT session family revocation disconnects SSE on next heartbeat.
	pair, err := srv.AuthService().LoginWithAdminToken(ctx, "admin-secret", "TestUA", "127.0.0.1")
	if err != nil {
		t.Fatalf("LoginWithAdminToken: %v", err)
	}
	sessions, err := rawStore.ListActiveAuthSessions(ctx, "")
	if err != nil || len(sessions) == 0 {
		t.Fatalf("expected active auth session, got %+v err=%v", sessions, err)
	}
	withConnectedStream(t, ts.URL, pair.AccessToken, func(r *bufio.Reader) {
		if err := rawStore.RevokeAuthSessionFamily(ctx, sessions[0].FamilyID); err != nil {
			t.Fatalf("RevokeAuthSessionFamily: %v", err)
		}
		waitForStreamEOF(t, r, time.Second)
	})

	// 2. Service API token revocation disconnects SSE on next heartbeat.
	adminUser, err := rawStore.EnsureBreakGlassUser(ctx)
	if err != nil {
		t.Fatalf("EnsureBreakGlassUser: %v", err)
	}
	createdTok, rawTok, err := srv.AuthService().CreateServiceAPIToken(ctx, auth.Actor{
		UserID: adminUser.ID, Username: adminUser.Username, Role: auth.RoleAdmin,
		Capabilities: auth.CapabilitiesForRole(auth.RoleAdmin),
	}, "revoke-me", auth.RoleViewer, []string{string(auth.CapQueuesRead)}, 7)
	if err != nil {
		t.Fatalf("CreateServiceAPIToken: %v", err)
	}
	withConnectedStream(t, ts.URL, rawTok, func(r *bufio.Reader) {
		if err := rawStore.RevokeAPIToken(ctx, createdTok.ID, adminUser.ID, true); err != nil {
			t.Fatalf("RevokeAPIToken: %v", err)
		}
		waitForStreamEOF(t, r, time.Second)
	})

	// 3. Role downgrade (admin -> viewer) disconnects SSE on next heartbeat because subscribed topics shrink.
	secondAdmin, err := rawStore.CreateUser(ctx, domain.User{Username: "demote-admin", Role: "admin"})
	if err != nil {
		t.Fatalf("CreateUser secondAdmin: %v", err)
	}
	_, demoteTok, err := srv.AuthService().CreateServiceAPIToken(ctx, auth.Actor{
		UserID: secondAdmin.ID, Username: secondAdmin.Username, Role: auth.RoleAdmin,
		Capabilities: auth.CapabilitiesForRole(auth.RoleAdmin),
	}, "demote-tok", auth.RoleAdmin, nil, 7)
	if err != nil {
		t.Fatalf("CreateServiceAPIToken demote-tok: %v", err)
	}
	withConnectedStream(t, ts.URL, demoteTok, func(r *bufio.Reader) {
		if _, err := rawStore.UpdateUserRoleAndStatus(ctx, secondAdmin.ID, "viewer", false); err != nil {
			t.Fatalf("UpdateUserRoleAndStatus: %v", err)
		}
		waitForStreamEOF(t, r, time.Second)
	})
}

type deadlineRecordingWriter struct {
	*httptest.ResponseRecorder
	deadlines []time.Time
	failWrite error
}

func (w *deadlineRecordingWriter) SetWriteDeadline(t time.Time) error {
	w.deadlines = append(w.deadlines, t)
	return nil
}

func (w *deadlineRecordingWriter) Write(p []byte) (int, error) {
	if w.failWrite != nil {
		return 0, w.failWrite
	}
	return w.ResponseRecorder.Write(p)
}

func TestStreamWriteDeadlineAppliedPerFrame(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx := context.Background()
	rawStore, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "stream-deadline.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer func() { _ = rawStore.Close() }()

	broker := realtime.NewBroker(realtime.WithCoalesceWindow(0))
	defer broker.Close()

	fc := stubForge{}
	pm, err := policy.NewManager(ctx, rawStore, fc, nil)
	if err != nil {
		t.Fatalf("policy manager: %v", err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	eng := scheduler.NewEngine(rawStore, fc, pm, nil, logger)
	srv := handler.NewServer("test", "http://gitea:3000", "admin-secret", rawStore, pm, eng, nil).
		WithRealtimeBroker(broker).
		WithStreamHeartbeat(30 * time.Millisecond).
		WithStreamWriteTimeout(2 * time.Second)
	r := router.New(srv, nil, httpresponse.NewWriter(logger), router.Options{WebEnabled: false})

	reqCtx, cancel := context.WithCancel(ctx)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/stream", nil).WithContext(reqCtx)
	req.Header.Set("Authorization", "Bearer admin-secret")
	dw := &deadlineRecordingWriter{ResponseRecorder: httptest.NewRecorder()}

	done := make(chan struct{})
	go func() {
		defer close(done)
		r.ServeHTTP(dw, req)
	}()

	time.Sleep(85 * time.Millisecond)
	cancel()
	<-done

	nonZero := 0
	zeroResets := 0
	for _, d := range dw.deadlines {
		if d.IsZero() {
			zeroResets++
		} else {
			nonZero++
		}
	}
	if nonZero < 2 {
		t.Fatalf("expected SetWriteDeadline to be set for connected + heartbeat frames (>=2), got %d (deadlines=%v)", nonZero, dw.deadlines)
	}
	if zeroResets < 2 {
		t.Fatalf("expected SetWriteDeadline(time.Time{}) resets after flushing frames, got %d", zeroResets)
	}
}
