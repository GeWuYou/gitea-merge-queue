package scheduler

import (
	"context"
	"encoding/hex"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/forge"
)

const (
	prStatusMarker   = "<!-- mergerail:pr-status:v1 -->"
	prStatusQueue    = 128
	prStatusCache    = 512
	prStatusAttempts = 3
	prStatusTimeout  = 10 * time.Second
	prStatusRetry    = 5 * time.Second
)

type prStatusKey struct {
	repo   string
	number int
}

type prStatusRequest struct {
	repo          string
	defaultBranch string
	number        int
	body          string
}

type prStatusDelivery struct {
	request         prStatusRequest
	commentID       int64
	confirmed       string
	createUncertain bool
	retries         int
	retryAt         time.Time
	touchedAt       time.Time
}

type prStatusPublisher struct {
	repos    map[string]struct{}
	comments forge.StatusComments
	wake     chan struct{}

	mu      sync.Mutex
	pending map[prStatusKey]prStatusRequest
	// Deliveries are owned by run so remote writes for one pull request cannot overlap.
	deliveries map[prStatusKey]*prStatusDelivery
}

func newPRStatusPublisher(comments forge.StatusComments, repos []string) *prStatusPublisher {
	selected := make(map[string]struct{}, len(repos))
	for _, repo := range repos {
		if trimmed := strings.ToLower(strings.TrimSpace(repo)); trimmed != "" {
			selected[trimmed] = struct{}{}
		}
	}
	return &prStatusPublisher{
		repos:      selected,
		comments:   comments,
		wake:       make(chan struct{}, 1),
		pending:    make(map[prStatusKey]prStatusRequest),
		deliveries: make(map[prStatusKey]*prStatusDelivery),
	}
}

// WithPRStatusRepos enables live PR status comments for the listed repositories when the forge supports them.
func (e *Engine) WithPRStatusRepos(repos []string) *Engine {
	comments, ok := e.forge.(forge.StatusComments)
	if !ok {
		return e
	}
	e.prStatuses = newPRStatusPublisher(comments, repos)
	return e
}

func (p *prStatusPublisher) includes(repo string) bool {
	if p == nil {
		return false
	}
	_, selected := p.repos[strings.ToLower(repo)]
	return selected
}

func (p *prStatusPublisher) enabledFor(eff domain.EffectivePolicy, repo string) bool {
	return livePRStatusPolicy(eff, repo) && (eff.PRStatusCommentEnabled || p.includes(repo))
}

func (e *Engine) prStatusEnabledForRepo(eff domain.EffectivePolicy, repo string) bool {
	return e.prStatuses != nil && e.prStatuses.enabledFor(eff, repo)
}

func livePRStatusPolicy(eff domain.EffectivePolicy, repo string) bool {
	return eff.Enabled && !eff.DryRun && !eff.Paused && eff.IsRepoAllowed(repo)
}

func (e *Engine) submitLivePRStatuses(ctx context.Context, repo, defaultBranch string, eff domain.EffectivePolicy) {
	items, err := e.store.ListOpenQueueItemsByRepo(ctx, repo)
	if err != nil || len(items) == 0 {
		return
	}
	batches, err := e.store.ListActiveBatchesByRepo(ctx, repo)
	if err != nil {
		return
	}
	byPR := make(map[int]*domain.QueueBatch)
	for i := range batches {
		for _, number := range batches[i].MemberPRs {
			byPR[number] = &batches[i]
		}
	}
	now := e.now()
	activeFreeze, _ := eff.ActiveFreezeWindow(now)
	positions := computeQueuePositions(items, batches)
	effectiveBatchSize := 1
	if eff.BatchEnabled && e.gitBuilder != nil {
		effectiveBatchSize = eff.EffectiveBatchMaxSize()
	}
	for _, item := range items {
		batch := byPR[item.PRNumber]
		if batch != nil && (batch.BaseBranch != item.BaseBranch || (batch.ID != item.BatchID && batch.CreatedAt.Before(item.EnqueuedAt))) {
			batch = nil
		}
		pos := positions[item.PRNumber]
		p50 := e.repoBranchP50CISec(ctx, repo, item.BaseBranch, now)
		eta, _ := estimateQueueETA(p50, pos.AheadCount, effectiveBatchSize)
		meta := prStatusMeta{
			QueuePosition: pos.Position,
			QueueTotal:    pos.Total,
			ActiveFreeze:  activeFreeze,
			EstimatedWait: eta,
		}
		e.prStatuses.submitWithMeta(item, batch, meta, defaultBranch, now, eff.ReconcileActiveSec)
	}
}

func (p *prStatusPublisher) submit(item domain.QueueItem, batch *domain.QueueBatch, defaultBranch string, now time.Time, reconcileSec int) {
	p.submitWithMeta(item, batch, prStatusMeta{}, defaultBranch, now, reconcileSec)
}

func (p *prStatusPublisher) submitWithMeta(
	item domain.QueueItem,
	batch *domain.QueueBatch,
	meta prStatusMeta,
	defaultBranch string,
	now time.Time,
	reconcileSec int,
) {
	if p == nil || item.PRNumber < 1 {
		return
	}
	body := renderPRStatusCard(item, batch, meta, now, reconcileSec)
	key := prStatusKey{repo: strings.ToLower(item.RepoFullName), number: item.PRNumber}
	p.mu.Lock()
	defer p.mu.Unlock()
	previous, exists := p.pending[key]
	if !exists && len(p.pending) >= prStatusQueue {
		return
	}
	if defaultBranch == "" {
		defaultBranch = previous.defaultBranch
	}
	p.pending[key] = prStatusRequest{repo: item.RepoFullName, number: item.PRNumber, defaultBranch: defaultBranch, body: body}
	select {
	case p.wake <- struct{}{}:
	default:
	}
}

func (p *prStatusPublisher) run(ctx context.Context, e *Engine) {
	tick := time.NewTicker(prStatusRetry)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-p.wake:
			p.mu.Lock()
			ready := p.pending
			p.pending = make(map[prStatusKey]prStatusRequest)
			p.mu.Unlock()
			for key, request := range ready {
				if ctx.Err() != nil {
					return
				}
				p.receive(ctx, e, key, request)
			}
		case now := <-tick.C:
			for _, delivery := range p.deliveries {
				if !delivery.retryAt.IsZero() && !now.Before(delivery.retryAt) {
					p.deliver(ctx, e, delivery)
				}
			}
		}
	}
}

func (p *prStatusPublisher) receive(ctx context.Context, e *Engine, key prStatusKey, request prStatusRequest) {
	delivery := p.deliveries[key]
	if delivery == nil {
		if len(p.deliveries) >= prStatusCache && !p.evictDelivery() {
			return
		}
		delivery = &prStatusDelivery{}
		p.deliveries[key] = delivery
	}
	delivery.touchedAt = time.Now()
	if request.body == delivery.request.body && (!delivery.retryAt.IsZero() || delivery.retries >= prStatusAttempts) {
		return
	}
	if request.body != delivery.request.body {
		delivery.retries = 0
		delivery.retryAt = time.Time{}
	}
	delivery.request = request
	if delivery.confirmed != request.body {
		p.deliver(ctx, e, delivery)
	}
}

func (p *prStatusPublisher) evictDelivery() bool {
	var oldest *prStatusDelivery
	var key prStatusKey
	for k, delivery := range p.deliveries {
		if delivery.createUncertain || !delivery.retryAt.IsZero() {
			continue
		}
		if oldest == nil || delivery.touchedAt.Before(oldest.touchedAt) {
			oldest, key = delivery, k
		}
	}
	if oldest == nil {
		return false
	}
	delete(p.deliveries, key)
	return true
}

func (p *prStatusPublisher) deliver(ctx context.Context, e *Engine, delivery *prStatusDelivery) {
	delivery.retryAt = time.Time{}
	if ctx.Err() != nil {
		return
	}
	request := delivery.request
	ctx, cancel := context.WithTimeout(ctx, prStatusTimeout)
	defer cancel()
	owner, repo, ok := splitRepoFullName(request.repo)
	if !ok {
		return
	}
	defaultBranch := request.defaultBranch
	if defaultBranch == "" {
		known, err := e.store.ListKnownRepos(ctx)
		if err != nil {
			p.retry(e, delivery)
			return
		}
		for _, entry := range known {
			if strings.EqualFold(entry.FullName, request.repo) {
				defaultBranch = entry.DefaultBranch
				break
			}
		}
	}
	if defaultBranch == "" || !p.enabledFor(e.policy.EffectiveLocal(owner, repo, defaultBranch), request.repo) {
		return
	}
	bot, ready := e.BotUser()
	if !ready || bot.ID < 1 {
		p.retry(e, delivery)
		return
	}
	err := p.syncComment(ctx, owner, repo, bot.ID, delivery)
	if err != nil {
		delivery.confirmed = ""
		p.retry(e, delivery)
		return
	}
	delivery.retries = 0
	delivery.confirmed = request.body
}

func (p *prStatusPublisher) retry(e *Engine, delivery *prStatusDelivery) {
	delivery.retries++
	if delivery.retries >= prStatusAttempts {
		e.logger.Warn("Forge PR status comment did not synchronize", "repo", delivery.request.repo, "pr", delivery.request.number)
		return
	}
	delivery.retryAt = time.Now().Add(prStatusRetry * time.Duration(delivery.retries))
}

func (p *prStatusPublisher) syncComment(ctx context.Context, owner, repo string, botID int64, delivery *prStatusDelivery) error {
	request := delivery.request
	if delivery.commentID > 0 && !delivery.createUncertain {
		err := p.comments.EditIssueComment(ctx, owner, repo, delivery.commentID, request.body)
		if err == nil {
			return nil
		}
		if !errors.Is(err, domain.ErrNotFound) {
			return err
		}
		delivery.commentID = 0
	}
	comments, err := p.comments.ListIssueComments(ctx, owner, repo, request.number)
	if err != nil {
		return err
	}
	for _, comment := range comments {
		firstLine, _, _ := strings.Cut(comment.Body, "\n")
		if comment.ID < 1 || comment.UserID != botID || firstLine != prStatusMarker {
			continue
		}
		delivery.commentID = comment.ID
		delivery.createUncertain = false
		if comment.Body == request.body {
			return nil
		}
		err = p.comments.EditIssueComment(ctx, owner, repo, comment.ID, request.body)
		if errors.Is(err, domain.ErrNotFound) {
			delivery.commentID = 0
		}
		return err
	}
	if delivery.createUncertain {
		return forge.ErrCommentCreateUnconfirmed
	}
	err = p.comments.CreateStatusComment(ctx, owner, repo, request.number, request.body)
	delivery.createUncertain = errors.Is(err, forge.ErrCommentCreateUnconfirmed)
	return err
}

func renderPRStatus(item domain.QueueItem, batch *domain.QueueBatch, now time.Time, reconcileSec int) string {
	return renderPRStatusCard(item, batch, prStatusMeta{}, now, reconcileSec)
}

func renderPRStatusText(item domain.QueueItem, batch *domain.QueueBatch, now time.Time, reconcileSec int) string {
	if !item.State.IsTerminal() && batch != nil && batch.State == domain.BatchBuilding {
		if batch.BatchHeadSHA != "" && batch.LastError != "" {
			return "Waiting for Forge to confirm the candidate"
		}
		return "Preparing a merge candidate"
	}
	switch item.State {
	case domain.StateWaitingDep:
		return "Waiting for dependencies"
	case domain.StateCheckingHead, domain.StateUpdating, domain.StateAutoResolve:
		return "Preparing checks"
	case domain.StateWaitingCI:
		return renderWaitingCIStatusText(item, batch, now, reconcileSec)
	case domain.StateMerging:
		if item.MergeAttemptMethod != "" || (batch != nil && batch.State == domain.BatchMerging && batch.LastError != "") {
			return "Waiting for Forge to confirm the merge"
		}
		return "Verifying the merge"
	case domain.StateMerged:
		return "Merged"
	case domain.StateEjected:
		return renderEjectedStatusText(item.EjectCategory)
	case domain.StateRemoved:
		return "Removed from the queue"
	default:
		return "Waiting in the queue"
	}
}

func renderWaitingCIStatusText(item domain.QueueItem, batch *domain.QueueBatch, now time.Time, reconcileSec int) string {
	obs, head, base, stage := item.CIObservation, item.HeadSHA, item.BaseSHA, item.StateEnteredAt
	if batch != nil {
		obs, head, base, stage = batch.CIObservation, batch.BatchHeadSHA, batch.BaseSHA, batch.StateEnteredAt
	}
	fresh := head != "" && strings.EqualFold(obs.HeadSHA, head) && strings.EqualFold(obs.BaseSHA, base) &&
		!obs.ObservedAt.IsZero() && !obs.ObservedAt.Before(stage) && !obs.ObservedAt.After(now) &&
		now.Sub(obs.ObservedAt) <= max(30*time.Second, 2*time.Duration(reconcileSec)*time.Second)
	if !fresh {
		return "Waiting for CI verification"
	}
	switch obs.Reason {
	case "checks_not_seen":
		return "Waiting for checks to appear"
	case "checks_running":
		return "Checks are queued or running"
	default:
		return "Waiting for CI verification"
	}
}

func renderEjectedStatusText(category domain.EjectCategory) string {
	switch category {
	case domain.EjectCIFailed:
		return "Ejected because CI failed"
	case domain.EjectCIMissing:
		return "Ejected because required checks did not appear"
	default:
		return "Ejected from the queue"
	}
}

func prStatusSHA(sha string) string {
	if len(sha) != 40 && len(sha) != 64 {
		return ""
	}
	if _, err := hex.DecodeString(sha); err != nil {
		return ""
	}
	return strings.ToLower(sha)
}
