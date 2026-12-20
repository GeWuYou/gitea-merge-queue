package handler_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"testing"
	"time"

	"github.com/GeWuYou/mergerail/internal/api/generated"
	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/forge"
	"github.com/GeWuYou/mergerail/internal/handler"
	"github.com/GeWuYou/mergerail/internal/httpresponse"
	"github.com/GeWuYou/mergerail/internal/policy"
	"github.com/GeWuYou/mergerail/internal/router"
	"github.com/GeWuYou/mergerail/internal/scheduler"
	"github.com/GeWuYou/mergerail/internal/store/sqlite"
	"github.com/gin-gonic/gin"
)

func TestEventsAndAuditLogsCursorPaginationAndErrorEnvelope(t *testing.T) {
	r := newCursorPaginationTestRouter(t)
	doGet := func(rawURL string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, rawURL, nil)
		req.Header.Set("Authorization", "Bearer cursor-admin-key")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		return rec
	}

	firstEventCursor := walkAndVerifyEventCursorPages(t, doGet)
	assertEventCursorErrors(t, doGet, firstEventCursor)
	assertAuditLogCursorPages(t, doGet)
}

func newCursorPaginationTestRouter(t *testing.T) http.Handler {
	t.Helper()
	gin.SetMode(gin.TestMode)
	ctx := context.Background()
	st, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "cursor.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	fc := struct{ forge.Client }{}
	pm, err := policy.NewManager(ctx, st, fc, nil)
	if err != nil {
		t.Fatal(err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	eng := scheduler.NewEngine(st, fc, pm, nil, logger)
	srv := handler.NewServer("test", "https://forge.test", "cursor-admin-key", st, pm, eng, nil)

	baseTime := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	for i := range 5 {
		ts := baseTime.Add(time.Duration(i/2) * time.Second)
		if err := st.AppendEvent(ctx, domain.AuditEvent{
			RepoFullName: "acme/app", PRNumber: i + 1, Kind: "enqueued", Message: "event", CreatedAt: ts,
		}); err != nil {
			t.Fatal(err)
		}
		if err := st.AppendSecurityAudit(ctx, domain.SecurityAuditLog{
			Category: domain.AuditCategoryPolicy, ActorType: domain.AuditActorUser, ActorName: "alice",
			Action: domain.SecurityAuditAction("policy.updated"), Result: domain.AuditResultSuccess, CreatedAt: ts,
		}); err != nil {
			t.Fatal(err)
		}
	}
	return router.New(srv, nil, httpresponse.NewWriter(logger), router.Options{WebEnabled: false})
}

func walkAndVerifyEventCursorPages(t *testing.T, doGet func(string) *httptest.ResponseRecorder) string {
	t.Helper()
	var seenEvents []string
	var firstEventCursor string
	cursor := ""
	for page := range 5 {
		resp := fetchEventCursorPage(t, doGet, page, cursor)
		for _, ev := range resp.Events {
			seenEvents = append(seenEvents, ev.ID)
		}
		if page == 0 && resp.NextCursor != nil {
			firstEventCursor = *resp.NextCursor
		}
		if resp.HasMore == nil || !*resp.HasMore {
			if resp.NextCursor != nil {
				t.Fatalf("expected nil next_cursor when has_more=false, got %q", *resp.NextCursor)
			}
			break
		}
		if resp.NextCursor == nil || *resp.NextCursor == "" {
			t.Fatal("expected non-empty next_cursor when has_more=true")
		}
		cursor = *resp.NextCursor
	}
	assertUniqueEventCount(t, seenEvents, 5)
	return firstEventCursor
}

func fetchEventCursorPage(t *testing.T, doGet func(string) *httptest.ResponseRecorder, page int, cursor string) generated.AuditEventListResponse {
	t.Helper()
	u := "/api/v1/events?repo=acme/app&limit=2"
	if cursor != "" {
		u += "&cursor=" + url.QueryEscape(cursor)
	}
	rec := doGet(u)
	if rec.Code != http.StatusOK {
		t.Fatalf("events page %d status=%d body=%s", page, rec.Code, rec.Body.String())
	}
	var resp generated.AuditEventListResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	return resp
}

func assertUniqueEventCount(t *testing.T, ids []string, want int) {
	t.Helper()
	if len(ids) != want {
		t.Fatalf("expected %d unique events across cursor pages, got %d", want, len(ids))
	}
	seen := map[string]bool{}
	for _, id := range ids {
		if seen[id] {
			t.Fatalf("duplicate event id %q across cursor pages", id)
		}
		seen[id] = true
	}
}

func assertEventCursorErrors(t *testing.T, doGet func(string) *httptest.ResponseRecorder, firstEventCursor string) {
	t.Helper()
	tampered := doGet("/api/v1/events?repo=acme/app&limit=2&cursor=" + url.QueryEscape(firstEventCursor+"tamper"))
	if tampered.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for tampered cursor, got %d: %s", tampered.Code, tampered.Body.String())
	}
	var errResp generated.ErrorResponse
	if err := json.Unmarshal(tampered.Body.Bytes(), &errResp); err != nil {
		t.Fatal(err)
	}
	if errResp.Code != "invalid_cursor" || errResp.MessageKey == nil || *errResp.MessageKey != "error.invalid_cursor" || errResp.Details == nil || len(*errResp.Details) != 1 || (*errResp.Details)[0].Path != "cursor" {
		t.Fatalf("unexpected tampered cursor error envelope: %+v", errResp)
	}

	mismatch := doGet("/api/v1/events?repo=other/repo&limit=2&cursor=" + url.QueryEscape(firstEventCursor))
	if mismatch.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for filter mismatch cursor, got %d: %s", mismatch.Code, mismatch.Body.String())
	}
	var misResp generated.ErrorResponse
	_ = json.Unmarshal(mismatch.Body.Bytes(), &misResp)
	if misResp.Code != "cursor_filter_mismatch" || misResp.MessageKey == nil || *misResp.MessageKey != "error.cursor_filter_mismatch" {
		t.Fatalf("unexpected filter mismatch error envelope: %+v", misResp)
	}

	if both := doGet("/api/v1/events?repo=acme/app&limit=2&offset=2&cursor=" + url.QueryEscape(firstEventCursor)); both.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for cursor+offset, got %d", both.Code)
	}
}

func assertAuditLogCursorPages(t *testing.T, doGet func(string) *httptest.ResponseRecorder) {
	t.Helper()
	rec1 := doGet("/api/v1/audit-logs?action=policy.updated&limit=3")
	if rec1.Code != http.StatusOK {
		t.Fatalf("audit-logs page 1 status=%d body=%s", rec1.Code, rec1.Body.String())
	}
	var a1 generated.SecurityAuditListResponse
	if err := json.Unmarshal(rec1.Body.Bytes(), &a1); err != nil {
		t.Fatal(err)
	}
	if len(a1.Items) != 3 || a1.HasMore == nil || !*a1.HasMore || a1.NextCursor == nil {
		t.Fatalf("unexpected audit-logs page 1: len=%d hasMore=%v cursor=%v", len(a1.Items), a1.HasMore, a1.NextCursor)
	}

	rec2 := doGet("/api/v1/audit-logs?action=policy.updated&limit=3&cursor=" + url.QueryEscape(*a1.NextCursor))
	if rec2.Code != http.StatusOK {
		t.Fatalf("audit-logs page 2 status=%d body=%s", rec2.Code, rec2.Body.String())
	}
	var a2 generated.SecurityAuditListResponse
	if err := json.Unmarshal(rec2.Body.Bytes(), &a2); err != nil {
		t.Fatal(err)
	}
	if len(a2.Items) != 2 || a2.HasMore == nil || *a2.HasMore || a2.NextCursor != nil {
		t.Fatalf("unexpected audit-logs page 2: len=%d hasMore=%v cursor=%v", len(a2.Items), a2.HasMore, a2.NextCursor)
	}

	if auditMismatch := doGet("/api/v1/audit-logs?action=other.action&limit=3&cursor=" + url.QueryEscape(*a1.NextCursor)); auditMismatch.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on audit-logs filter mismatch, got %d: %s", auditMismatch.Code, auditMismatch.Body.String())
	}
}
