package railclient

import (
	"context"
	"errors"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/GeWuYou/mergerail/internal/api/generated"
)

const (
	// StateNotQueued indicates the PR has not been observed in the active queue or terminal history yet.
	StateNotQueued = "NOT_QUEUED"

	defaultWaitTimeout      = 30 * time.Minute
	defaultWaitPollFallback = 15 * time.Second
	waitHistorySearchLimit  = 100
	finalDiagGraceTimeout   = 2 * time.Second
)

// WaitPROptions configures WaitPR timeout, fallback polling cadence, and non-fatal stream error reporting.
type WaitPROptions struct {
	Timeout      time.Duration
	PollFallback time.Duration
	OnStreamErr  func(error)
}

func (o WaitPROptions) normalized() WaitPROptions {
	if o.Timeout <= 0 {
		o.Timeout = defaultWaitTimeout
	}
	if o.PollFallback <= 0 {
		o.PollFallback = defaultWaitPollFallback
	}
	return o
}

// WaitPRItem captures a unified snapshot of an active or terminal queue item for a waited PR.
type WaitPRItem struct {
	ID            string                   `json:"id,omitempty"`
	RepoFullName  string                   `json:"repo_full_name"`
	PRNumber      int                      `json:"pr_number"`
	BaseBranch    string                   `json:"base_branch,omitempty"`
	HeadBranch    string                   `json:"head_branch,omitempty"`
	HeadSHA       string                   `json:"head_sha,omitempty"`
	Title         string                   `json:"title,omitempty"`
	Author        string                   `json:"author,omitempty"`
	HTMLURL       string                   `json:"html_url,omitempty"`
	State         string                   `json:"state"`
	BatchID       string                   `json:"batch_id,omitempty"`
	MergedByQueue *bool                    `json:"merged_by_queue,omitempty"`
	EjectCategory *generated.EjectCategory `json:"eject_category,omitempty"`
	LastError     string                   `json:"last_error,omitempty"`
	LastCISummary string                   `json:"last_ci_summary,omitempty"`
	LastCIURL     string                   `json:"last_ci_url,omitempty"`
	EnqueuedAt    *time.Time               `json:"enqueued_at,omitempty"`
	PromotedAt    *time.Time               `json:"promoted_at,omitempty"`
	CIStartedAt   *time.Time               `json:"ci_started_at,omitempty"`
	CompletedAt   *time.Time               `json:"completed_at,omitempty"`
	LeadTimeSec   *int                     `json:"lead_time_sec,omitempty"`
	WaitTimeSec   *int                     `json:"wait_time_sec,omitempty"`
	CITimeSec     *int                     `json:"ci_time_sec,omitempty"`
}

// WaitPRResult is the structured outcome returned by WaitPR, CLI `queues wait --json`, and MCP `mq_wait_pr`.
type WaitPRResult struct {
	Terminal    bool                            `json:"terminal"`
	TimedOut    bool                            `json:"timed_out"`
	State       string                          `json:"state"`
	WaitedSec   float64                         `json:"waited_sec"`
	Item        *WaitPRItem                     `json:"item,omitempty"`
	Diagnostics *generated.QueueItemDiagnostics `json:"diagnostics,omitempty"`
}

// PRStateReader provides queue, history, and diagnostics reads used by WaitPRWithSignals.
type PRStateReader interface {
	GetRepoQueue(ctx context.Context, owner, repo string) (generated.RepoQueueView, error)
	ListQueueHistory(ctx context.Context, repo, state string, limit, offset int) (generated.QueueHistoryResponse, error)
	QueueItemDiagnostics(ctx context.Context, owner, repo string, pr int, attemptID string) (generated.QueueItemDiagnostics, error)
}

// IsTerminalQueueState reports whether state is a completed merge queue state (MERGED, EJECTED, or REMOVED).
func IsTerminalQueueState(state string) bool {
	switch strings.ToUpper(strings.TrimSpace(state)) {
	case string(generated.QueueStateMERGED), string(generated.QueueStateEJECTED), string(generated.QueueStateREMOVED):
		return true
	default:
		return false
	}
}

// WaitPR waits for a pull request to reach a terminal merge queue state using SSE invalidations with fallback polling.
func (c *Client) WaitPR(ctx context.Context, owner, repo string, pr int, opts WaitPROptions) (WaitPRResult, error) {
	cfg := opts.normalized()
	subscribe := func(subCtx context.Context) (<-chan struct{}, func()) {
		streamCtx, cancel := context.WithCancel(subCtx)
		events := c.SubscribeStream(streamCtx, StreamOptions{OnError: cfg.OnStreamErr})
		wakeups := make(chan struct{}, 1)
		go forwardQueueSSEWakeups(streamCtx, events, wakeups)
		return wakeups, cancel
	}
	return WaitPRWithSignals(ctx, c, owner, repo, pr, cfg, subscribe)
}

func forwardQueueSSEWakeups(ctx context.Context, events <-chan SSEEvent, wakeups chan<- struct{}) {
	defer close(wakeups)
	for {
		select {
		case <-ctx.Done():
			return
		case ev, ok := <-events:
			if !ok {
				return
			}
			if shouldRecheckOnSSE(ev) {
				select {
				case wakeups <- struct{}{}:
				default:
				}
			}
		}
	}
}

func shouldRecheckOnSSE(ev SSEEvent) bool {
	switch strings.ToLower(strings.TrimSpace(ev.Event)) {
	case "connected":
		return true
	case "invalidate":
		return ev.HasTopic("queues")
	default:
		return false
	}
}

type prObservation struct {
	state       string
	item        *WaitPRItem
	diagnostics *generated.QueueItemDiagnostics
}

// WaitPRWithSignals runs the shared PR wait state machine against any PRStateReader and wakeup subscription.
func WaitPRWithSignals(
	ctx context.Context,
	reader PRStateReader,
	owner, repo string,
	pr int,
	opts WaitPROptions,
	subscribe func(context.Context) (<-chan struct{}, func()),
) (WaitPRResult, error) {
	cfg := opts.normalized()
	startedAt := time.Now()
	trackedAttemptID := ""

	obs, err := inspectPRState(ctx, reader, owner, repo, pr, trackedAttemptID)
	if err != nil {
		return WaitPRResult{}, err
	}
	if obs.item != nil && obs.item.ID != "" {
		trackedAttemptID = obs.item.ID
	}
	if IsTerminalQueueState(obs.state) {
		return buildWaitResult(obs, false, startedAt), nil
	}

	var wakeups <-chan struct{}
	if subscribe != nil {
		var cleanup func()
		wakeups, cleanup = subscribe(ctx)
		if cleanup != nil {
			defer cleanup()
		}
	}

	timer := time.NewTimer(cfg.Timeout)
	defer timer.Stop()
	pollTicker := time.NewTicker(cfg.PollFallback)
	defer pollTicker.Stop()

	for {
		select {
		case <-ctx.Done():
			return WaitPRResult{}, ctx.Err()
		case <-timer.C:
			obs = enrichTimeoutDiagnostics(ctx, reader, owner, repo, pr, obs)
			return buildWaitResult(obs, true, startedAt), nil
		case _, ok := <-wakeups:
			if !ok {
				wakeups = nil
				continue
			}
		case <-pollTicker.C:
		}

		nextObs, err := inspectPRState(ctx, reader, owner, repo, pr, trackedAttemptID)
		if err != nil {
			return WaitPRResult{}, err
		}
		obs = nextObs
		if obs.item != nil && obs.item.ID != "" {
			trackedAttemptID = obs.item.ID
		}
		if IsTerminalQueueState(obs.state) {
			return buildWaitResult(obs, false, startedAt), nil
		}
	}
}

func inspectPRState(
	ctx context.Context,
	reader PRStateReader,
	owner, repo string,
	pr int,
	trackedAttemptID string,
) (prObservation, error) {
	queueView, err := reader.GetRepoQueue(ctx, owner, repo)
	if err != nil {
		return prObservation{}, err
	}
	if active := findActivePRItem(queueView, pr); active != nil {
		item := waitItemFromActive(*active)
		return prObservation{state: item.State, item: item}, nil
	}

	fullName := owner + "/" + repo
	hist, err := reader.ListQueueHistory(ctx, fullName, "", waitHistorySearchLimit, 0)
	if err != nil {
		return prObservation{}, err
	}
	if completed := findHistoryPRItem(hist.Items, pr, trackedAttemptID); completed != nil {
		item := waitItemFromHistory(*completed)
		diag, diagErr := fetchDiagnostics(ctx, reader, owner, repo, pr, completed.ID, true)
		if diagErr != nil {
			return prObservation{}, diagErr
		}
		return prObservation{state: item.State, item: item, diagnostics: diag}, nil
	}

	// Fallback to diagnostics lookup in case the PR completed beyond the top history window.
	diag, diagErr := fetchDiagnostics(ctx, reader, owner, repo, pr, trackedAttemptID, false)
	if diagErr != nil {
		return prObservation{}, diagErr
	}
	if diag != nil {
		item := waitItemFromDiagnostics(*diag)
		return prObservation{state: item.State, item: item, diagnostics: diag}, nil
	}
	return prObservation{state: StateNotQueued}, nil
}

func enrichTimeoutDiagnostics(
	ctx context.Context,
	reader PRStateReader,
	owner, repo string,
	pr int,
	obs prObservation,
) prObservation {
	if obs.diagnostics != nil || obs.state == StateNotQueued || ctx.Err() != nil {
		return obs
	}
	attemptID := ""
	if obs.item != nil {
		attemptID = obs.item.ID
	}
	diagCtx, cancel := context.WithTimeout(ctx, finalDiagGraceTimeout)
	defer cancel()
	if diag, err := fetchDiagnostics(diagCtx, reader, owner, repo, pr, attemptID, true); err == nil && diag != nil {
		obs.diagnostics = diag
	}
	return obs
}

func fetchDiagnostics(
	ctx context.Context,
	reader PRStateReader,
	owner, repo string,
	pr int,
	attemptID string,
	bestEffort bool,
) (*generated.QueueItemDiagnostics, error) {
	diag, err := reader.QueueItemDiagnostics(ctx, owner, repo, pr, attemptID)
	if err == nil {
		return &diag, nil
	}
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		if apiErr.StatusCode == http.StatusNotFound {
			return nil, nil
		}
		if apiErr.StatusCode == http.StatusUnauthorized || apiErr.StatusCode == http.StatusForbidden {
			return nil, err
		}
	}
	if bestEffort {
		return nil, nil
	}
	return nil, err
}

func buildWaitResult(obs prObservation, timedOut bool, startedAt time.Time) WaitPRResult {
	return WaitPRResult{
		Terminal:    IsTerminalQueueState(obs.state),
		TimedOut:    timedOut,
		State:       obs.state,
		WaitedSec:   roundWaitedSec(time.Since(startedAt)),
		Item:        obs.item,
		Diagnostics: obs.diagnostics,
	}
}

func findActivePRItem(view generated.RepoQueueView, pr int) *generated.QueueItem {
	if view.ActiveHead != nil && view.ActiveHead.PrNumber == pr {
		cp := *view.ActiveHead
		return &cp
	}
	for i := range view.Items {
		if view.Items[i].PrNumber == pr {
			cp := view.Items[i]
			return &cp
		}
	}
	return nil
}

func findHistoryPRItem(items []generated.QueueHistoryItem, pr int, trackedAttemptID string) *generated.QueueHistoryItem {
	var firstMatch *generated.QueueHistoryItem
	for i := range items {
		if items[i].PrNumber != pr {
			continue
		}
		if trackedAttemptID != "" && items[i].ID == trackedAttemptID {
			cp := items[i]
			return &cp
		}
		if firstMatch == nil {
			cp := items[i]
			firstMatch = &cp
		}
	}
	return firstMatch
}

func waitItemFromActive(it generated.QueueItem) *WaitPRItem {
	enqueued := it.EnqueuedAt
	return &WaitPRItem{
		ID:            it.ID,
		RepoFullName:  it.RepoFullName,
		PRNumber:      it.PrNumber,
		BaseBranch:    it.BaseBranch,
		HeadBranch:    it.HeadBranch,
		HeadSHA:       it.HeadSha,
		Title:         it.Title,
		Author:        derefString(it.Author),
		HTMLURL:       derefString(it.HTMLURL),
		State:         string(it.State),
		BatchID:       derefString(it.BatchID),
		EjectCategory: it.EjectCategory,
		LastError:     derefString(it.LastError),
		LastCISummary: derefString(it.LastCiSummary),
		LastCIURL:     derefString(it.LastCiURL),
		EnqueuedAt:    nonZeroTimePtr(enqueued),
		PromotedAt:    it.PromotedAt,
		CIStartedAt:   it.CiStartedAt,
	}
}

func waitItemFromHistory(it generated.QueueHistoryItem) *WaitPRItem {
	merged := it.MergedByQueue
	return &WaitPRItem{
		ID:            it.ID,
		RepoFullName:  it.RepoFullName,
		PRNumber:      it.PrNumber,
		BaseBranch:    it.BaseBranch,
		HeadBranch:    it.HeadBranch,
		HeadSHA:       it.HeadSha,
		Title:         it.Title,
		Author:        derefString(it.Author),
		HTMLURL:       derefString(it.HTMLURL),
		State:         string(it.State),
		BatchID:       derefString(it.BatchID),
		MergedByQueue: &merged,
		EjectCategory: it.EjectCategory,
		LastError:     derefString(it.LastError),
		LastCISummary: derefString(it.LastCiSummary),
		LastCIURL:     derefString(it.LastCiURL),
		EnqueuedAt:    nonZeroTimePtr(it.EnqueuedAt),
		PromotedAt:    it.PromotedAt,
		CIStartedAt:   it.CiStartedAt,
		CompletedAt:   nonZeroTimePtr(it.CompletedAt),
		LeadTimeSec:   it.LeadTimeSec,
		WaitTimeSec:   it.WaitTimeSec,
		CITimeSec:     it.CiTimeSec,
	}
}

func waitItemFromDiagnostics(d generated.QueueItemDiagnostics) *WaitPRItem {
	return &WaitPRItem{
		ID:           d.AttemptID,
		RepoFullName: d.RepoFullName,
		PRNumber:     d.PrNumber,
		HeadSHA:      derefString(d.HeadSha),
		State:        string(d.State),
	}
}

func derefString(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func nonZeroTimePtr(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	cp := t
	return &cp
}

func roundWaitedSec(d time.Duration) float64 {
	if d < 0 {
		return 0
	}
	return math.Round(d.Seconds()*100) / 100
}
