package scheduler

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/forge"
	"github.com/GeWuYou/mergerail/internal/resolver"
)

const (
	maxAutoResolveAttempts = 1
	autoResolveTimeout     = 90 * time.Second
)

type autoResolveTracker struct {
	mu     sync.Mutex
	active map[string]struct{}
}

func newAutoResolveTracker() *autoResolveTracker {
	return &autoResolveTracker{active: make(map[string]struct{})}
}

func (t *autoResolveTracker) tryAcquire(itemID string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if _, exists := t.active[itemID]; exists {
		return false
	}
	t.active[itemID] = struct{}{}
	return true
}

func (t *autoResolveTracker) release(itemID string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.active, itemID)
}

func (t *autoResolveTracker) isActive(itemID string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	_, exists := t.active[itemID]
	return exists
}

func (e *Engine) ensureAutoResolveTracker() *autoResolveTracker {
	if e.autoResolve == nil {
		e.autoResolve = newAutoResolveTracker()
	}
	return e.autoResolve
}

func isNoopResolver(r resolver.ConflictResolver) bool {
	if r == nil {
		return true
	}
	if _, ok := r.(resolver.NoopResolver); ok {
		return true
	}
	if _, ok := r.(*resolver.NoopResolver); ok {
		return true
	}
	return strings.EqualFold(strings.TrimSpace(r.Name()), "noop")
}

func (e *Engine) canAttemptAutoResolve(ctx context.Context, item domain.QueueItem, req resolver.Request) bool {
	if isNoopResolver(e.resolver) {
		return false
	}
	if item.AutoResolveCount >= maxAutoResolveAttempts {
		return false
	}
	ok, _ := e.resolver.CanResolve(ctx, req)
	return ok
}

func (e *Engine) handleConflict(
	ctx context.Context,
	owner, repo string,
	eff domain.EffectivePolicy,
	item domain.QueueItem,
	pr forge.PullRequest,
	baseBranch forge.Branch,
	reason string,
) {
	req := resolver.Request{
		RepoFullName: item.RepoFullName,
		PRNumber:     item.PRNumber,
		BaseBranch:   pr.BaseBranch,
		HeadBranch:   pr.HeadBranch,
		BaseSHA:      baseBranch.CommitID,
		HeadSHA:      pr.HeadSHA,
	}
	if e.canAttemptAutoResolve(ctx, item, req) {
		item.AutoResolveCount++
		item.BaseSHA = baseBranch.CommitID
		item.HeadSHA = pr.HeadSHA
		item.ConflictCheckCount = 0
		if !e.transitionLocalized(
			ctx,
			&item,
			domain.StateAutoResolve,
			domain.QueueEventConflictAutoResolve,
			"Attempting automated conflict resolution via "+e.resolver.Name(),
			"event_msg.conflict_auto_resolve",
			map[string]string{"resolver": e.resolver.Name()},
		) {
			return
		}
		e.launchAutoResolveWorker(owner, repo, item, req)
		return
	}
	e.eject(ctx, owner, repo, eff, item, domain.EjectConflict,
		fmt.Sprintf("Merge conflict against `%s`: %s. Please resolve conflicts locally (`git merge origin/%s`).", pr.BaseBranch, reason, pr.BaseBranch),
		"")
}

func (e *Engine) stepAutoResolve(
	ctx context.Context,
	owner, repo string,
	eff domain.EffectivePolicy,
	item domain.QueueItem,
	pr forge.PullRequest,
	baseBranch forge.Branch,
) {
	if e.ensureAutoResolveTracker().isActive(item.ID) {
		return
	}
	if isNoopResolver(e.resolver) {
		e.eject(ctx, owner, repo, eff, item, domain.EjectConflict, "Conflict resolver unavailable", "")
		return
	}
	if item.AutoResolveCount >= maxAutoResolveAttempts {
		e.eject(ctx, owner, repo, eff, item, domain.EjectConflict,
			fmt.Sprintf("Automated conflict resolution did not complete for `%s`; please resolve conflicts locally (`git merge origin/%s`).", pr.BaseBranch, pr.BaseBranch),
			"")
		return
	}
	req := resolver.Request{
		RepoFullName: item.RepoFullName,
		PRNumber:     item.PRNumber,
		BaseBranch:   pr.BaseBranch,
		HeadBranch:   pr.HeadBranch,
		BaseSHA:      baseBranch.CommitID,
		HeadSHA:      pr.HeadSHA,
	}
	if ok, reason := e.resolver.CanResolve(ctx, req); !ok {
		e.eject(ctx, owner, repo, eff, item, domain.EjectConflict,
			fmt.Sprintf("Automated conflict resolution skipped: %s", reason), "")
		return
	}
	item.AutoResolveCount++
	item.BaseSHA = baseBranch.CommitID
	item.HeadSHA = pr.HeadSHA
	item.UpdatedAt = e.now()
	if err := e.store.UpdateQueueItem(ctx, item); err != nil {
		e.logger.Warn("persist auto-resolve attempt count failed", "repo", item.RepoFullName, "pr", item.PRNumber, "error", err)
		return
	}
	e.launchAutoResolveWorker(owner, repo, item, req)
}

func (e *Engine) launchAutoResolveWorker(owner, repo string, item domain.QueueItem, req resolver.Request) {
	tracker := e.ensureAutoResolveTracker()
	if !tracker.tryAcquire(item.ID) {
		return
	}
	started := e.startBg(func() {
		baseCtx := e.baseCtx
		if baseCtx == nil {
			baseCtx = context.Background()
		}
		runCtx, cancel := context.WithTimeout(baseCtx, autoResolveTimeout)
		defer cancel()

		res, err := e.resolver.Resolve(runCtx, req)
		e.completeAutoResolve(owner, repo, item, req, res, err)
	})
	if !started {
		tracker.release(item.ID)
	}
}

func (e *Engine) completeAutoResolve(
	owner, repo string,
	item domain.QueueItem,
	req resolver.Request,
	res resolver.Result,
	resolveErr error,
) {
	fullName := owner + "/" + repo
	mu := e.repoMutex(fullName)
	mu.Lock()
	defer mu.Unlock()
	defer e.ensureAutoResolveTracker().release(item.ID)

	baseCtx := e.baseCtx
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	storeCtx, cancel := context.WithTimeout(baseCtx, 30*time.Second)
	defer cancel()

	current, err := e.store.GetOpenQueueItem(storeCtx, fullName, item.PRNumber)
	if err != nil {
		e.logger.Warn("reload item after auto-resolve failed", "repo", fullName, "pr", item.PRNumber, "error", err)
		return
	}
	if current == nil || current.ID != item.ID || current.State != domain.StateAutoResolve {
		return
	}

	eff := e.policy.Effective(storeCtx, owner, repo, current.BaseBranch)
	newHead := strings.TrimSpace(res.NewHead)
	if resolveErr == nil && res.Resolved && newHead != "" {
		current.HeadSHA = newHead
		current.BotUpdatedSHA = newHead
		current.BaseSHA = req.BaseSHA
		current.ConflictCheckCount = 0
		current.CIStartedAt = e.now()
		clearItemLastError(current)
		msg := fmt.Sprintf("Automated conflict resolution pushed %s; waiting for CI", shortSHA(newHead))
		if summary := strings.TrimSpace(res.Summary); summary != "" {
			msg = fmt.Sprintf("Automated conflict resolution pushed %s (%s); waiting for CI", shortSHA(newHead), summary)
		}
		if e.transition(storeCtx, current, domain.StateWaitingCI, domain.QueueEventConflictResolved, msg) {
			e.NotifyRepo(owner, repo)
		}
		return
	}

	reason := formatAutoResolveFailureReason(res, resolveErr)
	e.eject(storeCtx, owner, repo, eff, *current, domain.EjectConflict, reason, current.LastCIURL)
}

func formatAutoResolveFailureReason(res resolver.Result, err error) string {
	switch {
	case err != nil:
		return fmt.Sprintf("Automated conflict resolution failed: %v", err)
	case strings.TrimSpace(res.Summary) != "":
		return fmt.Sprintf("Automated conflict resolution could not resolve conflict: %s", strings.TrimSpace(res.Summary))
	case strings.TrimSpace(res.SkippedBy) != "":
		return fmt.Sprintf("Automated conflict resolution skipped (%s)", strings.TrimSpace(res.SkippedBy))
	default:
		return "Automated conflict resolution could not resolve conflict"
	}
}
