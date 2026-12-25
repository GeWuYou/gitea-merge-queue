// Package webhook receives and verifies inbound Forge (Gitea, Forgejo, GitHub, GitLab) webhooks.
package webhook

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/httpresponse"
	"github.com/gin-gonic/gin"
)

// Notifier wakes the scheduler for a specific repository.
type Notifier interface {
	NotifyRepo(owner, repo string)
	BotLogin() string
}

// DeliveryRecorder persists webhook delivery telemetry for dashboard pulse and Prometheus metrics.
type DeliveryRecorder interface {
	AppendWebhookDelivery(ctx context.Context, d domain.WebhookDelivery) error
}

// PRCommentEvent captures an inbound pull request comment webhook event.
type PRCommentEvent struct {
	Owner     string
	Repo      string
	PRNumber  int
	CommentID int64
	Author    string
	Body      string
}

// CommandHandler processes inbound PR comment slash command events.
type CommandHandler func(ctx context.Context, ev PRCommentEvent)

// EventNotifier dispatches asynchronous outbound operational alerts.
type EventNotifier interface {
	Notify(event, summary string, details map[string]any)
}

const (
	maxWebhookBodyBytes       = 2 << 20
	statusBurstCoalesceWindow = 500 * time.Millisecond
	maxStatusBurstKeys        = 512
	commentDedupWindow        = 5 * time.Minute
	maxCommentDedupKeys       = 512
)

// Handler receives Forge webhooks with provider-aware signature/token verification.
type Handler struct {
	secret         string
	parser         Parser
	notifier       Notifier
	recorder       DeliveryRecorder
	eventNotifier  EventNotifier
	commandHandler CommandHandler
	repoFilter     func(repoFullName string) bool
	writer         *httpresponse.Writer
	logger         *slog.Logger

	now            func() time.Time
	statusBurstMu  sync.Mutex
	statusBurst    map[string]time.Time
	commentDedupMu sync.Mutex
	commentDedup   map[string]time.Time

	cmdMu       sync.Mutex
	cmdBaseCtx  context.Context
	cmdCancel   context.CancelFunc
	cmdStopping bool
	cmdWG       sync.WaitGroup
}

// NewHandler creates a forge-neutral webhook handler supporting Gitea, Forgejo, GitHub, and GitLab.
func NewHandler(secret string, notifier Notifier, writer *httpresponse.Writer, logger *slog.Logger) *Handler {
	if logger == nil {
		logger = slog.Default()
	}
	baseCtx, cancel := context.WithCancel(context.Background())
	return &Handler{
		secret:       secret,
		parser:       MultiForgeParser{},
		notifier:     notifier,
		writer:       writer,
		logger:       logger,
		now:          func() time.Time { return time.Now().UTC() },
		statusBurst:  make(map[string]time.Time),
		commentDedup: make(map[string]time.Time),
		cmdBaseCtx:   baseCtx,
		cmdCancel:    cancel,
	}
}

// WithContext binds asynchronous PR comment command goroutines to parent ctx.
func (h *Handler) WithContext(ctx context.Context) *Handler {
	if ctx == nil {
		return h
	}
	h.cmdMu.Lock()
	if h.cmdCancel != nil {
		h.cmdCancel()
	}
	h.cmdBaseCtx, h.cmdCancel = context.WithCancel(ctx)
	h.cmdMu.Unlock()
	return h
}

// Shutdown stops spawning new PR comment command goroutines and waits for in-flight
// commands to finish until ctx expires, cancelling any remaining commands on timeout.
func (h *Handler) Shutdown(ctx context.Context) error {
	h.cmdMu.Lock()
	h.cmdStopping = true
	cancel := h.cmdCancel
	h.cmdMu.Unlock()

	done := make(chan struct{})
	go func() {
		h.cmdWG.Wait()
		close(done)
	}()
	select {
	case <-done:
		if cancel != nil {
			cancel()
		}
		return nil
	case <-ctx.Done():
		if cancel != nil {
			cancel()
		}
		return ctx.Err()
	}
}

// WithRecorder attaches an optional DeliveryRecorder for webhook pulse telemetry.
func (h *Handler) WithRecorder(r DeliveryRecorder) *Handler {
	h.recorder = r
	return h
}

// WithEventNotifier attaches an optional EventNotifier for webhook signature failure alerts.
func (h *Handler) WithEventNotifier(n EventNotifier) *Handler {
	h.eventNotifier = n
	return h
}

// WithRepoFilter attaches an optional repository allowlist filter evaluated before scheduler wakeups.
func (h *Handler) WithRepoFilter(fn func(repoFullName string) bool) *Handler {
	h.repoFilter = fn
	return h
}

// WithCommandHandler attaches an optional PR comment slash command dispatcher.
func (h *Handler) WithCommandHandler(fn CommandHandler) *Handler {
	h.commandHandler = fn
	return h
}

func (h *Handler) activeParser() Parser {
	if h.parser != nil {
		return h.parser
	}
	return MultiForgeParser{}
}

// Handle processes POST /webhook without blocking Forge delivery.
func (h *Handler) Handle(c *gin.Context) {
	startedAt := time.Now()
	parser := h.activeParser()
	meta := parser.Detect(c.Request.Header)
	body, ok := h.readAndVerifyBody(c, parser, meta, startedAt)
	if !ok {
		return
	}

	storedPayload := redactAndBoundPayload(body)
	if meta.Event == "ping" || len(body) == 0 {
		h.recordDelivery(deliveryRecordMeta{
			deliveryID: meta.DeliveryID, event: meta.Event, eventType: meta.EventType,
			outcome: "ignored", httpStatus: http.StatusOK, startedAt: startedAt,
			message: "pong", payloadJSON: storedPayload,
		})
		c.JSON(http.StatusOK, gin.H{"ok": true, "message": "pong"})
		return
	}

	parsed, err := parser.Parse(meta.Provider, meta.Event, meta.EventType, body)
	if err != nil {
		h.recordDelivery(deliveryRecordMeta{
			deliveryID: meta.DeliveryID, event: meta.Event, eventType: meta.EventType,
			outcome: "bad_request", httpStatus: http.StatusBadRequest, startedAt: startedAt,
			message: "invalid json payload",
		})
		h.writer.WriteError(c, http.StatusBadRequest, "invalid_payload", "invalid json payload")
		return
	}
	event := parsed.Event
	if event == "" {
		event = meta.Event
	}

	if parsed.Owner != "" && parsed.Repo != "" && h.repoFilter != nil && !h.repoFilter(parsed.RepoName) {
		h.recordDelivery(deliveryRecordMeta{
			deliveryID: meta.DeliveryID, event: event, eventType: parsed.EventType, action: parsed.Action, repo: parsed.RepoName,
			outcome: "ignored", httpStatus: http.StatusOK, startedAt: startedAt,
			message: "repository not managed", payloadJSON: storedPayload,
		})
		c.JSON(http.StatusOK, gin.H{"ok": true, "message": "repository not managed"})
		return
	}
	if h.isBotSelfEvent(parsed) {
		h.recordDelivery(deliveryRecordMeta{
			deliveryID: meta.DeliveryID, event: event, eventType: parsed.EventType, action: parsed.Action, repo: parsed.RepoName,
			outcome: "ignored", httpStatus: http.StatusOK, startedAt: startedAt,
			message: "ignored bot self-event", payloadJSON: storedPayload,
		})
		c.JSON(http.StatusOK, gin.H{"ok": true, "message": "ignored bot self-event"})
		return
	}
	if parsed.Owner == "" || parsed.Repo == "" {
		h.recordDelivery(deliveryRecordMeta{
			deliveryID: meta.DeliveryID, event: event, eventType: parsed.EventType, action: parsed.Action,
			outcome: "ignored", httpStatus: http.StatusAccepted, startedAt: startedAt,
			message: "no repository in payload", payloadJSON: storedPayload,
		})
		c.JSON(http.StatusAccepted, gin.H{"ok": true, "message": "reconciliation queued"})
		return
	}
	if h.dispatchPRCommentIfPresent(c, event, meta.DeliveryID, parsed, storedPayload, startedAt) {
		return
	}
	if h.shouldCoalesceBurstDelivery(event, parsed.EventType, parsed.Action, parsed.RepoName, parsed.BurstSHA) {
		h.logger.Debug("webhook burst coalesced",
			"provider", parsed.Provider, "event", event, "event_type", parsed.EventType,
			"action", parsed.Action, "repo", parsed.RepoName, "sha", parsed.BurstSHA,
		)
		c.JSON(http.StatusAccepted, gin.H{"ok": true, "message": "reconciliation coalesced"})
		return
	}
	if h.notifier != nil {
		h.notifier.NotifyRepo(parsed.Owner, parsed.Repo)
	}
	h.logger.Info("webhook accepted",
		"provider", parsed.Provider, "event", event, "event_type", parsed.EventType,
		"action", parsed.Action, "repo", parsed.RepoName,
	)
	h.recordDelivery(deliveryRecordMeta{
		deliveryID: meta.DeliveryID, event: event, eventType: parsed.EventType, action: parsed.Action, repo: parsed.RepoName,
		outcome: "accepted", httpStatus: http.StatusAccepted, startedAt: startedAt,
		message: "reconciliation queued", payloadJSON: storedPayload,
	})
	c.JSON(http.StatusAccepted, gin.H{"ok": true, "message": "reconciliation queued"})
}

func (h *Handler) readAndVerifyBody(c *gin.Context, parser Parser, meta RequestMeta, startedAt time.Time) ([]byte, bool) {
	body, err := io.ReadAll(io.LimitReader(c.Request.Body, maxWebhookBodyBytes+1))
	if err != nil {
		h.recordDelivery(deliveryRecordMeta{
			deliveryID: meta.DeliveryID, event: meta.Event, eventType: meta.EventType,
			outcome: "bad_request", httpStatus: http.StatusBadRequest, startedAt: startedAt,
			message: "unable to read webhook body",
		})
		h.writer.WriteError(c, http.StatusBadRequest, "bad_request", "unable to read webhook body")
		return nil, false
	}
	if len(body) > maxWebhookBodyBytes {
		h.recordDelivery(deliveryRecordMeta{
			deliveryID: meta.DeliveryID, event: meta.Event, eventType: meta.EventType,
			outcome: "bad_request", httpStatus: http.StatusRequestEntityTooLarge, startedAt: startedAt,
			message: "webhook payload exceeds 2 MiB limit",
		})
		h.writer.WriteError(c, http.StatusRequestEntityTooLarge, "payload_too_large", "webhook payload exceeds 2 MiB limit")
		return nil, false
	}
	if !parser.Verify(meta, h.secret, c.Request.Header, body) {
		h.handleInvalidSignature(c, meta.DeliveryID, meta.Event, meta.EventType, startedAt)
		return nil, false
	}
	return body, true
}

func (h *Handler) dispatchPRCommentIfPresent(
	c *gin.Context,
	event, deliveryID string,
	parsed ParsedWebhook,
	storedPayload string,
	startedAt time.Time,
) bool {
	if parsed.PRComment == nil {
		if parsed.NonCreatedPRComment {
			h.recordDelivery(deliveryRecordMeta{
				deliveryID: deliveryID, event: event, eventType: parsed.EventType, action: parsed.Action, repo: parsed.RepoName,
				outcome: "ignored", httpStatus: http.StatusOK, startedAt: startedAt,
				message: "ignored non-command PR comment", payloadJSON: storedPayload,
			})
			c.JSON(http.StatusOK, gin.H{"ok": true, "message": "ignored non-command PR comment"})
			return true
		}
		return false
	}
	if !isMergeRailCommand(parsed.PRComment.Body) {
		h.recordDelivery(deliveryRecordMeta{
			deliveryID: deliveryID, event: event, eventType: parsed.EventType, action: parsed.Action, repo: parsed.RepoName,
			outcome: "ignored", httpStatus: http.StatusOK, startedAt: startedAt,
			message: "ignored non-command PR comment", payloadJSON: storedPayload,
		})
		c.JSON(http.StatusOK, gin.H{"ok": true, "message": "ignored non-command PR comment"})
		return true
	}
	if h.isDuplicateCommentDelivery(parsed.RepoName, parsed.PRComment.CommentID, deliveryID) {
		h.recordDelivery(deliveryRecordMeta{
			deliveryID: deliveryID, event: event, eventType: parsed.EventType, action: parsed.Action, repo: parsed.RepoName,
			outcome: "ignored", httpStatus: http.StatusOK, startedAt: startedAt,
			message: "duplicate comment delivery", payloadJSON: storedPayload,
		})
		c.JSON(http.StatusOK, gin.H{"ok": true, "message": "duplicate comment delivery"})
		return true
	}
	if h.commandHandler != nil {
		h.startCommand(*parsed.PRComment)
	}
	return false
}

func (h *Handler) startCommand(ev PRCommentEvent) {
	h.cmdMu.Lock()
	if h.cmdStopping {
		h.cmdMu.Unlock()
		return
	}
	parent := h.cmdBaseCtx
	if parent == nil {
		parent = context.Background()
	}
	if parent.Err() != nil {
		h.cmdMu.Unlock()
		return
	}
	h.cmdWG.Add(1)
	h.cmdMu.Unlock()

	go func() {
		defer h.cmdWG.Done()
		cmdCtx, cancel := context.WithTimeout(parent, 20*time.Second)
		defer cancel()
		h.commandHandler(cmdCtx, ev)
	}()
}

func (h *Handler) shouldCoalesceBurstDelivery(event, eventType, action, repoName, sha string) bool {
	key := buildBurstCoalesceKey(event, eventType, action, repoName, sha)
	if key == "" {
		return false
	}
	nowFn := h.now
	if nowFn == nil {
		nowFn = func() time.Time { return time.Now().UTC() }
	}
	now := nowFn()
	h.statusBurstMu.Lock()
	defer h.statusBurstMu.Unlock()
	if h.statusBurst == nil {
		h.statusBurst = make(map[string]time.Time)
	}
	if last, ok := h.statusBurst[key]; ok && now.Sub(last) < statusBurstCoalesceWindow {
		return true
	}
	if len(h.statusBurst) >= maxStatusBurstKeys {
		for k, ts := range h.statusBurst {
			if now.Sub(ts) >= statusBurstCoalesceWindow {
				delete(h.statusBurst, k)
			}
		}
		if len(h.statusBurst) >= maxStatusBurstKeys {
			clear(h.statusBurst)
		}
	}
	h.statusBurst[key] = now
	return false
}

func buildBurstCoalesceKey(event, eventType, action, repoName, sha string) string {
	sha = strings.TrimSpace(sha)
	if sha == "" {
		return ""
	}
	repoKey := strings.ToLower(repoName)
	shaKey := strings.ToLower(sha)
	actionKey := strings.ToLower(strings.TrimSpace(action))
	switch {
	case event == "status":
		return "status|" + repoKey + "|" + shaKey
	case event == "workflow_run" || eventType == "workflow_run":
		return "workflow_run|" + repoKey + "|" + shaKey + "|" + actionKey
	case event == "check_run":
		return "check_run|" + repoKey + "|" + shaKey + "|" + actionKey
	case event == "check_suite":
		return "check_suite|" + repoKey + "|" + shaKey + "|" + actionKey
	case event == "pipeline":
		return "pipeline|" + repoKey + "|" + shaKey + "|" + actionKey
	default:
		return ""
	}
}

func (h *Handler) handleInvalidSignature(c *gin.Context, deliveryID, event, eventType string, startedAt time.Time) {
	h.recordDelivery(deliveryRecordMeta{
		deliveryID: deliveryID, event: event, eventType: eventType,
		outcome: "invalid_signature", httpStatus: http.StatusUnauthorized, startedAt: startedAt,
		message: "webhook signature verification failed",
	})
	if h.eventNotifier != nil {
		h.eventNotifier.Notify(
			domain.NotifyEventWebhookSignatureError,
			"Inbound Forge webhook failed signature verification",
			map[string]any{
				"event":      event,
				"event_type": eventType,
				"remote_ip":  c.ClientIP(),
			},
		)
	}
	h.writer.WriteError(c, http.StatusUnauthorized, "invalid_signature", "webhook signature verification failed")
}
