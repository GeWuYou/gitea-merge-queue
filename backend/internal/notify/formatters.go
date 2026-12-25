package notify

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/GeWuYou/mergerail/internal/domain"
)

type preparedHTTPRequest struct {
	TargetURL string
	Body      []byte
	Headers   map[string]string
}

// SignFeishu computes the Feishu/Lark custom bot HMAC-SHA256 base64 signature for timestamp (unix seconds) and secret.
func SignFeishu(timestamp int64, secret string) string {
	stringToSign := strconv.FormatInt(timestamp, 10) + "\n" + secret
	mac := hmac.New(sha256.New, []byte(stringToSign))
	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

// SignDingTalk computes the DingTalk custom robot HMAC-SHA256 base64 signature for timestampMs (unix millis) and secret.
func SignDingTalk(timestampMs int64, secret string) string {
	stringToSign := fmt.Sprintf("%d\n%s", timestampMs, secret)
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(stringToSign))
	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

func formatChannelHTTPRequest(ch domain.NotificationChannel, payload Payload, now time.Time) (preparedHTTPRequest, error) {
	norm := ch.Normalized()
	switch norm.Kind {
	case domain.NotifyKindGenericWebhook:
		return formatGenericWebhook(norm, payload)
	case domain.NotifyKindSlack:
		return formatSlack(norm, payload)
	case domain.NotifyKindDiscord:
		return formatDiscord(norm, payload)
	case domain.NotifyKindFeishu:
		return formatFeishu(norm, payload, now)
	case domain.NotifyKindDingTalk:
		return formatDingTalk(norm, payload, now)
	case domain.NotifyKindTelegram:
		return formatTelegram(norm, payload)
	default:
		return preparedHTTPRequest{}, fmt.Errorf("%w: unsupported HTTP notification channel kind %q", domain.ErrInvalidPolicy, norm.Kind)
	}
}

func formatGenericWebhook(ch domain.NotificationChannel, payload Payload) (preparedHTTPRequest, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return preparedHTTPRequest{}, err
	}
	headers := map[string]string{
		"Content-Type":      "application/json",
		"User-Agent":        "MergeRail-Notifier/1.0",
		"X-MergeRail-Event": payload.Event,
	}
	if ch.Secret != "" {
		headers[SignatureHeader] = SignBody(body, ch.Secret)
	}
	return preparedHTTPRequest{
		TargetURL: ch.TargetURL,
		Body:      body,
		Headers:   headers,
	}, nil
}

func formatSlack(ch domain.NotificationChannel, payload Payload) (preparedHTTPRequest, error) {
	title := fmt.Sprintf("MergeRail: %s", payload.Event)
	text := fmt.Sprintf("[MergeRail] %s: %s", payload.Event, payload.Summary)
	sectionText := payload.Summary
	if detailLines := formatDetailsMarkdown(payload.Details); detailLines != "" {
		sectionText += "\n" + detailLines
	}

	doc := map[string]any{
		"text": text,
		"blocks": []map[string]any{
			{
				"type": "header",
				"text": map[string]any{
					"type":  "plain_text",
					"text":  title,
					"emoji": true,
				},
			},
			{
				"type": "section",
				"text": map[string]any{
					"type": "mrkdwn",
					"text": sectionText,
				},
			},
		},
	}
	if username := extractStringConfig(ch.Config, "username"); username != "" {
		doc["username"] = username
	}
	return marshalJSONRequest(ch.TargetURL, doc)
}

func formatDiscord(ch domain.NotificationChannel, payload Payload) (preparedHTTPRequest, error) {
	fields := make([]map[string]any, 0, len(payload.Details))
	for _, k := range sortedDetailKeys(payload.Details) {
		fields = append(fields, map[string]any{
			"name":   k,
			"value":  fmt.Sprint(payload.Details[k]),
			"inline": true,
		})
	}
	embed := map[string]any{
		"title":       fmt.Sprintf("MergeRail: %s", payload.Event),
		"description": payload.Summary,
		"color":       eventSeverityColor(payload.Event),
		"timestamp":   payload.Timestamp.UTC().Format(time.RFC3339),
	}
	if len(fields) > 0 {
		embed["fields"] = fields
	}

	doc := map[string]any{
		"content": fmt.Sprintf("[MergeRail] %s: %s", payload.Event, payload.Summary),
		"embeds":  []map[string]any{embed},
	}
	if username := extractStringConfig(ch.Config, "username"); username != "" {
		doc["username"] = username
	}
	return marshalJSONRequest(ch.TargetURL, doc)
}

func formatFeishu(ch domain.NotificationChannel, payload Payload, now time.Time) (preparedHTTPRequest, error) {
	content := "**" + payload.Summary + "**"
	if detailLines := formatDetailsMarkdown(payload.Details); detailLines != "" {
		content += "\n" + detailLines
	}

	doc := map[string]any{
		"msg_type": "interactive",
		"card": map[string]any{
			"header": map[string]any{
				"title": map[string]any{
					"tag":     "plain_text",
					"content": fmt.Sprintf("MergeRail: %s", payload.Event),
				},
				"template": eventFeishuTemplate(payload.Event),
			},
			"elements": []map[string]any{
				{
					"tag":     "markdown",
					"content": content,
				},
			},
		},
	}
	if ch.Secret != "" {
		ts := now.UTC().Unix()
		doc["timestamp"] = strconv.FormatInt(ts, 10)
		doc["sign"] = SignFeishu(ts, ch.Secret)
	}
	return marshalJSONRequest(ch.TargetURL, doc)
}

func formatDingTalk(ch domain.NotificationChannel, payload Payload, now time.Time) (preparedHTTPRequest, error) {
	targetURL := ch.TargetURL
	if ch.Secret != "" {
		u, err := url.Parse(targetURL)
		if err != nil {
			return preparedHTTPRequest{}, fmt.Errorf("parse dingtalk target_url: %w", err)
		}
		tsMs := now.UTC().UnixMilli()
		q := u.Query()
		q.Set("timestamp", strconv.FormatInt(tsMs, 10))
		q.Set("sign", SignDingTalk(tsMs, ch.Secret))
		u.RawQuery = q.Encode()
		targetURL = u.String()
	}

	title := fmt.Sprintf("MergeRail: %s", payload.Event)
	md := fmt.Sprintf("### %s\n\n%s", title, payload.Summary)
	if detailLines := formatDetailsMarkdown(payload.Details); detailLines != "" {
		md += "\n\n" + detailLines
	}

	doc := map[string]any{
		"msgtype":  "markdown",
		"msg_type": "markdown",
		"markdown": map[string]any{
			"title": title,
			"text":  md,
		},
	}
	return marshalJSONRequest(targetURL, doc)
}

func formatTelegram(ch domain.NotificationChannel, payload Payload) (preparedHTTPRequest, error) {
	chatID := domain.ExtractTelegramChatID(ch.Config)
	if chatID == "" {
		return preparedHTTPRequest{}, fmt.Errorf("%w: telegram channel requires config.chat_id", domain.ErrInvalidPolicy)
	}
	targetURL := ch.TargetURL
	if targetURL == "" {
		if ch.Secret == "" {
			return preparedHTTPRequest{}, fmt.Errorf("%w: telegram channel requires bot token secret or target_url", domain.ErrInvalidPolicy)
		}
		targetURL = fmt.Sprintf("https://api.telegram.org/bot%s/sendMessage", ch.Secret)
	}

	text := fmt.Sprintf("[MergeRail] %s\n%s", payload.Event, payload.Summary)
	if detailLines := formatDetailsPlain(payload.Details); detailLines != "" {
		text += "\n" + detailLines
	}
	doc := map[string]any{
		"chat_id": chatID,
		"text":    text,
	}
	return marshalJSONRequest(targetURL, doc)
}

func marshalJSONRequest(targetURL string, doc any) (preparedHTTPRequest, error) {
	body, err := json.Marshal(doc)
	if err != nil {
		return preparedHTTPRequest{}, err
	}
	return preparedHTTPRequest{
		TargetURL: targetURL,
		Body:      body,
		Headers: map[string]string{
			"Content-Type": "application/json",
			"User-Agent":   "MergeRail-Notifier/1.0",
		},
	}, nil
}

func sortedDetailKeys(details map[string]any) []string {
	keys := make([]string, 0, len(details))
	for k := range details {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func formatDetailsMarkdown(details map[string]any) string {
	if len(details) == 0 {
		return ""
	}
	lines := make([]string, 0, len(details))
	for _, k := range sortedDetailKeys(details) {
		lines = append(lines, fmt.Sprintf("- **%s**: `%v`", k, details[k]))
	}
	return strings.Join(lines, "\n")
}

func formatDetailsPlain(details map[string]any) string {
	if len(details) == 0 {
		return ""
	}
	lines := make([]string, 0, len(details))
	for _, k := range sortedDetailKeys(details) {
		lines = append(lines, fmt.Sprintf("%s: %v", k, details[k]))
	}
	return strings.Join(lines, "\n")
}

func extractStringConfig(cfg map[string]any, key string) string {
	if cfg == nil {
		return ""
	}
	if v, ok := cfg[key].(string); ok {
		return strings.TrimSpace(v)
	}
	return ""
}

func eventSeverityColor(event string) int {
	switch event {
	case domain.NotifyEventPREjected,
		domain.NotifyEventWebhookSignatureError,
		domain.NotifyEventTokenReplayDetected,
		domain.NotifyEventBreakGlassUsed,
		domain.NotifyEventRunnerOffline:
		return 0xDC2626
	case domain.NotifyEventBatchFallback,
		domain.NotifyEventQueuePaused,
		domain.NotifyEventQueueStuck,
		domain.NotifyEventCITimeoutSpike,
		domain.NotifyEventStorageCapEnforced:
		return 0xD97706
	default:
		return 0x2563EB
	}
}

func eventFeishuTemplate(event string) string {
	switch event {
	case domain.NotifyEventPREjected,
		domain.NotifyEventWebhookSignatureError,
		domain.NotifyEventTokenReplayDetected,
		domain.NotifyEventBreakGlassUsed,
		domain.NotifyEventRunnerOffline:
		return "red"
	case domain.NotifyEventBatchFallback,
		domain.NotifyEventQueuePaused,
		domain.NotifyEventQueueStuck,
		domain.NotifyEventCITimeoutSpike,
		domain.NotifyEventStorageCapEnforced:
		return "orange"
	default:
		return "blue"
	}
}
