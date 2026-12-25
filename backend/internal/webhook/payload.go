package webhook

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"
	"time"
)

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
func (h *Handler) isBotSelfEvent(parsed ParsedWebhook) bool {
	if h.notifier == nil || !parsed.IsBotAction {
		return false
	}
	botLogin := h.notifier.BotLogin()
	if botLogin == "" {
		return false
	}
	return (parsed.Sender != "" && strings.EqualFold(parsed.Sender, botLogin)) ||
		(parsed.CommentAuthor != "" && strings.EqualFold(parsed.CommentAuthor, botLogin))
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
