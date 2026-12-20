package diagnostics_test

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/GeWuYou/mergerail/internal/diagnosticid"
	"github.com/GeWuYou/mergerail/internal/diagnostics"
	_ "modernc.org/sqlite"
)

func TestSafeTextRedactsSensitiveValuesAndCapsLength(t *testing.T) {
	cases := []struct {
		name      string
		input     string
		forbidden []string
		wantSub   string
	}{
		{
			name:      "service api token",
			input:     "auth failed for mrk_0123456789abcdefghijklmnopqrstuvwxyzABC",
			forbidden: []string{"mrk_", "0123456789"},
			wantSub:   "[redacted]",
		},
		{
			name:      "bearer header",
			input:     "Authorization: Bearer eyJhbGciOiJIUzI1NiJ9.secret.sig",
			forbidden: []string{"eyJhbGci", "secret.sig"},
			wantSub:   "[redacted]",
		},
		{
			name:      "standalone bearer",
			input:     "rejected Bearer super-secret-jwt-value",
			forbidden: []string{"super-secret-jwt-value"},
			wantSub:   "[redacted]",
		},
		{
			name:      "password dsn sql query detail",
			input:     "db connect failed: password=my-pass-123 dsn=file:/tmp/db.sqlite?key=abc",
			forbidden: []string{"my-pass-123", "/tmp/db.sqlite"},
			wantSub:   "[redacted]",
		},
		{
			name:      "sql multiline payload",
			input:     "sql=SELECT * FROM auth_sessions\nWHERE token_hash='abc123'",
			forbidden: []string{"SELECT", "auth_sessions", "abc123"},
			wantSub:   "[redacted]",
		},
		{
			name:      "url and email",
			input:     "request to https://user:secret@gitea.internal:3000/api/v1?token=xyz by alice@example.com failed",
			forbidden: []string{"gitea.internal", "alice@example.com", "secret"},
			wantSub:   "[address]",
		},
		{
			name:      "quoted values and control chars",
			input:     "bad field \"private-val\"\r\nand 'other-secret'\tand `raw-val`",
			forbidden: []string{"private-val", "other-secret", "raw-val", "\r", "\n", "\t"},
			wantSub:   "[value]",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := diagnostics.SafeText(tc.input)
			for _, bad := range tc.forbidden {
				if strings.Contains(got, bad) {
					t.Fatalf("SafeText(%q) leaked %q in %q", tc.input, bad, got)
				}
			}
			if tc.wantSub != "" && !strings.Contains(got, tc.wantSub) {
				t.Fatalf("SafeText(%q) = %q, expected %q", tc.input, got, tc.wantSub)
			}
		})
	}

	longInput := strings.Repeat("x", 800)
	if got := diagnostics.SafeText(longInput); len([]rune(got)) != 500 {
		t.Fatalf("expected 500-rune cap, got %d", len([]rune(got)))
	}
}

func TestCauseProjectsSQLiteAndStructuredErrorsWithoutRawSQL(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "cause.db")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer func() { _ = db.Close() }()

	_, sqlErr := db.Exec("SELECT secret_col FROM nonexistent_secret_table WHERE api_key = 'mrk_leak123'")
	if sqlErr == nil {
		t.Fatal("expected sqlite error")
	}

	wrapped := fmt.Errorf("load user session: %w", sqlErr)
	causes := diagnostics.Cause(wrapped)
	encoded, err := json.Marshal(causes)
	if err != nil {
		t.Fatalf("marshal causes: %v", err)
	}
	raw := string(encoded)
	for _, forbidden := range []string{"secret_col", "nonexistent_secret_table", "mrk_leak123"} {
		if strings.Contains(raw, forbidden) {
			t.Fatalf("Cause leaked raw SQL detail %q: %s", forbidden, raw)
		}
	}
	if !strings.Contains(raw, `"category":"sqlite"`) || !strings.Contains(raw, `"operation":"load user session:"`) {
		t.Fatalf("expected sqlite category and wrapper operation, got: %s", raw)
	}

	// Verify url.Error, os.PathError, net.OpError, net.DNSError, syscall.Errno, and errorString.
	urlErr := &url.Error{Op: "Get", URL: "https://user:pass@secret.host/path", Err: errors.New("connection refused")}
	pathErr := &os.PathError{Op: "open", Path: "/etc/secret/mergerail.key", Err: syscall.EACCES}
	netErr := &net.OpError{Op: "dial", Net: "tcp", Err: &net.DNSError{Name: "internal.db.local", IsTimeout: true}}
	plainErr := errors.New("token=mrk_plainsecret")

	all := errors.Join(urlErr, pathErr, netErr, plainErr)
	joinedJSON, err := json.Marshal(diagnostics.Cause(all))
	if err != nil {
		t.Fatalf("marshal joined causes: %v", err)
	}
	joinedStr := string(joinedJSON)
	for _, forbidden := range []string{"secret.host", "mergerail.key", "internal.db.local", "mrk_plainsecret"} {
		if strings.Contains(joinedStr, forbidden) {
			t.Fatalf("Cause leaked sensitive field %q: %s", forbidden, joinedStr)
		}
	}
	if !strings.Contains(joinedStr, `"category":"dns"`) || !strings.Contains(joinedStr, `"network":"tcp"`) {
		t.Fatalf("expected structured dns/network cause fields, got: %s", joinedStr)
	}
}

func TestCategoryClassification(t *testing.T) {
	if got := diagnostics.Category(context.Canceled); got != "canceled" {
		t.Fatalf("expected canceled, got %q", got)
	}
	if got := diagnostics.Category(fmt.Errorf("fetch: %w", context.DeadlineExceeded)); got != "timeout" {
		t.Fatalf("expected timeout, got %q", got)
	}
	if got := diagnostics.Category(&net.DNSError{IsTimeout: true}); got != "timeout" {
		t.Fatalf("expected timeout for dns timeout, got %q", got)
	}
	if got := diagnostics.Category(errors.Join(context.Canceled, context.DeadlineExceeded)); got != "timeout" {
		t.Fatalf("expected timeout to outweigh canceled, got %q", got)
	}
	if got := diagnostics.Category(errors.Join(context.Canceled, errors.New("boom"))); got != "unexpected" {
		t.Fatalf("expected unexpected to outweigh canceled, got %q", got)
	}
}

func TestStackExcludesLocalPathsAndRuntimeArgs(t *testing.T) {
	frames := diagnostics.Stack()
	if len(frames) == 0 {
		t.Fatal("expected non-empty stack frames")
	}
	joined := strings.Join(frames, "\n")
	if !strings.Contains(joined, "TestStackExcludesLocalPathsAndRuntimeArgs:") {
		t.Fatalf("expected caller function:line in stack, got %v", frames)
	}
	for _, forbidden := range []string{".go:", "/home/", "0x"} {
		if strings.Contains(joined, forbidden) {
			t.Fatalf("Stack leaked path or pointer %q in %v", forbidden, frames)
		}
	}
}

func TestLoggerReplaceAttrAndLogHelper(t *testing.T) {
	var buf bytes.Buffer
	logger, _ := diagnostics.NewDynamicLogger(&buf, "info")

	dbPath := filepath.Join(t.TempDir(), "log.db")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	_, sqlErr := db.Exec("SELECT * FROM private_tokens_table")

	logger.Error("query failed", "error", fmt.Errorf("fetch tokens: %w", sqlErr))
	if strings.Contains(buf.String(), "private_tokens_table") {
		t.Fatalf("logger ReplaceAttr leaked raw SQL: %s", buf.String())
	}
	if !strings.Contains(buf.String(), `"category":"sqlite"`) {
		t.Fatalf("expected projected sqlite cause in log output: %s", buf.String())
	}

	// Verify Log() emits diagnostic_id from context and uses INFO for canceled errors.
	buf.Reset()
	prev := slog.Default()
	slog.SetDefault(logger)
	defer slog.SetDefault(prev)

	id, err := diagnosticid.New()
	if err != nil {
		t.Fatal(err)
	}
	ctx := diagnostics.WithRequestID(context.Background(), id)
	if got := diagnostics.RequestID(ctx); got != id {
		t.Fatalf("expected delegated RequestID %q, got %q", id, got)
	}
	diagnostics.Log(ctx, "background_sync", context.Canceled)

	var event map[string]any
	if err := json.Unmarshal(buf.Bytes(), &event); err != nil {
		t.Fatalf("unmarshal log event: %v (raw=%s)", err, buf.String())
	}
	if event["diagnostic_id"] != id || event["diagnostic_origin"] != "backend" ||
		event["level"] != "INFO" || event["category"] != "canceled" || event["operation"] != "background_sync" {
		t.Fatalf("unexpected diagnostics.Log event: %+v", event)
	}
}
