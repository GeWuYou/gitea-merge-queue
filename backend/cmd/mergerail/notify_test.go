package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/GeWuYou/mergerail/internal/api/generated"
)

const cliNotifyChannelID = "0195b4e2-3d9a-7000-8000-000000000701"

func TestCLINotifyCommandsAndCompletion(t *testing.T) {
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	sampleCh := generated.NotificationChannel{
		ID:           cliNotifyChannelID,
		Name:         "ops-slack",
		Kind:         generated.NotificationChannelKindSlack,
		Enabled:      true,
		TargetURL:    "https://hooks.slack.example/services/T/B/X",
		HasSecret:    true,
		Config:       map[string]any{},
		Events:       []generated.NotificationEventType{generated.NotificationEventPREjected, generated.NotificationEventQueuePaused},
		RepoPatterns: []string{"acme/*"},
		CreatedAt:    now,
		UpdatedAt:    now,
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /api/v1/notifications/channels":
			_ = json.NewEncoder(w).Encode(generated.NotificationChannelListResponse{Channels: []generated.NotificationChannel{sampleCh}})
		case "POST /api/v1/notifications/channels":
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(sampleCh)
		case "PUT /api/v1/notifications/channels/" + cliNotifyChannelID:
			_ = json.NewEncoder(w).Encode(sampleCh)
		case "DELETE /api/v1/notifications/channels/" + cliNotifyChannelID:
			_ = json.NewEncoder(w).Encode(generated.ActionResult{Ok: true, Message: "notification channel deleted"})
		case "POST /api/v1/notifications/channels/" + cliNotifyChannelID + "/test":
			_ = json.NewEncoder(w).Encode(generated.NotificationChannelTestResponse{
				Ok:          true,
				ChannelID:   cliNotifyChannelID,
				ChannelName: "ops-slack",
				LatencyMs:   19,
			})
		case "GET /api/v1/notifications/deliveries":
			repo := "acme/api"
			chID := cliNotifyChannelID
			_ = json.NewEncoder(w).Encode(generated.NotificationDeliveryListResponse{
				Deliveries: []generated.NotificationDelivery{{
					ID:           1,
					ChannelID:    &chID,
					ChannelName:  "ops-slack",
					ChannelKind:  generated.NotificationChannelKindSlack,
					Event:        "queue_paused",
					RepoFullName: &repo,
					Status:       generated.NotificationDeliveryStatusSent,
					HTTPStatus:   200,
					Attempts:     1,
					CreatedAt:    now,
				}},
				Total: 1,
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	base := []string{"--url", srv.URL, "--token", "mrk_test"}
	cases := []struct {
		name string
		args []string
		want string
	}{
		{"channels list human", []string{"notify", "channels", "list"}, "ops-slack"},
		{"channels list json", []string{"notify", "channels", "list", "--json"}, cliNotifyChannelID},
		{"channels create", []string{"notify", "channels", "create", "--name", "ops-slack", "--kind", "slack", "--target-url", "https://hooks.slack.example/x", "--events", "pr_ejected,queue_paused", "--repos", "acme/*"}, "Created notification channel"},
		{"channels update", []string{"notify", "channels", "update", cliNotifyChannelID, "--name", "ops-slack", "--kind", "slack", "--target-url", "https://hooks.slack.example/x", "--events", "pr_ejected", "--json"}, `"name": "ops-slack"`},
		{"channels test", []string{"notify", "channels", "test", cliNotifyChannelID}, "Delivered test alert to ops-slack"},
		{"channels delete", []string{"notify", "channels", "delete", cliNotifyChannelID, "--json"}, `"ok": true`},
		{"deliveries human", []string{"notify", "deliveries", "--status", "sent"}, "queue_paused"},
		{"deliveries json", []string{"notify", "deliveries", "--channel-id", cliNotifyChannelID, "--json"}, `"total": 1`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			argv := append(append([]string(nil), base...), tc.args...)
			if err := run(context.Background(), argv, &stdout, &stderr); err != nil {
				t.Fatalf("run(%v) failed: %v\nstderr=%s", tc.args, err, stderr.String())
			}
			if !strings.Contains(stdout.String(), tc.want) {
				t.Fatalf("run(%v) stdout=%q missing %q", tc.args, stdout.String(), tc.want)
			}
		})
	}

	for _, shell := range []string{"bash", "zsh", "fish", "powershell"} {
		var stdout, stderr bytes.Buffer
		if err := run(context.Background(), []string{"completion", shell}, &stdout, &stderr); err != nil {
			t.Fatalf("completion %s failed: %v", shell, err)
		}
		if !strings.Contains(stdout.String(), "notify") {
			t.Fatalf("completion %s missing notify command", shell)
		}
	}
}
