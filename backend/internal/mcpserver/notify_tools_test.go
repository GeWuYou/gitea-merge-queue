package mcpserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/GeWuYou/mergerail/internal/api/generated"
	"github.com/GeWuYou/mergerail/internal/railclient"
)

const mcpNotifyChannelID = "0195b4e2-3d9a-7000-8000-000000000702"

func TestMCPServerNotifyToolsEndToEnd(t *testing.T) {
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	sampleCh := generated.NotificationChannel{
		ID:           mcpNotifyChannelID,
		Name:         "release-feishu",
		Kind:         generated.NotificationChannelKindFeishu,
		Enabled:      true,
		TargetURL:    "https://open.feishu.cn/open-apis/bot/v2/hook/abc",
		HasSecret:    true,
		Config:       map[string]any{},
		Events:       []generated.NotificationEventType{generated.NotificationEventQueuePaused, generated.NotificationEventBreakGlassUsed},
		RepoPatterns: []string{"acme/*"},
		CreatedAt:    now,
		UpdatedAt:    now,
	}

	apiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /api/v1/notifications/channels":
			_ = json.NewEncoder(w).Encode(generated.NotificationChannelListResponse{Channels: []generated.NotificationChannel{sampleCh}})
		case "POST /api/v1/notifications/channels":
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(sampleCh)
		case "PUT /api/v1/notifications/channels/" + mcpNotifyChannelID:
			_ = json.NewEncoder(w).Encode(sampleCh)
		case "DELETE /api/v1/notifications/channels/" + mcpNotifyChannelID:
			_ = json.NewEncoder(w).Encode(generated.ActionResult{Ok: true, Message: "notification channel deleted"})
		case "POST /api/v1/notifications/channels/" + mcpNotifyChannelID + "/test":
			_ = json.NewEncoder(w).Encode(generated.NotificationChannelTestResponse{
				Ok:          true,
				ChannelID:   mcpNotifyChannelID,
				ChannelName: "release-feishu",
				LatencyMs:   15,
			})
		case "GET /api/v1/notifications/deliveries":
			chID := mcpNotifyChannelID
			_ = json.NewEncoder(w).Encode(generated.NotificationDeliveryListResponse{
				Deliveries: []generated.NotificationDelivery{{
					ID:          7,
					ChannelID:   &chID,
					ChannelName: "release-feishu",
					ChannelKind: generated.NotificationChannelKindFeishu,
					Event:       "break_glass_used",
					Status:      generated.NotificationDeliveryStatusSent,
					HTTPStatus:  200,
					Attempts:    1,
					CreatedAt:   now,
				}},
				Total: 1,
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer apiSrv.Close()

	srv := New(railclient.New(apiSrv.URL, "mrk_test", apiSrv.Client()), "v1.0.0-test")
	calls := []struct {
		name string
		args string
		want string
	}{
		{"mq_list_notify_channels", `{}`, `"release-feishu"`},
		{"mq_create_notify_channel", `{"name":"release-feishu","kind":"feishu","target_url":"https://open.feishu.cn/open-apis/bot/v2/hook/abc","events":["queue_paused","break_glass_used"]}`, `"release-feishu"`},
		{"mq_update_notify_channel", `{"id":"` + mcpNotifyChannelID + `","name":"release-feishu","kind":"feishu","target_url":"https://open.feishu.cn/open-apis/bot/v2/hook/abc","events":["queue_paused"]}`, `"feishu"`},
		{"mq_test_notify_channel", `{"id":"` + mcpNotifyChannelID + `"}`, `"latency_ms": 15`},
		{"mq_list_notify_deliveries", `{"channel_id":"` + mcpNotifyChannelID + `","status":"sent","limit":20}`, `"break_glass_used"`},
		{"mq_delete_notify_channel", `{"id":"` + mcpNotifyChannelID + `"}`, `"notification channel deleted"`},
	}

	for _, tc := range calls {
		t.Run(tc.name, func(t *testing.T) {
			req := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"` + tc.name + `","arguments":` + tc.args + `}}`
			respBytes, isNotif, _, _, parseErr := srv.HandleMessage(context.Background(), []byte(req))
			if isNotif || parseErr {
				t.Fatalf("unexpected flags: isNotif=%v parseErr=%v", isNotif, parseErr)
			}
			var decoded struct {
				Result toolCallResult `json:"result"`
			}
			if err := json.Unmarshal(respBytes, &decoded); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			if decoded.Result.IsError || len(decoded.Result.Content) == 0 || !strings.Contains(decoded.Result.Content[0].Text, tc.want) {
				t.Fatalf("tool %s failed: got=%+v want substr %q", tc.name, decoded.Result, tc.want)
			}
		})
	}
}
