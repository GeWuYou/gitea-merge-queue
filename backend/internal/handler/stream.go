package handler

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"time"

	"github.com/GeWuYou/mergerail/internal/auth"
	"github.com/GeWuYou/mergerail/internal/httpresponse"
	"github.com/GeWuYou/mergerail/internal/realtime"
	"github.com/gin-gonic/gin"
)

type streamTopicCapability struct {
	topic realtime.Topic
	cap   auth.Capability
}

// streamTopicCapabilities maps each SSE invalidation topic to the RBAC read capability required to observe it (R1).
var streamTopicCapabilities = []streamTopicCapability{
	{topic: realtime.TopicOverview, cap: auth.CapDashboardRead},
	{topic: realtime.TopicQueues, cap: auth.CapQueuesRead},
	{topic: realtime.TopicEvents, cap: auth.CapEventsRead},
	{topic: realtime.TopicAudit, cap: auth.CapUsersManage},
	{topic: realtime.TopicAnalytics, cap: auth.CapDashboardRead},
	{topic: realtime.TopicRepos, cap: auth.CapReposRead},
	{topic: realtime.TopicPolicies, cap: auth.CapPoliciesRead},
	{topic: realtime.TopicSettings, cap: auth.CapUsersManage},
	{topic: realtime.TopicAccess, cap: auth.CapDashboardRead},
	{topic: realtime.TopicUpdate, cap: auth.CapDashboardRead},
}

type sseConnectedPayload struct {
	Topics     []realtime.Topic `json:"topics"`
	ServerTime string           `json:"server_time"`
}

type sseInvalidatePayload struct {
	Topics []realtime.Topic `json:"topics"`
	TS     string           `json:"ts"`
}

type sseHeartbeatPayload struct {
	TS string `json:"ts"`
}

func allowedTopicsForActor(actor *auth.Actor) (map[realtime.Topic]bool, []realtime.Topic) {
	allowed := make(map[realtime.Topic]bool, len(streamTopicCapabilities))
	list := make([]realtime.Topic, 0, len(streamTopicCapabilities))
	for _, entry := range streamTopicCapabilities {
		if auth.Authorize(actor, entry.cap) == nil {
			allowed[entry.topic] = true
			list = append(list, entry.topic)
		}
	}
	slices.Sort(list)
	return allowed, list
}

func writeSSEFrame(w http.ResponseWriter, flusher http.Flusher, event string, payload any) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, raw); err != nil {
		return err
	}
	flusher.Flush()
	return nil
}

// HandleStream serves GET /api/v1/stream as an authenticated, capability-filtered SSE invalidation stream.
func (s *Server) HandleStream(errorWriter *httpresponse.Writer) gin.HandlerFunc {
	return func(c *gin.Context) {
		flusher, allowedList, sub, ok := s.initStreamSubscription(c, errorWriter)
		if !ok {
			return
		}
		defer s.realtime.Unsubscribe(sub)

		// Clear http.Server.WriteTimeout for this long-lived SSE connection so idle streams are not cut off at 60s.
		rc := http.NewResponseController(c.Writer)
		_ = rc.SetWriteDeadline(time.Time{})

		c.Header("Content-Type", "text/event-stream; charset=utf-8")
		c.Header("Cache-Control", "no-cache, no-transform")
		c.Header("Connection", "keep-alive")
		c.Header("X-Accel-Buffering", "no")
		c.Status(http.StatusOK)

		if err := writeSSEFrame(c.Writer, flusher, "connected", sseConnectedPayload{
			Topics:     allowedList,
			ServerTime: time.Now().UTC().Format(time.RFC3339),
		}); err != nil {
			return
		}
		s.serveSSELoop(c, flusher, sub)
	}
}

func (s *Server) initStreamSubscription(
	c *gin.Context,
	errorWriter *httpresponse.Writer,
) (http.Flusher, []realtime.Topic, *realtime.Subscriber, bool) {
	actor := auth.ActorFromContext(c)
	if actor == nil && !s.AuthRequired() && s.authSvc != nil {
		local := s.authSvc.SyntheticLocalAdmin()
		actor = &local
	}
	if actor == nil {
		c.Header("WWW-Authenticate", "Bearer")
		errorWriter.WriteError(c, http.StatusUnauthorized, "unauthorized", "authentication required")
		return nil, nil, nil, false
	}

	allowed, allowedList := allowedTopicsForActor(actor)
	if len(allowedList) == 0 {
		errorWriter.WriteError(c, http.StatusForbidden, "forbidden", "at least one streamable read capability required")
		return nil, nil, nil, false
	}
	if s.realtime == nil {
		errorWriter.WriteError(c, http.StatusServiceUnavailable, "stream_unavailable", "realtime stream broker unavailable")
		return nil, nil, nil, false
	}
	flusher, ok := c.Writer.(http.Flusher)
	if !ok {
		errorWriter.WriteError(c, http.StatusInternalServerError, "streaming_unsupported", "response writer does not support flushing")
		return nil, nil, nil, false
	}

	sub, err := s.realtime.Subscribe(allowed)
	if err != nil {
		if errors.Is(err, realtime.ErrCapacityExceeded) {
			errorWriter.WriteError(c, http.StatusServiceUnavailable, "stream_capacity_exceeded", "too many concurrent realtime stream connections")
			return nil, nil, nil, false
		}
		errorWriter.WriteError(c, http.StatusServiceUnavailable, "stream_unavailable", "realtime stream is shutting down")
		return nil, nil, nil, false
	}
	return flusher, allowedList, sub, true
}

func (s *Server) serveSSELoop(c *gin.Context, flusher http.Flusher, sub *realtime.Subscriber) {
	heartbeatInterval := s.streamHeartbeat
	if heartbeatInterval <= 0 {
		heartbeatInterval = 25 * time.Second
	}
	ticker := time.NewTicker(heartbeatInterval)
	defer ticker.Stop()

	reqCtx := c.Request.Context()
	for {
		select {
		case <-reqCtx.Done():
			return
		case topics, open := <-sub.Events():
			if !open {
				return
			}
			if err := writeSSEFrame(c.Writer, flusher, "invalidate", sseInvalidatePayload{
				Topics: topics,
				TS:     time.Now().UTC().Format(time.RFC3339),
			}); err != nil {
				return
			}
		case <-ticker.C:
			if err := writeSSEFrame(c.Writer, flusher, "heartbeat", sseHeartbeatPayload{
				TS: time.Now().UTC().Format(time.RFC3339),
			}); err != nil {
				return
			}
		}
	}
}
