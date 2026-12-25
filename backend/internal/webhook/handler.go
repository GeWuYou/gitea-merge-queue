// Package webhook receives and verifies inbound Forge (Gitea/Forgejo) webhooks.
package webhook

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"strconv"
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
	Action     string `json:"action"`
	SHA        string `json:"sha"`
	IsPull     bool   `json:"is_pull"`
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
}

// NewHandler creates a Gitea webhook handler.
func NewHandler(secret string, notifier Notifier, writer *httpresponse.Writer, logger *slog.Logger) *Handler {
	if logger == nil {
		logger = slog.Default()
	}
	return &Handler{
		secret:       secret,
		notifier:     notifier,
		writer:       writer,
		logger:       logger,
		now:          func() time.Time { return time.Now().UTC() },
		statusBurst:  make(map[string]time.Time),
		commentDedup: make(map[string]time.Time),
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

func (h *Handler) record(event, eventType, action, repo, outcome, msg string) {
	if h.recorder == nil {
		return
	}
	if event == "" {
		event = "unknown"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := h.recorder.AppendWebhookDelivery(ctx, domain.WebhookDelivery{
		Event:        event,
		EventType:    eventType,
		Action:       action,
		RepoFullName: repo,
		Outcome:      outcome,
		Message:      msg,
		CreatedAt:    time.Now().UTC(),
	}); err != nil {
		h.logger.Debug("record webhook delivery failed", "outcome", outcome, "error", err)
	}
}

// Handle processes POST /webhook without blocking Forge delivery (Gitea & Forgejo).
func (h *Handler) Handle(c *gin.Context) {
	event := strings.ToLower(firstHeader(c, "X-Forgejo-Event", "X-Gitea-Event"))
	eventType := strings.ToLower(firstHeader(c, "X-Forgejo-Event-Type", "X-Gitea-Event-Type"))
	deliveryID := firstHeader(c, "X-Forgejo-Delivery", "X-Gitea-Delivery", "X-GitHub-Delivery")
	body, err := io.ReadAll(io.LimitReader(c.Request.Body, 2<<20))
	if err != nil {
		h.record(event, eventType, "", "", "bad_request", "unable to read webhook body")
		h.writer.WriteError(c, http.StatusBadRequest, "bad_request", "unable to read webhook body")
		return
	}
	sig := firstHeader(c, "X-Forgejo-Signature", "X-Gitea-Signature", "X-Hub-Signature-256")
	if !VerifySignature(h.secret, body, sig) {
		h.handleInvalidSignature(c, event, eventType)
		return
	}

	if event == "ping" || len(body) == 0 {
		h.record(event, eventType, "", "", "ignored", "pong")
		c.JSON(http.StatusOK, gin.H{"ok": true, "message": "pong"})
		return
	}

	var payload giteaWebhookPayload
	if err := json.Unmarshal(body, &payload); err != nil {
		h.record(event, eventType, "", "", "bad_request", "invalid json payload")
		h.writer.WriteError(c, http.StatusBadRequest, "invalid_payload", "invalid json payload")
		return
	}

	owner, repo, repoName := extractPayloadRepo(payload)
	if owner != "" && repo != "" && h.repoFilter != nil && !h.repoFilter(repoName) {
		h.record(event, eventType, payload.Action, repoName, "ignored", "repository not managed")
		c.JSON(http.StatusOK, gin.H{"ok": true, "message": "repository not managed"})
		return
	}
	if h.isBotSelfEvent(event, eventType, payload) {
		h.record(event, eventType, payload.Action, repoName, "ignored", "ignored bot self-event")
		c.JSON(http.StatusOK, gin.H{"ok": true, "message": "ignored bot self-event"})
		return
	}

	if owner == "" || repo == "" {
		h.record(event, eventType, payload.Action, "", "ignored", "no repository in payload")
		c.JSON(http.StatusAccepted, gin.H{"ok": true, "message": "reconciliation queued"})
		return
	}
	if h.dispatchPRCommentIfPresent(c, event, eventType, deliveryID, owner, repo, repoName, payload) {
		return
	}
	if h.shouldCoalesceBurstDelivery(event, eventType, payload.Action, repoName, payload.SHA) {
		h.logger.Debug("webhook burst coalesced",
			"event", event,
			"event_type", eventType,
			"action", payload.Action,
			"repo", repoName,
			"sha", payload.SHA,
		)
		c.JSON(http.StatusAccepted, gin.H{"ok": true, "message": "reconciliation coalesced"})
		return
	}
	h.notifier.NotifyRepo(owner, repo)
	h.logger.Info("webhook accepted",
		"event", event,
		"event_type", eventType,
		"action", payload.Action,
		"repo", repoName,
	)
	h.record(event, eventType, payload.Action, repoName, "accepted", "reconciliation queued")
	c.JSON(http.StatusAccepted, gin.H{"ok": true, "message": "reconciliation queued"})
}

func (h *Handler) dispatchPRCommentIfPresent(
	c *gin.Context,
	event, eventType, deliveryID, owner, repo, repoName string,
	payload giteaWebhookPayload,
) bool {
	prComment, isComment := extractPRCommentEvent(event, eventType, owner, repo, payload)
	if !isComment {
		return false
	}
	if h.isDuplicateCommentDelivery(repoName, prComment.CommentID, deliveryID) {
		h.record(event, eventType, payload.Action, repoName, "ignored", "duplicate comment delivery")
		c.JSON(http.StatusOK, gin.H{"ok": true, "message": "duplicate comment delivery"})
		return true
	}
	if h.commandHandler != nil {
		go func(ev PRCommentEvent) {
			cmdCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			h.commandHandler(cmdCtx, ev)
		}(prComment)
	}
	return false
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
		key = "workflow_run|" + strings.ToLower(repoName) + "|" + strings.ToLower(strings.TrimSpace(sha)) + "|" + strings.ToLower(strings.TrimSpace(action))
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

func (h *Handler) handleInvalidSignature(c *gin.Context, event, eventType string) {
	h.record(event, eventType, "", "", "invalid_signature", "webhook signature verification failed")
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

func extractPayloadRepo(payload giteaWebhookPayload) (string, string, string) {
	if payload.Repository == nil {
		return "", "", ""
	}
	owner, repo := extractOwnerRepo(payload.Repository.FullName, payload.Repository.Name, payload.Repository.Owner)
	if owner == "" || repo == "" {
		return owner, repo, ""
	}
	return owner, repo, owner + "/" + repo
}

// isBotSelfEvent ignores comment or label events authored by the bot itself to prevent self-loops.
func (h *Handler) isBotSelfEvent(event, eventType string, payload giteaWebhookPayload) bool {
	botLogin := h.notifier.BotLogin()
	if botLogin == "" {
		return false
	}
	sender := ""
	if payload.Sender != nil {
		sender = payload.Sender.Login
		if sender == "" {
			sender = payload.Sender.Username
		}
	}
	commentAuthor := ""
	if payload.Comment != nil && payload.Comment.User != nil {
		commentAuthor = payload.Comment.User.Login
		if commentAuthor == "" {
			commentAuthor = payload.Comment.User.Username
		}
	}
	isBot := (sender != "" && strings.EqualFold(sender, botLogin)) ||
		(commentAuthor != "" && strings.EqualFold(commentAuthor, botLogin))
	if !isBot {
		return false
	}
	return event == "issue_comment" ||
		event == "pull_request_comment" ||
		eventType == "pull_request_comment" ||
		eventType == "pull_request_label" ||
		payload.Action == "label_updated" ||
		payload.Action == "label_cleared"
}

func extractPRCommentEvent(event, eventType, owner, repo string, payload giteaWebhookPayload) (PRCommentEvent, bool) {
	isCommentEvent := event == "issue_comment" || event == "pull_request_comment" || eventType == "pull_request_comment"
	if !isCommentEvent || !strings.EqualFold(strings.TrimSpace(payload.Action), "created") {
		return PRCommentEvent{}, false
	}
	if payload.Issue == nil || payload.Issue.Number <= 0 || payload.Comment == nil {
		return PRCommentEvent{}, false
	}
	if !payload.IsPull && !isNonNullJSON(payload.Issue.PullRequest) {
		return PRCommentEvent{}, false
	}
	author := ""
	if payload.Comment.User != nil {
		author = strings.TrimSpace(payload.Comment.User.Login)
		if author == "" {
			author = strings.TrimSpace(payload.Comment.User.Username)
		}
	}
	if author == "" && payload.Sender != nil {
		author = strings.TrimSpace(payload.Sender.Login)
		if author == "" {
			author = strings.TrimSpace(payload.Sender.Username)
		}
	}
	return PRCommentEvent{
		Owner:     owner,
		Repo:      repo,
		PRNumber:  payload.Issue.Number,
		CommentID: payload.Comment.ID,
		Author:    author,
		Body:      payload.Comment.Body,
	}, true
}

func isNonNullJSON(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	return len(trimmed) > 0 && !bytes.Equal(trimmed, []byte("null"))
}

func (h *Handler) isDuplicateCommentDelivery(repoName string, commentID int64, deliveryID string) bool {
	var keys []string
	if d := strings.TrimSpace(deliveryID); d != "" {
		keys = append(keys, "delivery:"+strings.ToLower(d))
	}
	if commentID > 0 {
		keys = append(keys, "comment:"+strings.ToLower(repoName)+"|"+strconv.FormatInt(commentID, 10))
	}
	if len(keys) == 0 {
		return false
	}
	nowFn := h.now
	if nowFn == nil {
		nowFn = func() time.Time { return time.Now().UTC() }
	}
	now := nowFn()
	h.commentDedupMu.Lock()
	defer h.commentDedupMu.Unlock()
	if h.commentDedup == nil {
		h.commentDedup = make(map[string]time.Time)
	}
	for _, k := range keys {
		if ts, ok := h.commentDedup[k]; ok && now.Sub(ts) < commentDedupWindow {
			return true
		}
	}
	if len(h.commentDedup) >= maxCommentDedupKeys {
		for k, ts := range h.commentDedup {
			if now.Sub(ts) >= commentDedupWindow {
				delete(h.commentDedup, k)
			}
		}
		if len(h.commentDedup) >= maxCommentDedupKeys {
			clear(h.commentDedup)
		}
	}
	for _, k := range keys {
		h.commentDedup[k] = now
	}
	return false
}

func firstHeader(c *gin.Context, names ...string) string {
	for _, name := range names {
		if v := strings.TrimSpace(c.GetHeader(name)); v != "" {
			return v
		}
	}
	return ""
}

func extractOwnerRepo(fullName, name string, ownerObj *struct {
	Login    string `json:"login"`
	Username string `json:"username"`
}) (string, string) {
	if parts := strings.SplitN(strings.TrimSpace(fullName), "/", 2); len(parts) == 2 && parts[0] != "" && parts[1] != "" {
		return parts[0], parts[1]
	}
	owner := ""
	if ownerObj != nil {
		owner = ownerObj.Login
		if owner == "" {
			owner = ownerObj.Username
		}
	}
	return strings.TrimSpace(owner), strings.TrimSpace(name)
}
