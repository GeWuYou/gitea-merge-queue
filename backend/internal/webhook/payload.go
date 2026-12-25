package webhook

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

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

func extractBurstSHA(payload giteaWebhookPayload) string {
	if sha := strings.TrimSpace(payload.SHA); sha != "" {
		return sha
	}
	if payload.WorkflowRun != nil {
		return strings.TrimSpace(payload.WorkflowRun.HeadSHA)
	}
	return ""
}

func isNonCreatedPRComment(event, eventType string, payload giteaWebhookPayload) bool {
	isCommentEvent := event == "issue_comment" || event == "pull_request_comment" || eventType == "pull_request_comment"
	if !isCommentEvent || strings.EqualFold(strings.TrimSpace(payload.Action), "created") {
		return false
	}
	return payload.IsPull || (payload.Issue != nil && isNonNullJSON(payload.Issue.PullRequest))
}

func isMergeRailCommand(body string) bool {
	for _, rawLine := range strings.Split(body, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		return len(fields) >= 2 && strings.EqualFold(fields[0], "/mergerail")
	}
	return false
}

func isNonNullJSON(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	return len(trimmed) > 0 && !bytes.Equal(trimmed, []byte("null"))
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

// isBotSelfEvent ignores comment or label events authored by the bot itself to prevent self-loops.
func (h *Handler) isBotSelfEvent(event, eventType string, payload giteaWebhookPayload) bool {
	if h.notifier == nil {
		return false
	}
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
