package scheduler

import (
	"context"

	"github.com/GeWuYou/mergerail/internal/auth"
	"github.com/GeWuYou/mergerail/internal/domain"
)

func (e *Engine) transitionLocalized(
	ctx context.Context,
	item *domain.QueueItem,
	next domain.QueueState,
	kind domain.QueueEventKind,
	msg, msgKey string,
	msgParams map[string]string,
) bool {
	prev := item.State
	now := e.now()
	item.State = next
	item.StateEnteredAt = now
	item.UpdatedAt = now
	if next.IsTerminal() {
		item.CompletedAt = now
		if next == domain.StateMerged {
			e.invalidateETACache(item.RepoFullName)
		}
	}
	if err := e.store.UpdateQueueItem(ctx, *item); err != nil {
		e.logger.Error("update queue item transition failed", "repo", item.RepoFullName, "pr", item.PRNumber, "next", next, "error", err)
		return false
	}
	_ = e.store.AppendEvent(ctx, domain.AuditEvent{
		RepoFullName:  item.RepoFullName,
		PRNumber:      item.PRNumber,
		Kind:          string(kind),
		FromState:     string(prev),
		ToState:       string(next),
		HeadSHA:       item.HeadSHA,
		Actor:         auth.ActorUsername(ctx),
		Message:       msg,
		MessageKey:    msgKey,
		MessageParams: domain.CloneMessageParams(msgParams),
		CreatedAt:     now,
	})
	if next.IsTerminal() && e.prStatuses != nil {
		if owner, repo, ok := splitRepoFullName(item.RepoFullName); ok {
			eff := e.policy.EffectiveLocal(owner, repo, item.BaseBranch)
			if e.prStatusEnabledForRepo(eff, item.RepoFullName) {
				e.prStatuses.submit(*item, nil, "", now, 0)
			}
		}
	}
	return true
}

func setItemLastError(item *domain.QueueItem, msg, key string, params map[string]string) {
	item.LastError = msg
	item.LastErrorKey = key
	item.LastErrorParams = domain.CloneMessageParams(params)
}

func clearItemLastError(item *domain.QueueItem) {
	item.LastError = ""
	item.LastErrorKey = ""
	item.LastErrorParams = nil
}

func setBatchLastError(batch *domain.QueueBatch, msg, key string, params map[string]string) {
	batch.LastError = msg
	batch.LastErrorKey = key
	batch.LastErrorParams = domain.CloneMessageParams(params)
}

func clearBatchLastError(batch *domain.QueueBatch) {
	batch.LastError = ""
	batch.LastErrorKey = ""
	batch.LastErrorParams = nil
}

func rawDetailParams(detail string) map[string]string {
	return map[string]string{"detail": detail}
}

func (e *Engine) ejectLocalized(
	ctx context.Context,
	owner, repo string,
	eff domain.EffectivePolicy,
	item domain.QueueItem,
	category domain.EjectCategory,
	reason, reasonKey string,
	reasonParams map[string]string,
	ciURL string,
) bool {
	setItemLastError(&item, reason, reasonKey, reasonParams)
	return e.ejectWithPreparedError(ctx, owner, repo, eff, item, category, reason, ciURL)
}

func (e *Engine) recordUnconfirmedMergeLocalized(
	ctx context.Context,
	item *domain.QueueItem,
	reason, key string,
	params map[string]string,
) {
	if item.LastError == reason && item.LastErrorKey == key {
		return
	}
	setItemLastError(item, reason, key, params)
	item.UpdatedAt = e.now()
	if err := e.store.UpdateQueueItem(ctx, *item); err != nil {
		e.logger.Warn("record unconfirmed merge failed", "repo", item.RepoFullName, "pr", item.PRNumber, "error", err)
	}
}
