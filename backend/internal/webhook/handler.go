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

type giteaWebhookPayload struct {
	Action     string `json:"action"`
	SHA        string `json:"sha"`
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
}

// EventNotifier dispatches asynchronous outbound operational alerts.
type EventNotifier interface {
	Notify(event, summary string, details map[string]any)
}

const (
	statusBurstCoalesceWindow = 500 * time.Millisecond
	maxStatusBurstKeys        = 512
)

// Handler receives Gitea system/org/repo webhooks with raw-body HMAC-SHA256 verification.
type Handler struct {
	secret        string
	notifier      Notifier
	recorder      DeliveryRecorder
	eventNotifier EventNotifier
	repoFilter    func(repoFullName string) bool
	writer        *httpresponse.Writer
	logger        *slog.Logger

	now           func() time.Time
	statusBurstMu sync.Mutex
	statusBurst   map[string]time.Time
}

// NewHandler creates a Gitea webhook handler.
func NewHandler(secret string, notifier Notifier, writer *httpresponse.Writer, logger *slog.Logger) *Handler {
	if logger == nil {
		logger = slog.Default()
	}
	return &Handler{
		secret:      secret,
		notifier:    notifier,
		writer:      writer,
		logger:      logger,
		now:         func() time.Time { return time.Now().UTC() },
		statusBurst: make(map[string]time.Time),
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

	if owner != "" && repo != "" {
		h.notifier.NotifyRepo(owner, repo)
		if h.shouldCoalesceStatusDelivery(event, repoName, payload.SHA) {
			h.logger.Debug("webhook status burst coalesced",
				"event", event,
				"repo", repoName,
				"sha", payload.SHA,
			)
		} else {
			h.logger.Info("webhook accepted",
				"event", event,
				"event_type", eventType,
				"action", payload.Action,
				"repo", repoName,
			)
			h.record(event, eventType, payload.Action, repoName, "accepted", "reconciliation queued")
		}
	} else {
		h.record(event, eventType, payload.Action, "", "ignored", "no repository in payload")
	}

	c.JSON(http.StatusAccepted, gin.H{"ok": true, "message": "reconciliation queued"})
}

func (h *Handler) shouldCoalesceStatusDelivery(event, repoName, sha string) bool {
	if event != "status" {
		return false
	}
	sha = strings.TrimSpace(sha)
	if sha == "" {
		return false
	}
	nowFn := h.now
	if nowFn == nil {
		nowFn = func() time.Time { return time.Now().UTC() }
	}
	now := nowFn()
	key := strings.ToLower(repoName) + "|" + strings.ToLower(sha)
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
	if botLogin == "" || payload.Sender == nil {
		return false
	}
	sender := payload.Sender.Login
	if sender == "" {
		sender = payload.Sender.Username
	}
	if !strings.EqualFold(sender, botLogin) {
		return false
	}
	return event == "issue_comment" ||
		eventType == "pull_request_label" ||
		payload.Action == "label_updated" ||
		payload.Action == "label_cleared"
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
