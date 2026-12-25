package railclient

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/GeWuYou/mergerail/internal/api/generated"
)

// NotificationDeliveryQuery holds filter and pagination options for listing outbound notification deliveries.
type NotificationDeliveryQuery struct {
	ChannelID string
	Event     string
	Status    string
	Repo      string
	Limit     int
	Offset    int
}

// ListNotificationChannels lists all configured multi-channel notification destinations (secrets redacted).
func (c *Client) ListNotificationChannels(ctx context.Context) (generated.NotificationChannelListResponse, error) {
	var out generated.NotificationChannelListResponse
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/notifications/channels", nil, &out)
	return out, err
}

// CreateNotificationChannel creates a new multi-channel notification destination.
func (c *Client) CreateNotificationChannel(ctx context.Context, req generated.NotificationChannelRequest) (generated.NotificationChannel, error) {
	var out generated.NotificationChannel
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/notifications/channels", req, &out)
	return out, err
}

// UpdateNotificationChannel updates an existing multi-channel notification destination by ID.
func (c *Client) UpdateNotificationChannel(ctx context.Context, id string, req generated.NotificationChannelRequest) (generated.NotificationChannel, error) {
	var out generated.NotificationChannel
	err := c.doJSON(ctx, http.MethodPut, "/api/v1/notifications/channels/"+url.PathEscape(id), req, &out)
	return out, err
}

// DeleteNotificationChannel deletes a configured notification channel by ID.
func (c *Client) DeleteNotificationChannel(ctx context.Context, id string) (generated.ActionResult, error) {
	var out generated.ActionResult
	err := c.doJSON(ctx, http.MethodDelete, "/api/v1/notifications/channels/"+url.PathEscape(id), nil, &out)
	return out, err
}

// TestNotificationChannel triggers a live test alert to a saved notification channel.
func (c *Client) TestNotificationChannel(ctx context.Context, id string) (generated.NotificationChannelTestResponse, error) {
	var out generated.NotificationChannelTestResponse
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/notifications/channels/"+url.PathEscape(id)+"/test", nil, &out)
	return out, err
}

// ListNotificationDeliveries returns paginated outbound notification delivery ledger entries.
func (c *Client) ListNotificationDeliveries(ctx context.Context, query NotificationDeliveryQuery) (generated.NotificationDeliveryListResponse, error) {
	q := url.Values{}
	if v := strings.TrimSpace(query.ChannelID); v != "" {
		q.Set("channel_id", v)
	}
	if v := strings.TrimSpace(query.Event); v != "" {
		q.Set("event", v)
	}
	if v := strings.TrimSpace(query.Status); v != "" {
		q.Set("status", v)
	}
	if v := strings.TrimSpace(query.Repo); v != "" {
		q.Set("repo", v)
	}
	if query.Limit > 0 {
		q.Set("limit", strconv.Itoa(query.Limit))
	}
	if query.Offset > 0 {
		q.Set("offset", strconv.Itoa(query.Offset))
	}
	path := "/api/v1/notifications/deliveries"
	if enc := q.Encode(); enc != "" {
		path += "?" + enc
	}
	var out generated.NotificationDeliveryListResponse
	err := c.doJSON(ctx, http.MethodGet, path, nil, &out)
	return out, err
}
