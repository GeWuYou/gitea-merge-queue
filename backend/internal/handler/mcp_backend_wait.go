package handler

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/GeWuYou/mergerail/internal/api/generated"
	"github.com/GeWuYou/mergerail/internal/auth"
	"github.com/GeWuYou/mergerail/internal/railclient"
	"github.com/GeWuYou/mergerail/internal/realtime"
)

type inProcessWaitReader struct {
	b *mcpBackend
}

func (r inProcessWaitReader) GetRepoQueue(ctx context.Context, owner, repo string) (generated.RepoQueueView, error) {
	return r.b.GetRepoQueue(ctx, owner, repo)
}

func (r inProcessWaitReader) ListQueueHistory(ctx context.Context, repo, state string, limit, offset int) (generated.QueueHistoryResponse, error) {
	return r.b.ListQueueHistory(ctx, repo, state, limit, offset)
}

func (r inProcessWaitReader) QueueItemDiagnostics(ctx context.Context, owner, repo string, pr int, attemptID string) (generated.QueueItemDiagnostics, error) {
	var params generated.GetQueueItemDiagnosticsParams
	if id := strings.TrimSpace(attemptID); id != "" {
		params.AttemptID = &id
	}
	resp, err := r.b.srv.GetQueueItemDiagnostics(ctx, generated.GetQueueItemDiagnosticsRequestObject{
		Owner:  owner,
		Repo:   repo,
		Pr:     pr,
		Params: params,
	})
	if err != nil {
		return generated.QueueItemDiagnostics{}, formatMCPBackendErr(err)
	}
	switch typed := resp.(type) {
	case generated.GetQueueItemDiagnostics200JSONResponse:
		return generated.QueueItemDiagnostics(typed), nil
	case generated.GetQueueItemDiagnostics404JSONResponse:
		return generated.QueueItemDiagnostics{}, &railclient.APIError{
			StatusCode: http.StatusNotFound,
			Code:       typed.Code,
			Message:    typed.Message,
		}
	default:
		return generated.QueueItemDiagnostics{}, fmt.Errorf("unexpected response type %T", resp)
	}
}

func (b *mcpBackend) WaitPR(
	ctx context.Context,
	owner, repo string,
	pr int,
	opts railclient.WaitPROptions,
) (railclient.WaitPRResult, error) {
	if _, err := b.srv.authorize(ctx, auth.CapQueuesRead); err != nil {
		return railclient.WaitPRResult{}, formatMCPBackendErr(err)
	}
	return railclient.WaitPRWithSignals(ctx, inProcessWaitReader{b: b}, owner, repo, pr, opts, b.subscribeQueueWakeups)
}

func (b *mcpBackend) subscribeQueueWakeups(subCtx context.Context) (<-chan struct{}, func()) {
	if b.srv.realtime == nil {
		return nil, nil
	}
	sub, err := b.srv.realtime.Subscribe(map[realtime.Topic]bool{realtime.TopicQueues: true})
	if err != nil {
		return nil, nil
	}
	wakeups := make(chan struct{}, 1)
	// Trigger one post-subscribe re-check to close the race window between initial inspection and subscribe.
	wakeups <- struct{}{}
	done := make(chan struct{})
	go forwardBrokerQueueWakeups(subCtx, done, sub.Events(), wakeups)
	return wakeups, func() {
		close(done)
		b.srv.realtime.Unsubscribe(sub)
	}
}

func forwardBrokerQueueWakeups(ctx context.Context, done <-chan struct{}, events <-chan []realtime.Topic, wakeups chan<- struct{}) {
	defer close(wakeups)
	for {
		select {
		case <-ctx.Done():
			return
		case <-done:
			return
		case topics, open := <-events:
			if !open {
				return
			}
			if slices.Contains(topics, realtime.TopicQueues) {
				select {
				case wakeups <- struct{}{}:
				default:
				}
			}
		}
	}
}
