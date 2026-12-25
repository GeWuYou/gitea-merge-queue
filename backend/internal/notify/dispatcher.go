package notify

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/GeWuYou/mergerail/internal/domain"
)

type channelDeliveryResult struct {
	OK         bool
	StatusCode int
	Attempts   int
	LatencyMs  int64
	Error      string
	Err        error
}

func (r channelDeliveryResult) toTestResult() TestResult {
	return TestResult{
		OK:         r.OK,
		StatusCode: r.StatusCode,
		LatencyMs:  r.LatencyMs,
		Error:      r.Error,
	}
}

// SendChannelTest synchronously validates and sends a test notification to ch.
// When a store is attached, the delivery attempt outcome is persisted to notification_deliveries.
func (n *WebhookNotifier) SendChannelTest(ctx context.Context, ch domain.NotificationChannel) error {
	if n == nil {
		return fmt.Errorf("%w: notifier unavailable", domain.ErrInvalidPolicy)
	}
	norm := ch.Normalized()
	if err := domain.ValidateNotificationChannel(norm); err != nil {
		return err
	}

	payload := Payload{
		Event:     "test",
		Timestamp: time.Now().UTC(),
		Summary:   "MergeRail test notification",
		Details: map[string]any{
			"source":  "notification_channel_test",
			"channel": norm.Name,
		},
	}
	res := n.deliverChannel(ctx, norm, payload)
	if n.getStore() != nil {
		n.recordDelivery(ctx, norm, payload, res)
	}
	if !res.OK {
		if res.Err != nil {
			return fmt.Errorf("channel %q test delivery failed: %w", norm.Name, res.Err)
		}
		return fmt.Errorf("channel %q test delivery failed: %s", norm.Name, res.Error)
	}
	return nil
}

func (n *WebhookNotifier) dispatchDBChannels(ctx context.Context, payload Payload) {
	st := n.getStore()
	if st == nil {
		return
	}
	channels, err := st.ListNotificationChannels(ctx)
	if err != nil {
		n.logger.Warn("failed to load notification channels for dispatch", "event", payload.Event, "error", err)
		return
	}
	repo := extractPayloadRepo(payload.Details)
	for _, ch := range channels {
		if !channelMatchesEvent(ch, payload.Event, repo) {
			continue
		}
		res := n.deliverChannel(ctx, ch, payload)
		if !res.OK {
			n.logger.Warn("notification channel delivery failed",
				"channel_id", ch.ID,
				"channel_name", ch.Name,
				"channel_kind", ch.Kind,
				"event", payload.Event,
				"status_code", res.StatusCode,
				"attempts", res.Attempts,
				"error", res.Error,
			)
		}
		n.recordDelivery(ctx, ch, payload, res)
	}
}

func channelMatchesEvent(ch domain.NotificationChannel, event, repo string) bool {
	if !ch.Enabled {
		return false
	}
	if !slices.Contains(ch.Events, event) {
		return false
	}
	return domain.MatchRepoPatterns(ch.RepoPatterns, repo)
}

func extractPayloadRepo(details map[string]any) string {
	if details == nil {
		return ""
	}
	for _, key := range []string{"repo", "repo_full_name"} {
		if v, ok := details[key].(string); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func (n *WebhookNotifier) deliverLegacy(ctx context.Context, job deliveryJob) channelDeliveryResult {
	ch := domain.NotificationChannel{
		Name:      "legacy_webhook",
		Kind:      domain.NotifyKindGenericWebhook,
		TargetURL: job.targetURL,
		Secret:    job.secret,
	}
	return n.deliverChannel(ctx, ch, job.payload)
}

func (n *WebhookNotifier) deliverChannel(ctx context.Context, ch domain.NotificationChannel, payload Payload) channelDeliveryResult {
	if ch.Kind == domain.NotifyKindSMTP {
		return deliverSMTP(ctx, ch, payload, n.retryBaseDelay)
	}
	start := time.Now()
	prepared, err := formatChannelHTTPRequest(ch, payload, time.Now().UTC())
	if err != nil {
		return channelDeliveryResult{
			OK:        false,
			Attempts:  1,
			LatencyMs: time.Since(start).Milliseconds(),
			Error:     err.Error(),
			Err:       err,
		}
	}
	return n.deliverHTTPWithRetry(ctx, prepared, start)
}

func (n *WebhookNotifier) deliverHTTPWithRetry(ctx context.Context, prepared preparedHTTPRequest, start time.Time) channelDeliveryResult {
	if err := validateTargetURL(prepared.TargetURL); err != nil {
		return channelDeliveryResult{
			OK:        false,
			Attempts:  1,
			LatencyMs: time.Since(start).Milliseconds(),
			Error:     err.Error(),
			Err:       err,
		}
	}

	var last channelDeliveryResult
	baseDelay := n.retryBaseDelay
	if baseDelay <= 0 {
		baseDelay = defaultRetryBase
	}
	for attempt := range defaultMaxAttempts {
		res, retryable := n.deliverHTTPAttempt(ctx, prepared, start, attempt+1)
		if res.OK || !retryable || attempt == defaultMaxAttempts-1 || ctx.Err() != nil {
			return res
		}
		last = res
		backoff := baseDelay * time.Duration(1<<attempt)
		timer := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
			timer.Stop()
			last.LatencyMs = time.Since(start).Milliseconds()
			return last
		case <-timer.C:
		}
	}
	return last
}

func (n *WebhookNotifier) deliverHTTPAttempt(
	ctx context.Context,
	prepared preparedHTTPRequest,
	start time.Time,
	attemptNum int,
) (channelDeliveryResult, bool) {
	reqCtx, cancel := context.WithTimeout(ctx, defaultHTTPTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, prepared.TargetURL, bytes.NewReader(prepared.Body))
	if err != nil {
		return channelDeliveryResult{
			OK:        false,
			Attempts:  attemptNum,
			LatencyMs: time.Since(start).Milliseconds(),
			Error:     err.Error(),
			Err:       err,
		}, false
	}
	for k, v := range prepared.Headers {
		req.Header.Set(k, v)
	}

	resp, err := n.client.Do(req)
	latency := time.Since(start).Milliseconds()
	if err != nil {
		retryable := !errors.Is(err, errBlockedWebhookTarget) && ctx.Err() == nil
		return channelDeliveryResult{
			OK:        false,
			Attempts:  attemptNum,
			LatencyMs: latency,
			Error:     err.Error(),
			Err:       err,
		}, retryable
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))

	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return channelDeliveryResult{
			OK:         true,
			StatusCode: resp.StatusCode,
			Attempts:   attemptNum,
			LatencyMs:  latency,
		}, false
	}
	retryable := resp.StatusCode >= 500 && resp.StatusCode <= 599
	return channelDeliveryResult{
		OK:         false,
		StatusCode: resp.StatusCode,
		Attempts:   attemptNum,
		LatencyMs:  latency,
		Error:      fmt.Sprintf("webhook returned HTTP %d", resp.StatusCode),
	}, retryable
}

func (n *WebhookNotifier) recordDelivery(ctx context.Context, ch domain.NotificationChannel, payload Payload, res channelDeliveryResult) {
	st := n.getStore()
	if st == nil {
		return
	}
	status := domain.NotifyDeliveryStatusSent
	if !res.OK {
		status = domain.NotifyDeliveryStatusFailed
	}
	attempts := res.Attempts
	if attempts <= 0 {
		attempts = 1
	}
	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	if err := st.AppendNotificationDelivery(writeCtx, domain.NotificationDelivery{
		ChannelID:    ch.ID,
		ChannelName:  ch.Name,
		ChannelKind:  ch.Kind,
		Event:        payload.Event,
		RepoFullName: extractPayloadRepo(payload.Details),
		Status:       status,
		HTTPStatus:   res.StatusCode,
		Attempts:     attempts,
		ErrorMessage: res.Error,
		CreatedAt:    time.Now().UTC(),
	}); err != nil {
		n.logger.Warn("failed to persist notification delivery outcome",
			"channel_id", ch.ID,
			"channel_name", ch.Name,
			"event", payload.Event,
			"error", err,
		)
	}
}
