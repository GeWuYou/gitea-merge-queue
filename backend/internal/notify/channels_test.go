package notify_test

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/notify"
	"github.com/GeWuYou/mergerail/internal/store/sqlite"
)

type capturedHTTP struct {
	URL     string
	Query   string
	Headers http.Header
	Body    []byte
}

func startCaptureServer(t *testing.T) (*httptest.Server, func() []capturedHTTP) {
	t.Helper()
	var mu sync.Mutex
	var reqs []capturedHTTP
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		mu.Lock()
		reqs = append(reqs, capturedHTTP{
			URL:     r.URL.Path,
			Query:   r.URL.RawQuery,
			Headers: r.Header.Clone(),
			Body:    raw,
		})
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)
	return srv, func() []capturedHTTP {
		mu.Lock()
		defer mu.Unlock()
		return append([]capturedHTTP(nil), reqs...)
	}
}

type mockSMTPMessage struct {
	AuthLine string
	MailFrom string
	RcptTo   []string
	Data     string
}

func startMockSMTPServer(t *testing.T) (string, func() []mockSMTPMessage) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen mock smtp: %v", err)
	}
	var mu sync.Mutex
	var msgs []mockSMTPMessage

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			wg.Add(1)
			go func(c net.Conn) {
				defer wg.Done()
				defer func() { _ = c.Close() }()
				handleMockSMTPConn(c, &mu, &msgs)
			}(conn)
		}
	}()

	t.Cleanup(func() {
		_ = ln.Close()
		wg.Wait()
	})
	return ln.Addr().String(), func() []mockSMTPMessage {
		mu.Lock()
		defer mu.Unlock()
		return append([]mockSMTPMessage(nil), msgs...)
	}
}

func handleMockSMTPConn(c net.Conn, mu *sync.Mutex, msgs *[]mockSMTPMessage) {
	rw := bufio.NewReadWriter(bufio.NewReader(c), bufio.NewWriter(c))
	writeLine := func(line string) {
		_, _ = rw.WriteString(line + "\r\n")
		_ = rw.Flush()
	}
	writeLine("220 mock.smtp.local ESMTP")
	var current mockSMTPMessage
	for {
		line, err := rw.ReadString('\n')
		if err != nil {
			return
		}
		trimmed := strings.TrimRight(line, "\r\n")
		upper := strings.ToUpper(trimmed)
		switch {
		case strings.HasPrefix(upper, "EHLO"), strings.HasPrefix(upper, "HELO"):
			writeLine("250-mock.smtp.local")
			writeLine("250 AUTH PLAIN")
		case strings.HasPrefix(upper, "AUTH PLAIN"):
			current.AuthLine = trimmed
			writeLine("235 2.7.0 Authentication successful")
		case strings.HasPrefix(upper, "MAIL FROM:"):
			current.MailFrom = strings.TrimSpace(trimmed[len("MAIL FROM:"):])
			writeLine("250 OK")
		case strings.HasPrefix(upper, "RCPT TO:"):
			current.RcptTo = append(current.RcptTo, strings.TrimSpace(trimmed[len("RCPT TO:"):]))
			writeLine("250 OK")
		case upper == "DATA":
			writeLine("354 End data with <CR><LF>.<CR><LF>")
			data, ok := readMockSMTPData(rw)
			if !ok {
				return
			}
			current.Data = data
			mu.Lock()
			*msgs = append(*msgs, current)
			mu.Unlock()
			current = mockSMTPMessage{}
			writeLine("250 OK: queued")
		case upper == "QUIT":
			writeLine("221 Bye")
			return
		default:
			writeLine("250 OK")
		}
	}
}

func readMockSMTPData(rw *bufio.ReadWriter) (string, bool) {
	var dataBuf strings.Builder
	for {
		dLine, err := rw.ReadString('\n')
		if err != nil {
			return "", false
		}
		if strings.TrimRight(dLine, "\r\n") == "." {
			return dataBuf.String(), true
		}
		dataBuf.WriteString(dLine)
	}
}

func mustCreateAndSendTest(ctx context.Context, t *testing.T, st *sqlite.Store, notifier *notify.WebhookNotifier, ch domain.NotificationChannel) {
	t.Helper()
	created, err := st.CreateNotificationChannel(ctx, ch)
	if err != nil {
		t.Fatalf("create channel %s: %v", ch.Name, err)
	}
	if err := notifier.SendChannelTest(ctx, created); err != nil {
		t.Fatalf("SendChannelTest(%s): %v", ch.Name, err)
	}
}

func TestAllSevenChannelKindsNativeFormattingAndSigning(t *testing.T) {
	ctx := context.Background()
	st, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "channels.db"))
	if err != nil {
		t.Fatalf("sqlite.Open failed: %v", err)
	}
	defer func() { _ = st.Close() }()

	srv, getReqs := startCaptureServer(t)
	smtpAddr, getSMTP := startMockSMTPServer(t)

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	notifier := notify.NewWebhookNotifier(logger, srv.Client()).WithStore(st)

	channels := []domain.NotificationChannel{
		{
			Name:      "generic-1",
			Kind:      domain.NotifyKindGenericWebhook,
			Enabled:   true,
			TargetURL: srv.URL + "/generic",
			Secret:    "gen-secret",
			Events:    []string{domain.NotifyEventPREjected},
		},
		{
			Name:      "slack-1",
			Kind:      domain.NotifyKindSlack,
			Enabled:   true,
			TargetURL: srv.URL + "/slack",
			Config:    map[string]any{"username": "MergeRailBot"},
			Events:    []string{domain.NotifyEventQueuePaused},
		},
		{
			Name:      "discord-1",
			Kind:      domain.NotifyKindDiscord,
			Enabled:   true,
			TargetURL: srv.URL + "/discord",
			Config:    map[string]any{"username": "MergeRail"},
			Events:    []string{domain.NotifyEventQueueStuck},
		},
		{
			Name:      "feishu-1",
			Kind:      domain.NotifyKindFeishu,
			Enabled:   true,
			TargetURL: srv.URL + "/feishu",
			Secret:    "feishu-sign-key",
			Events:    []string{domain.NotifyEventCITimeoutSpike},
		},
		{
			Name:      "dingtalk-1",
			Kind:      domain.NotifyKindDingTalk,
			Enabled:   true,
			TargetURL: srv.URL + "/dingtalk?access_token=abc",
			Secret:    "SECdingtalksecret",
			Events:    []string{domain.NotifyEventStorageCapEnforced},
		},
		{
			Name:      "telegram-1",
			Kind:      domain.NotifyKindTelegram,
			Enabled:   true,
			TargetURL: srv.URL + "/telegram",
			Secret:    "123456:BOTTOKEN",
			Config:    map[string]any{"chat_id": "-100998877"},
			Events:    []string{domain.NotifyEventTokenReplayDetected},
		},
		{
			Name:      "smtp-1",
			Kind:      domain.NotifyKindSMTP,
			Enabled:   true,
			TargetURL: smtpAddr,
			Secret:    "smtp-secret",
			Config: map[string]any{
				"from":     "alerts@mergerail.local",
				"to":       []string{"oncall@mergerail.local", "lead@mergerail.local"},
				"username": "mailer",
				"starttls": false,
			},
			Events: []string{domain.NotifyEventBreakGlassUsed},
		},
	}
	for _, ch := range channels {
		mustCreateAndSendTest(ctx, t, st, notifier, ch)
	}

	assertSixHTTPChannelPayloads(t, getReqs())
	assertSMTPDelivery(t, getSMTP())
	assertRecordedTestDeliveries(ctx, t, st, 7)
}

func assertSixHTTPChannelPayloads(t *testing.T, reqs []capturedHTTP) {
	t.Helper()
	if len(reqs) != 6 {
		t.Fatalf("expected 6 HTTP requests for non-SMTP kinds, got %d", len(reqs))
	}
	if reqs[0].URL != "/generic" || reqs[0].Headers.Get(notify.SignatureHeader) != notify.SignBody(reqs[0].Body, "gen-secret") {
		t.Fatalf("generic webhook path or HMAC mismatch: url=%q sig=%q", reqs[0].URL, reqs[0].Headers.Get(notify.SignatureHeader))
	}

	slackDoc := mustUnmarshalMap(t, reqs[1].Body)
	if slackDoc["username"] != "MergeRailBot" || slackDoc["text"] == "" || slackDoc["blocks"] == nil {
		t.Fatalf("unexpected slack payload: %+v", slackDoc)
	}

	discordDoc := mustUnmarshalMap(t, reqs[2].Body)
	if discordDoc["username"] != "MergeRail" || discordDoc["content"] == "" || discordDoc["embeds"] == nil {
		t.Fatalf("unexpected discord payload: %+v", discordDoc)
	}

	assertFeishuPayload(t, reqs[3])
	assertDingTalkPayload(t, reqs[4])

	tgDoc := mustUnmarshalMap(t, reqs[5].Body)
	if tgDoc["chat_id"] != "-100998877" || !strings.Contains(fmt.Sprint(tgDoc["text"]), "MergeRail test notification") {
		t.Fatalf("unexpected telegram payload: %+v", tgDoc)
	}
}

func assertFeishuPayload(t *testing.T, req capturedHTTP) {
	t.Helper()
	doc := mustUnmarshalMap(t, req.Body)
	if doc["msg_type"] != "interactive" || doc["card"] == nil {
		t.Fatalf("unexpected feishu payload: %+v", doc)
	}
	tsStr, _ := doc["timestamp"].(string)
	tsVal, err := strconv.ParseInt(tsStr, 10, 64)
	if err != nil {
		t.Fatalf("invalid feishu timestamp %q: %v", tsStr, err)
	}
	if gotSign, _ := doc["sign"].(string); gotSign != notify.SignFeishu(tsVal, "feishu-sign-key") {
		t.Fatalf("feishu HMAC mismatch: got %q want %q", gotSign, notify.SignFeishu(tsVal, "feishu-sign-key"))
	}
}

func assertDingTalkPayload(t *testing.T, req capturedHTTP) {
	t.Helper()
	doc := mustUnmarshalMap(t, req.Body)
	if doc["msg_type"] != "markdown" || doc["markdown"] == nil {
		t.Fatalf("unexpected dingtalk payload: %+v", doc)
	}
	if !strings.Contains(req.Query, "access_token=abc") {
		t.Fatalf("expected dingtalk existing query param preserved, got %q", req.Query)
	}
	parsedQ, err := parseQueryMap(req.Query)
	if err != nil {
		t.Fatalf("parse dingtalk query: %v", err)
	}
	dtTs, err := strconv.ParseInt(parsedQ["timestamp"], 10, 64)
	if err != nil {
		t.Fatalf("invalid dingtalk timestamp: %v", err)
	}
	if parsedQ["sign"] != notify.SignDingTalk(dtTs, "SECdingtalksecret") {
		t.Fatalf("dingtalk HMAC mismatch: got %q want %q", parsedQ["sign"], notify.SignDingTalk(dtTs, "SECdingtalksecret"))
	}
}

func assertSMTPDelivery(t *testing.T, smtpMsgs []mockSMTPMessage) {
	t.Helper()
	if len(smtpMsgs) != 1 {
		t.Fatalf("expected 1 SMTP message, got %d", len(smtpMsgs))
	}
	wantAuth := "AUTH PLAIN " + base64.StdEncoding.EncodeToString([]byte("\x00mailer\x00smtp-secret"))
	if smtpMsgs[0].AuthLine != wantAuth {
		t.Fatalf("SMTP AUTH line = %q, want %q", smtpMsgs[0].AuthLine, wantAuth)
	}
	if len(smtpMsgs[0].RcptTo) != 2 || !strings.Contains(smtpMsgs[0].Data, "Subject: [MergeRail] test: MergeRail test notification") {
		t.Fatalf("unexpected SMTP delivery: %+v", smtpMsgs[0])
	}
}

func assertRecordedTestDeliveries(ctx context.Context, t *testing.T, st *sqlite.Store, want int) {
	t.Helper()
	deliveries, total, err := st.ListNotificationDeliveries(ctx, domain.NotificationDeliveryFilter{Limit: 20})
	if err != nil || total != want || len(deliveries) != want {
		t.Fatalf("expected %d recorded deliveries, got total=%d len=%d err=%v", want, total, len(deliveries), err)
	}
	for _, d := range deliveries {
		if d.Status != domain.NotifyDeliveryStatusSent || d.Attempts != 1 {
			t.Fatalf("expected sent delivery with 1 attempt, got %+v", d)
		}
	}
}

func mustUnmarshalMap(t *testing.T, raw []byte) map[string]any {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("unmarshal payload: %v", err)
	}
	return doc
}

func TestMultiChannelGlobFilteringAndLegacyDualDispatch(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	st, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "dispatch.db"))
	if err != nil {
		t.Fatalf("sqlite.Open failed: %v", err)
	}
	defer func() { _ = st.Close() }()

	srv, getReqs := startCaptureServer(t)
	seedGlobDispatchChannels(ctx, t, st, srv.URL)

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	notifier := notify.NewWebhookNotifier(logger, srv.Client()).WithStore(st)
	settings := domain.DefaultSystemSettings()
	settings.NotifyWebhookURL = srv.URL + "/legacy"
	settings.NotifyEvents = []string{domain.NotifyEventPREjected}
	notifier.ApplySettings(settings)
	notifier.Start(ctx)

	notifier.Notify(domain.NotifyEventPREjected, "PR #7 ejected", map[string]any{"repo": "acme/api", "pr_number": 7})
	waitForDispatchDeliveries(t, st, getReqs, "acme/api", 3)

	waitCtx, waitCancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer waitCancel()
	if err := notifier.Wait(waitCtx); err != nil {
		t.Fatalf("notifier.Wait failed: %v", err)
	}

	reqs := getReqs()
	seenPaths := make(map[string]int, len(reqs))
	for _, r := range reqs {
		seenPaths[r.URL]++
	}
	if len(reqs) != 3 || seenPaths["/legacy"] != 1 || seenPaths["/acme-org"] != 1 || seenPaths["/all-repos"] != 1 {
		t.Fatalf("unexpected dispatched targets: %+v", seenPaths)
	}
	if seenPaths["/other-svc"] != 0 || seenPaths["/disabled"] != 0 {
		t.Fatalf("filtered/disabled channel must not fire: %+v", seenPaths)
	}
}

func seedGlobDispatchChannels(ctx context.Context, t *testing.T, st *sqlite.Store, baseURL string) {
	t.Helper()
	defs := []domain.NotificationChannel{
		{
			Name:         "acme-org",
			Kind:         domain.NotifyKindSlack,
			Enabled:      true,
			TargetURL:    baseURL + "/acme-org",
			Events:       []string{domain.NotifyEventPREjected},
			RepoPatterns: []string{"acme/*"},
		},
		{
			Name:         "other-svc",
			Kind:         domain.NotifyKindDiscord,
			Enabled:      true,
			TargetURL:    baseURL + "/other-svc",
			Events:       []string{domain.NotifyEventPREjected},
			RepoPatterns: []string{"other/svc"},
		},
		{
			Name:         "all-repos",
			Kind:         domain.NotifyKindGenericWebhook,
			Enabled:      true,
			TargetURL:    baseURL + "/all-repos",
			Events:       []string{domain.NotifyEventPREjected},
			RepoPatterns: []string{},
		},
		{
			Name:         "disabled-ch",
			Kind:         domain.NotifyKindSlack,
			Enabled:      false,
			TargetURL:    baseURL + "/disabled",
			Events:       []string{domain.NotifyEventPREjected},
			RepoPatterns: []string{},
		},
	}
	for _, ch := range defs {
		if _, err := st.CreateNotificationChannel(ctx, ch); err != nil {
			t.Fatalf("create %s: %v", ch.Name, err)
		}
	}
}

func waitForDispatchDeliveries(t *testing.T, st *sqlite.Store, getReqs func() []capturedHTTP, repo string, want int) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		_, cnt, err := st.ListNotificationDeliveries(context.Background(), domain.NotificationDeliveryFilter{RepoFullName: repo})
		if err == nil && cnt >= want && len(getReqs()) >= want {
			time.Sleep(30 * time.Millisecond)
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %d deliveries for %s (got reqs=%d)", want, repo, len(getReqs()))
}

func TestChannelRetryOn503AndSSRFBlockingAndLedgerPersistence(t *testing.T) {
	ctx := context.Background()
	st, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "retry-ssrf.db"))
	if err != nil {
		t.Fatalf("sqlite.Open failed: %v", err)
	}
	defer func() { _ = st.Close() }()

	var flakyHits atomic.Int32
	flakySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if flakyHits.Add(1) < 3 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer flakySrv.Close()

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	notifier := notify.NewWebhookNotifier(logger, flakySrv.Client()).WithStore(st)

	flakyCh, err := st.CreateNotificationChannel(ctx, domain.NotificationChannel{
		Name:      "flaky-slack",
		Kind:      domain.NotifyKindSlack,
		Enabled:   true,
		TargetURL: flakySrv.URL,
		Events:    []string{domain.NotifyEventPREjected},
	})
	if err != nil {
		t.Fatalf("create flaky channel: %v", err)
	}
	if err := notifier.SendChannelTest(ctx, flakyCh); err != nil {
		t.Fatalf("expected flaky channel to succeed on 3rd attempt, got %v", err)
	}
	if flakyHits.Load() != 3 {
		t.Fatalf("expected 3 attempts on 503 retry, got %d", flakyHits.Load())
	}

	assertSSRFBlockedChannels(ctx, t, st, notifier)
	assertRetryAndSSRFLedger(ctx, t, st, flakyCh.ID)

	if err := notifier.SendChannelTest(ctx, domain.NotificationChannel{Name: "", Kind: domain.NotifyKindSlack}); !errors.Is(err, domain.ErrInvalidPolicy) {
		t.Fatalf("expected ErrInvalidPolicy for invalid channel test, got %v", err)
	}
}

func assertSSRFBlockedChannels(ctx context.Context, t *testing.T, st *sqlite.Store, notifier *notify.WebhookNotifier) {
	t.Helper()
	blockedChannels := []domain.NotificationChannel{
		{
			Name:      "ssrf-http",
			Kind:      domain.NotifyKindGenericWebhook,
			Enabled:   true,
			TargetURL: "http://169.254.169.254/latest/meta-data/",
			Events:    []string{domain.NotifyEventPREjected},
		},
		{
			Name:      "ssrf-smtp",
			Kind:      domain.NotifyKindSMTP,
			Enabled:   true,
			TargetURL: "169.254.169.254:25",
			Config:    map[string]any{"from": "a@example.com", "to": "b@example.com"},
			Events:    []string{domain.NotifyEventPREjected},
		},
	}
	for _, def := range blockedChannels {
		ch, err := st.CreateNotificationChannel(ctx, def)
		if err != nil {
			t.Fatalf("create %s: %v", def.Name, err)
		}
		err = notifier.SendChannelTest(ctx, ch)
		if err == nil || !strings.Contains(strings.ToLower(err.Error()), "blocked") {
			t.Fatalf("expected SSRF block error for %s, got %v", def.Name, err)
		}
	}
}

func assertRetryAndSSRFLedger(ctx context.Context, t *testing.T, st *sqlite.Store, flakyChID string) {
	t.Helper()
	flakyLedger, _, err := st.ListNotificationDeliveries(ctx, domain.NotificationDeliveryFilter{ChannelID: flakyChID})
	if err != nil || len(flakyLedger) != 1 {
		t.Fatalf("expected 1 flaky delivery record, got %v err=%v", flakyLedger, err)
	}
	if flakyLedger[0].Status != domain.NotifyDeliveryStatusSent || flakyLedger[0].Attempts != 3 || flakyLedger[0].HTTPStatus != 200 {
		t.Fatalf("unexpected flaky delivery ledger entry: %+v", flakyLedger[0])
	}

	failedLedger, total, err := st.ListNotificationDeliveries(ctx, domain.NotificationDeliveryFilter{
		Status: string(domain.NotifyDeliveryStatusFailed),
	})
	if err != nil || total != 2 || len(failedLedger) != 2 {
		t.Fatalf("expected 2 failed SSRF deliveries, got total=%d items=%+v err=%v", total, failedLedger, err)
	}
	for _, entry := range failedLedger {
		if entry.Attempts != 1 || !strings.Contains(strings.ToLower(entry.ErrorMessage), "blocked") {
			t.Fatalf("expected single blocked attempt in ledger, got %+v", entry)
		}
	}
}

func parseQueryMap(raw string) (map[string]string, error) {
	out := make(map[string]string)
	for part := range strings.SplitSeq(raw, "&") {
		if part == "" {
			continue
		}
		k, v, ok := strings.Cut(part, "=")
		if !ok {
			return nil, fmt.Errorf("invalid query segment %q", part)
		}
		unescaped, err := decodeQueryComponent(v)
		if err != nil {
			return nil, err
		}
		out[k] = unescaped
	}
	return out, nil
}

func decodeQueryComponent(s string) (string, error) {
	u, err := http.NewRequest(http.MethodGet, "http://example.invalid/?"+"x="+s, nil)
	if err != nil {
		return "", err
	}
	return u.URL.Query().Get("x"), nil
}
