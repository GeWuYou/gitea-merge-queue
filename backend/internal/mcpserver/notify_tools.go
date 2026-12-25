package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/GeWuYou/mergerail/internal/api/generated"
	"github.com/GeWuYou/mergerail/internal/railclient"
)

var allNotifyChannelKinds = []string{
	"generic_webhook",
	"slack",
	"discord",
	"feishu",
	"dingtalk",
	"telegram",
	"smtp",
}

var allNotifyEventNames = []string{
	"pr_ejected",
	"batch_fallback",
	"webhook_signature_error",
	"update_available",
	"runner_offline",
	"queue_paused",
	"queue_stuck",
	"ci_timeout_spike",
	"storage_cap_enforced",
	"token_replay_detected",
	"break_glass_used",
}

func notifyChannelPayloadSchema(includeClearSecret bool) map[string]any {
	props := map[string]any{
		"name":       map[string]any{"type": "string", "description": "Unique notification channel name (1..120 chars)"},
		"kind":       map[string]any{"type": "string", "enum": allNotifyChannelKinds},
		"enabled":    map[string]any{"type": "boolean", "description": "Whether alerts are dispatched to this channel (default true)"},
		"target_url": map[string]any{"type": "string", "description": "HTTP(S) webhook URL, SMTP host:port, or optional Telegram API URL"},
		"secret":     map[string]any{"type": "string", "description": "Write-only secret / bot token / SMTP password (omit on update to preserve)"},
		"config":     map[string]any{"type": "object", "description": "Kind-specific JSON config (e.g. telegram chat_id, smtp from/to/username/use_starttls)"},
		"events": map[string]any{
			"type":  "array",
			"items": map[string]any{"type": "string", "enum": allNotifyEventNames},
		},
		"repo_patterns": map[string]any{
			"type":        "array",
			"items":       map[string]any{"type": "string"},
			"description": "Optional owner/repo glob filters (empty matches all repositories)",
		},
	}
	if includeClearSecret {
		props["clear_secret"] = map[string]any{"type": "boolean", "description": "Clear saved secret when true"}
	}
	return props
}

func notifyToolDefinitions() []toolDefinition {
	createProps := notifyChannelPayloadSchema(false)
	updateProps := notifyChannelPayloadSchema(true)
	updateProps["id"] = map[string]any{"type": "string", "description": "Notification channel UUIDv7 ID"}

	return []toolDefinition{
		{
			Name:        "mq_list_notify_channels",
			Description: "List configured multi-channel notification destinations (secrets redacted, admin only).",
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
		},
		{
			Name:        "mq_create_notify_channel",
			Description: "Create a new multi-channel notification destination (generic_webhook, slack, discord, feishu, dingtalk, telegram, smtp; admin only).",
			InputSchema: map[string]any{
				"type":       "object",
				"required":   []string{"name", "kind", "events"},
				"properties": createProps,
			},
		},
		{
			Name:        "mq_update_notify_channel",
			Description: "Update an existing notification channel by ID, preserving saved secret unless secret or clear_secret is supplied (admin only).",
			InputSchema: map[string]any{
				"type":       "object",
				"required":   []string{"id", "name", "kind", "events"},
				"properties": updateProps,
			},
		},
		{
			Name:        "mq_delete_notify_channel",
			Description: "Delete a configured notification channel by ID (admin only).",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"id"},
				"properties": map[string]any{
					"id": map[string]any{"type": "string", "description": "Notification channel UUIDv7 ID"},
				},
			},
		},
		{
			Name:        "mq_test_notify_channel",
			Description: "Send a live test notification to a saved notification channel by ID and record the delivery outcome (admin only).",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"id"},
				"properties": map[string]any{
					"id": map[string]any{"type": "string", "description": "Notification channel UUIDv7 ID"},
				},
			},
		},
		{
			Name:        "mq_list_notify_deliveries",
			Description: "List recent outbound notification delivery outcomes with optional channel, event, status, and repo filters (admin only).",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"channel_id": map[string]any{"type": "string"},
					"event":      map[string]any{"type": "string"},
					"status":     map[string]any{"type": "string", "enum": []string{"sent", "failed", "skipped"}},
					"repo":       map[string]any{"type": "string"},
					"limit":      map[string]any{"type": "integer", "minimum": 1, "maximum": 200},
					"offset":     map[string]any{"type": "integer", "minimum": 0},
				},
			},
		},
	}
}

type notifyChannelToolArgs struct {
	ID           string          `json:"id"`
	Name         string          `json:"name"`
	Kind         string          `json:"kind"`
	Enabled      *bool           `json:"enabled"`
	TargetURL    *string         `json:"target_url"`
	Secret       *string         `json:"secret"`
	ClearSecret  *bool           `json:"clear_secret"`
	Config       *map[string]any `json:"config"`
	Events       []string        `json:"events"`
	RepoPatterns *[]string       `json:"repo_patterns"`
}

func (a notifyChannelToolArgs) toRequest() generated.NotificationChannelRequest {
	enabled := true
	if a.Enabled != nil {
		enabled = *a.Enabled
	}
	events := make([]generated.NotificationEventType, 0, len(a.Events))
	for _, ev := range a.Events {
		if trimmed := strings.TrimSpace(ev); trimmed != "" {
			events = append(events, generated.NotificationEventType(trimmed))
		}
	}
	return generated.NotificationChannelRequest{
		Name:         strings.TrimSpace(a.Name),
		Kind:         generated.NotificationChannelKind(strings.TrimSpace(a.Kind)),
		Enabled:      enabled,
		TargetURL:    a.TargetURL,
		Secret:       a.Secret,
		ClearSecret:  a.ClearSecret,
		Config:       a.Config,
		Events:       events,
		RepoPatterns: a.RepoPatterns,
	}
}

func (s *Server) callNotifyTool(ctx context.Context, name string, rawArgs json.RawMessage) (any, bool, error) {
	switch name {
	case "mq_list_notify_channels":
		res, err := s.client.ListNotificationChannels(ctx)
		return res, true, err
	case "mq_create_notify_channel":
		var a notifyChannelToolArgs
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return nil, true, err
		}
		res, err := s.client.CreateNotificationChannel(ctx, a.toRequest())
		return res, true, err
	case "mq_update_notify_channel":
		var a notifyChannelToolArgs
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return nil, true, err
		}
		id := strings.TrimSpace(a.ID)
		if id == "" {
			return nil, true, fmt.Errorf("id is required")
		}
		res, err := s.client.UpdateNotificationChannel(ctx, id, a.toRequest())
		return res, true, err
	case "mq_delete_notify_channel":
		var a struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return nil, true, err
		}
		id := strings.TrimSpace(a.ID)
		if id == "" {
			return nil, true, fmt.Errorf("id is required")
		}
		res, err := s.client.DeleteNotificationChannel(ctx, id)
		return res, true, err
	case "mq_test_notify_channel":
		var a struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return nil, true, err
		}
		id := strings.TrimSpace(a.ID)
		if id == "" {
			return nil, true, fmt.Errorf("id is required")
		}
		res, err := s.client.TestNotificationChannel(ctx, id)
		return res, true, err
	case "mq_list_notify_deliveries":
		var a struct {
			ChannelID string `json:"channel_id"`
			Event     string `json:"event"`
			Status    string `json:"status"`
			Repo      string `json:"repo"`
			Limit     int    `json:"limit"`
			Offset    int    `json:"offset"`
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return nil, true, err
		}
		res, err := s.client.ListNotificationDeliveries(ctx, railclient.NotificationDeliveryQuery{
			ChannelID: a.ChannelID,
			Event:     a.Event,
			Status:    a.Status,
			Repo:      a.Repo,
			Limit:     a.Limit,
			Offset:    a.Offset,
		})
		return res, true, err
	default:
		return nil, false, nil
	}
}
