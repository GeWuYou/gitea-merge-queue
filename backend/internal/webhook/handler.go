package webhook

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"strings"

	"github.com/GeWuYou/gitea-merge-queue/internal/httpresponse"
	"github.com/gin-gonic/gin"
)

// Notifier wakes the scheduler for a specific repository.
type Notifier interface {
	NotifyRepo(owner, repo string)
	BotLogin() string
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

// Handler receives Gitea system/org/repo webhooks with raw-body HMAC-SHA256 verification.
type Handler struct {
	secret   string
	notifier Notifier
	writer   *httpresponse.Writer
	logger   *slog.Logger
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

// Handle processes POST /webhook without blocking Gitea delivery.
func (h *Handler) Handle(c *gin.Context) {
	body, err := io.ReadAll(io.LimitReader(c.Request.Body, 2<<20))
	if err != nil {
		h.writer.WriteError(c, http.StatusBadRequest, "bad_request", "unable to read webhook body")
		return
	}
	sig := c.GetHeader("X-Gitea-Signature")
	if sig == "" {
		sig = c.GetHeader("X-Hub-Signature-256")
	}
	if !VerifySignature(h.secret, body, sig) {
		h.writer.WriteError(c, http.StatusUnauthorized, "invalid_signature", "webhook signature verification failed")
		return
	}

	event := strings.ToLower(strings.TrimSpace(c.GetHeader("X-Gitea-Event")))
	eventType := strings.ToLower(strings.TrimSpace(c.GetHeader("X-Gitea-Event-Type")))
	if event == "ping" || len(body) == 0 {
		c.JSON(http.StatusOK, gin.H{"ok": true, "message": "pong"})
		return
	}

	var payload giteaWebhookPayload
	if err := json.Unmarshal(body, &payload); err != nil {
		h.writer.WriteError(c, http.StatusBadRequest, "invalid_payload", "invalid json payload")
		return
	}

	// Ignore comment or label events authored by the bot itself to prevent self-loops.
	sender := ""
	if payload.Sender != nil {
		sender = payload.Sender.Login
		if sender == "" {
			sender = payload.Sender.Username
		}
	}
	botLogin := h.notifier.BotLogin()
	if botLogin != "" && strings.EqualFold(sender, botLogin) {
		if event == "issue_comment" || eventType == "pull_request_label" || payload.Action == "label_updated" || payload.Action == "label_cleared" {
			c.JSON(http.StatusOK, gin.H{"ok": true, "message": "ignored bot self-event"})
			return
		}
	}

	if payload.Repository != nil {
		owner, repo := extractOwnerRepo(payload.Repository.FullName, payload.Repository.Name, payload.Repository.Owner)
		if owner != "" && repo != "" {
			h.logger.Info("webhook accepted",
				"event", event,
				"event_type", eventType,
				"action", payload.Action,
				"repo", owner+"/"+repo,
			)
			h.notifier.NotifyRepo(owner, repo)
		}
	}

	c.JSON(http.StatusAccepted, gin.H{"ok": true, "message": "reconciliation queued"})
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
