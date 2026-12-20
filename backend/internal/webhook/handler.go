// Package webhook receives and verifies inbound Forge (Gitea/Forgejo) webhooks.
package webhook

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"strings"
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

// Handler receives Gitea system/org/repo webhooks with raw-body HMAC-SHA256 verification.
type Handler struct {
	secret        string
	notifier      Notifier
	recorder      DeliveryRecorder
	eventNotifier EventNotifier
	writer        *httpresponse.Writer
	logger        *slog.Logger
}

// NewHandler creates a Gitea webhook handler.
func NewHandler(secret string, notifier Notifier, writer *httpresponse.Writer, logger *slog.Logger) *Handler {
	if logger == nil {
		logger = slog.Default()
	}
	return &Handler{
		secret:   secret,
		notifier: notifier,
		writer:   writer,
		logger:   logger,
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
	if h.isBotSelfEvent(event, eventType, payload) {
		h.record(event, eventType, payload.Action, repoName, "ignored", "ignored bot self-event")
		c.JSON(http.StatusOK, gin.H{"ok": true, "message": "ignored bot self-event"})
		return
	}

	if owner != "" && repo != "" {
		h.logger.Info("webhook accepted",
			"event", event,
			"event_type", eventType,
			"action", payload.Action,
			"repo", repoName,
		)
		h.notifier.NotifyRepo(owner, repo)
		h.record(event, eventType, payload.Action, repoName, "accepted", "reconciliation queued")
	} else {
		h.record(event, eventType, payload.Action, "", "ignored", "no repository in payload")
	}

	c.JSON(http.StatusAccepted, gin.H{"ok": true, "message": "reconciliation queued"})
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
