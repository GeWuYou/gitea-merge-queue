package scheduler

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/forge"
)

// applyActivePushPolicy uniformly enforces on_active_push (eject, requeue_tail, reverify)
// and max_active_push_retries across serial, single-member, multi-member batch, and
// speculative trailing train slots. Returns the updated QueueItem and true if the item
// remains in the open queue (false if ejected).
func (e *Engine) applyActivePushPolicy(
	ctx context.Context,
	owner, repo string,
	eff domain.EffectivePolicy,
	item domain.QueueItem,
	pr forge.PullRequest,
	reverifyState domain.QueueState,
) (domain.QueueItem, bool) {
	item.HeadSHA = pr.HeadSHA
	now := e.now()
	switch eff.OnActivePush {
	case "eject":
		e.eject(ctx, owner, repo, eff, item, domain.EjectActivePush,
			fmt.Sprintf("New commit `%s` pushed while PR was active in merge queue.", shortSHA(pr.HeadSHA)), "")
		return item, false
	case "requeue_tail":
		item.AuthorPushCount++
		item.EnqueuedAt = now
		e.transitionLocalized(ctx, &item, domain.StateQueued, domain.QueueEventAuthorPushRequeued,
			"PR head changed; moved to the queue tail", "event_msg.author_push_requeued",
			map[string]string{"sha": shortSHA(pr.HeadSHA)})
		return item, true
	default: // "reverify"
		item.AuthorPushCount++
		if item.AuthorPushCount > eff.MaxActivePushRetries {
			item.EnqueuedAt = now
			e.transitionLocalized(ctx, &item, domain.StateQueued, domain.QueueEventAuthorPushLimitRequeued,
				fmt.Sprintf("Author pushed %d times while active (limit %d); moved to queue tail", item.AuthorPushCount, eff.MaxActivePushRetries),
				"event_msg.author_push_limit_requeued",
				map[string]string{"count": strconv.Itoa(item.AuthorPushCount), "limit": strconv.Itoa(eff.MaxActivePushRetries)})
			return item, true
		}
		e.transitionLocalized(ctx, &item, reverifyState, domain.QueueEventAuthorPushReverify,
			"PR head changed; validating the new SHA", "event_msg.author_push_reverify",
			map[string]string{
				"sha":   shortSHA(pr.HeadSHA),
				"count": strconv.Itoa(item.AuthorPushCount),
				"limit": strconv.Itoa(eff.MaxActivePushRetries),
			})
		return item, true
	}
}

func (e *Engine) handleActiveHeadAuthorPush(
	ctx context.Context,
	owner, repo string,
	eff domain.EffectivePolicy,
	item *domain.QueueItem,
	pr forge.PullRequest,
	baseBranch forge.Branch,
	now time.Time,
) bool {
	switch eff.OnActivePush {
	case "eject":
		e.eject(ctx, owner, repo, eff, *item, domain.EjectActivePush, fmt.Sprintf("New commit `%s` pushed while PR was active in merge queue.", shortSHA(pr.HeadSHA)), "")
		return false
	case "requeue_tail":
		item.HeadSHA = pr.HeadSHA
		item.EnqueuedAt = now
		e.transitionLocalized(ctx, item, domain.StateQueued, domain.QueueEventAuthorPushRequeued, "Author pushed new commit "+shortSHA(pr.HeadSHA)+"; moved to queue tail", "event_msg.author_push_requeued", map[string]string{"sha": shortSHA(pr.HeadSHA)})
		return false
	default: // "reverify"
		item.AuthorPushCount++
		item.HeadSHA = pr.HeadSHA
		if item.AuthorPushCount > eff.MaxActivePushRetries {
			item.EnqueuedAt = now
			e.transitionLocalized(ctx, item, domain.StateQueued, domain.QueueEventAuthorPushLimitRequeued,
				fmt.Sprintf("Author pushed %d times while active (limit %d); moved to queue tail", item.AuthorPushCount, eff.MaxActivePushRetries),
				"event_msg.author_push_limit_requeued", map[string]string{"count": strconv.Itoa(item.AuthorPushCount), "limit": strconv.Itoa(eff.MaxActivePushRetries)})
			return false
		}
		// If the author's new commit is behind the target base branch, sync it before running CI.
		if !eff.DryRun && baseBranch.CommitID != "" && (pr.MergeBase == "" || !strings.EqualFold(pr.MergeBase, baseBranch.CommitID)) {
			item.ConflictCheckCount = 0
			e.transitionLocalized(ctx, item, domain.StateUpdating, domain.QueueEventAuthorPushReverify,
				fmt.Sprintf("Detected new commit %s (%d/%d) behind %s; updating branch", shortSHA(pr.HeadSHA), item.AuthorPushCount, eff.MaxActivePushRetries, pr.BaseBranch),
				"event_msg.author_push_reverify", map[string]string{"sha": shortSHA(pr.HeadSHA), "count": strconv.Itoa(item.AuthorPushCount), "limit": strconv.Itoa(eff.MaxActivePushRetries)})
			e.stepUpdating(ctx, owner, repo, eff, *item, pr, baseBranch)
			return false
		}
		item.CIStartedAt = now
		item.StateEnteredAt = now
		item.UpdatedAt = now
		_ = e.store.UpdateQueueItem(ctx, *item)
		_ = e.store.AppendEvent(ctx, domain.AuditEvent{
			RepoFullName:  item.RepoFullName,
			PRNumber:      item.PRNumber,
			Kind:          string(domain.QueueEventAuthorPushReverify),
			FromState:     string(domain.StateWaitingCI),
			ToState:       string(domain.StateWaitingCI),
			HeadSHA:       pr.HeadSHA,
			Message:       fmt.Sprintf("Detected new commit %s (%d/%d); resetting CI wait", shortSHA(pr.HeadSHA), item.AuthorPushCount, eff.MaxActivePushRetries),
			MessageKey:    "event_msg.author_push_reverify",
			MessageParams: map[string]string{"sha": shortSHA(pr.HeadSHA), "count": strconv.Itoa(item.AuthorPushCount), "limit": strconv.Itoa(eff.MaxActivePushRetries)},
		})
		return true
	}
}
