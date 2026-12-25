// Package webhook receives and verifies inbound Forge (Gitea/Forgejo) webhooks.
package webhook

import (
	"context"
	"encoding/json"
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

type giteaWebhookPayload struct {
	Action      string `json:"action"`
	SHA         string `json:"sha"`
	IsPull      bool   `json:"is_pull"`
	WorkflowRun *struct {
		HeadSHA string `json:"head_sha"`
	} `json:"workflow_run"`
	Repository *struct {
		FullName string `json:"full_name"`
		Name     string `json:"name"`
		Owner    *struct {
			Login    string `json:"login"`
			Username string `json:"username"`
		} `json:"owner"`
	} `json:"repository"`
	Sender *struct {
		Login    string `json:"login"`
		Username string `json:"username"`
	} `json:"sender"`
	Issue *struct {
		Number      int             `json:"number"`
		PullRequest json.RawMessage `json:"pull_request"`
	} `json:"issue"`
	Comment *struct {
		ID   int64  `json:"id"`
		Body string `json:"body"`
		User *struct {
			Login    string `json:"login"`
			Username string `json:"username"`
		} `json:"user"`
	} `json:"comment"`
}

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

// Handler receives Gitea system/org/repo webhooks with raw-body HMAC-SHA256 verification.
type Handler struct {
	secret         string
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

// NewHandler creates a Gitea webhook handler.
func NewHandler(secret string, notifier Notifier, writer *httpresponse.Writer, logger *slog.Logger) *Handler {
	if logger == nil {
		logger = slog.Default()
	}
	baseCtx, cancel := context.WithCancel(context.Background())
	return &Handler{
		secret:       secret,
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

// Handle processes POST /webhook without blocking Forge delivery (Gitea & Forgejo).
func (h *Handler) Handle(c *gin.Context) {
	startedAt := time.Now()
	event := strings.ToLower(firstHeader(c, "X-Forgejo-Event", "X-Gitea-Event"))
	eventType := strings.ToLower(firstHeader(c, "X-Forgejo-Event-Type", "X-Gitea-Event-Type"))
	deliveryID := firstHeader(c, "X-Forgejo-Delivery", "X-Gitea-Delivery", "X-GitHub-Delivery")
	body, ok := h.readAndVerifyBody(c, deliveryID, event, eventType, startedAt)
	if !ok {
		return
	}

	storedPayload := redactAndBoundPayload(body)
	if event == "ping" || len(body) == 0 {
		h.recordDelivery(deliveryRecordMeta{
			deliveryID: deliveryID, event: event, eventType: eventType,
			outcome: "ignored", httpStatus: http.StatusOK, startedAt: startedAt,
			message: "pong", payloadJSON: storedPayload,
		})
		c.JSON(http.StatusOK, gin.H{"ok": true, "message": "pong"})
		return
	}

	var payload giteaWebhookPayload
	if err := json.Unmarshal(body, &payload); err != nil {
		h.recordDelivery(deliveryRecordMeta{
			deliveryID: deliveryID, event: event, eventType: eventType,
			outcome: "bad_request", httpStatus: http.StatusBadRequest, startedAt: startedAt,
			message: "invalid json payload",
		})
		h.writer.WriteError(c, http.StatusBadRequest, "invalid_payload", "invalid json payload")
		return
	}

	owner, repo, repoName := extractPayloadRepo(payload)
	if owner != "" && repo != "" && h.repoFilter != nil && !h.repoFilter(repoName) {
		h.recordDelivery(deliveryRecordMeta{
			deliveryID: deliveryID, event: event, eventType: eventType, action: payload.Action, repo: repoName,
			outcome: "ignored", httpStatus: http.StatusOK, startedAt: startedAt,
			message: "repository not managed", payloadJSON: storedPayload,
		})
		c.JSON(http.StatusOK, gin.H{"ok": true, "message": "repository not managed"})
		return
	}
	if h.isBotSelfEvent(event, eventType, payload) {
		h.recordDelivery(deliveryRecordMeta{
			deliveryID: deliveryID, event: event, eventType: eventType, action: payload.Action, repo: repoName,
			outcome: "ignored", httpStatus: http.StatusOK, startedAt: startedAt,
			message: "ignored bot self-event", payloadJSON: storedPayload,
		})
		c.JSON(http.StatusOK, gin.H{"ok": true, "message": "ignored bot self-event"})
		return
	}

	if owner == "" || repo == "" {
		h.recordDelivery(deliveryRecordMeta{
			deliveryID: deliveryID, event: event, eventType: eventType, action: payload.Action,
			outcome: "ignored", httpStatus: http.StatusAccepted, startedAt: startedAt,
			message: "no repository in payload", payloadJSON: storedPayload,
		})
		c.JSON(http.StatusAccepted, gin.H{"ok": true, "message": "reconciliation queued"})
		return
	}
	if h.dispatchPRCommentIfPresent(c, event, eventType, deliveryID, owner, repo, repoName, payload, storedPayload, startedAt) {
		return
	}
	burstSHA := extractBurstSHA(payload)
	if h.shouldCoalesceBurstDelivery(event, eventType, payload.Action, repoName, burstSHA) {
		h.logger.Debug("webhook burst coalesced",
			"event", event, "event_type", eventType, "action", payload.Action, "repo", repoName, "sha", burstSHA,
		)
		c.JSON(http.StatusAccepted, gin.H{"ok": true, "message": "reconciliation coalesced"})
		return
	}
	if h.notifier != nil {
		h.notifier.NotifyRepo(owner, repo)
	}
	h.logger.Info("webhook accepted",
		"event", event, "event_type", eventType, "action", payload.Action, "repo", repoName,
	)
	h.recordDelivery(deliveryRecordMeta{
		deliveryID: deliveryID, event: event, eventType: eventType, action: payload.Action, repo: repoName,
		outcome: "accepted", httpStatus: http.StatusAccepted, startedAt: startedAt,
		message: "reconciliation queued", payloadJSON: storedPayload,
	})
	c.JSON(http.StatusAccepted, gin.H{"ok": true, "message": "reconciliation queued"})
}

func (h *Handler) readAndVerifyBody(c *gin.Context, deliveryID, event, eventType string, startedAt time.Time) ([]byte, bool) {
	body, err := io.ReadAll(io.LimitReader(c.Request.Body, maxWebhookBodyBytes+1))
	if err != nil {
		h.recordDelivery(deliveryRecordMeta{
			deliveryID: deliveryID, event: event, eventType: eventType,
			outcome: "bad_request", httpStatus: http.StatusBadRequest, startedAt: startedAt,
			message: "unable to read webhook body",
		})
		h.writer.WriteError(c, http.StatusBadRequest, "bad_request", "unable to read webhook body")
		return nil, false
	}
	if len(body) > maxWebhookBodyBytes {
		h.recordDelivery(deliveryRecordMeta{
			deliveryID: deliveryID, event: event, eventType: eventType,
			outcome: "bad_request", httpStatus: http.StatusRequestEntityTooLarge, startedAt: startedAt,
			message: "webhook payload exceeds 2 MiB limit",
		})
		h.writer.WriteError(c, http.StatusRequestEntityTooLarge, "payload_too_large", "webhook payload exceeds 2 MiB limit")
		return nil, false
	}
	sig := firstHeader(c, "X-Forgejo-Signature", "X-Gitea-Signature", "X-Hub-Signature-256")
	if !VerifySignature(h.secret, body, sig) {
		h.handleInvalidSignature(c, deliveryID, event, eventType, startedAt)
		return nil, false
	}
	return body, true
}

func (h *Handler) dispatchPRCommentIfPresent(
	c *gin.Context,
	event, eventType, deliveryID, owner, repo, repoName string,
	payload giteaWebhookPayload,
	storedPayload string,
	startedAt time.Time,
) bool {
	prComment, isComment := extractPRCommentEvent(event, eventType, owner, repo, payload)
	if !isComment {
		if isNonCreatedPRComment(event, eventType, payload) {
			h.recordDelivery(deliveryRecordMeta{
				deliveryID: deliveryID, event: event, eventType: eventType, action: payload.Action, repo: repoName,
				outcome: "ignored", httpStatus: http.StatusOK, startedAt: startedAt,
				message: "ignored non-command PR comment", payloadJSON: storedPayload,
			})
			c.JSON(http.StatusOK, gin.H{"ok": true, "message": "ignored non-command PR comment"})
			return true
		}
		return false
	}
	if !isMergeRailCommand(prComment.Body) {
		h.recordDelivery(deliveryRecordMeta{
			deliveryID: deliveryID, event: event, eventType: eventType, action: payload.Action, repo: repoName,
			outcome: "ignored", httpStatus: http.StatusOK, startedAt: startedAt,
			message: "ignored non-command PR comment", payloadJSON: storedPayload,
		})
		c.JSON(http.StatusOK, gin.H{"ok": true, "message": "ignored non-command PR comment"})
		return true
	}
	if h.isDuplicateCommentDelivery(repoName, prComment.CommentID, deliveryID) {
		h.recordDelivery(deliveryRecordMeta{
			deliveryID: deliveryID, event: event, eventType: eventType, action: payload.Action, repo: repoName,
			outcome: "ignored", httpStatus: http.StatusOK, startedAt: startedAt,
			message: "duplicate comment delivery", payloadJSON: storedPayload,
		})
		c.JSON(http.StatusOK, gin.H{"ok": true, "message": "duplicate comment delivery"})
		return true
	}
	if h.commandHandler != nil {
		h.startCommand(prComment)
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
	var key string
	switch {
	case event == "status":
		sha = strings.TrimSpace(sha)
		if sha == "" {
			return false
		}
		key = "status|" + strings.ToLower(repoName) + "|" + strings.ToLower(sha)
	case event == "workflow_run" || eventType == "workflow_run":
		sha = strings.TrimSpace(sha)
		if sha == "" {
			return false
		}
		key = "workflow_run|" + strings.ToLower(repoName) + "|" + strings.ToLower(sha) + "|" + strings.ToLower(strings.TrimSpace(action))
	default:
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

func (h *Handler) handleInvalidSignature(c *gin.Context, deliveryID, event, eventType string, startedAt time.Time) {
	h.recordDelivery(deliveryRecordMeta{
		deliveryID: deliveryID, event: event, eventType: eventType,
		outcome: "invalid_signature", httpStatus: http.StatusUnauthorized, startedAt: startedAt,
		message: "webhook signature verification failed",
	})
	if h.eventNotifier != nil {
		h.eventNotifier.Notify(
			domain.NotifyEventWebhookSignatureError,
			"Inbound Forge webhook failed HMAC signature verification",
			map[string]any{
				"event":      event,
				"event_type": eventType,
				"remote_ip":  c.ClientIP(),
			},
		)
	}
	h.writer.WriteError(c, http.StatusUnauthorized, "invalid_signature", "webhook signature verification failed")
}
