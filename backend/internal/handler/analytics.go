package handler

import (
	"context"
	"sort"
	"strings"
	"time"

	"github.com/GeWuYou/mergerail/internal/api/generated"
	"github.com/GeWuYou/mergerail/internal/auth"
	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/metrics"
)

// GetAnalytics returns throughput, latency, trend, ejection, and webhook analytics for the requested window.
func (s *Server) GetAnalytics(ctx context.Context, request generated.GetAnalyticsRequestObject) (generated.GetAnalyticsResponseObject, error) {
	if _, err := s.authorize(ctx, auth.CapDashboardRead); err != nil {
		return nil, err
	}
	ctx = requestContext(ctx)
	window := "7d"
	if request.Params.Window != nil && strings.TrimSpace(string(*request.Params.Window)) != "" {
		window = strings.TrimSpace(string(*request.Params.Window))
	}
	repoFilter := ""
	if request.Params.Repo != nil {
		repoFilter = strings.TrimSpace(*request.Params.Repo)
	}
	tzOffsetMin := 0
	if request.Params.TzOffsetMin != nil {
		tzOffsetMin = *request.Params.TzOffsetMin
	}
	resp, err := s.computeAnalytics(ctx, window, repoFilter, tzOffsetMin)
	if err != nil {
		return nil, err
	}
	return generated.GetAnalytics200JSONResponse(resp), nil
}

func (s *Server) computeAnalytics(ctx context.Context, window, repoFilter string, tzOffsetMin int) (generated.AnalyticsResponse, error) {
	now := time.Now().UTC()
	tzOffsetMin = clampTZOffset(tzOffsetMin)
	window, since := resolveAnalyticsWindow(window, now)

	events, err := s.store.ListAnalyticsEvents(ctx, since, repoFilter)
	if err != nil {
		return generated.AnalyticsResponse{}, err
	}
	completed, err := s.store.ListCompletedItemsSince(ctx, since, repoFilter)
	if err != nil {
		return generated.AnalyticsResponse{}, err
	}
	openItems, err := s.store.ListOpenQueueItems(ctx)
	if err != nil {
		return generated.AnalyticsResponse{}, err
	}
	knownRepos, _ := s.store.ListKnownRepos(ctx)
	firstAt, _ := s.store.FirstEventTime(ctx)
	whStats, _ := s.store.GetWebhookStats(ctx, now.Add(-24*time.Hour))

	summary := buildAnalyticsSummary(events, completed)
	summary.OldestQueuedAgeSec = computeOldestQueuedAgePtr(openItems, repoFilter, now)
	s.populateBatchAnalytics(ctx, since, repoFilter, &summary)
	bucketUnit, trends := buildAnalyticsTrends(window, now, firstAt, tzOffsetMin, events)
	repoList, managedRepos, pausedRepos := s.buildRepoAnalytics(knownRepos, openItems, events, completed, repoFilter)
	ejectReasons := buildEjectionReasonStats(completed, events, summary.EjectedTotal)

	rt := s.engine.RuntimeSnapshot()
	return generated.AnalyticsResponse{
		Window:          window,
		Repo:            strPtrOrNil(repoFilter),
		BucketUnit:      generated.AnalyticsResponseBucketUnit(bucketUnit),
		GeneratedAt:     now,
		DataSince:       firstAt,
		Summary:         summary,
		Trends:          trends,
		Repos:           repoList,
		EjectionReasons: ejectReasons,
		Webhook: generated.WebhookTelemetry{
			Received24H:    whStats.Received,
			Accepted24H:    whStats.Accepted,
			Ignored24H:     whStats.Ignored,
			InvalidSig24H:  whStats.InvalidSig,
			Failed24H:      whStats.Failed,
			LastReceivedAt: whStats.LastReceivedAt,
			LastEvent:      strPtrOrNil(whStats.LastEvent),
			LastRepo:       strPtrOrNil(whStats.LastRepo),
			LastOutcome:    strPtrOrNil(whStats.LastOutcome),
		},
		Runtime: generated.EngineRuntimeStats{
			StartedAt:        rt.StartedAt,
			UptimeSec:        rt.UptimeSec,
			LastReconcileAt:  rt.LastReconcileAt,
			ManagedRepos:     managedRepos,
			PausedRepos:      pausedRepos,
			UnprotectedRepos: rt.UnprotectedRepos,
		},
	}, nil
}

func clampTZOffset(tzOffsetMin int) int {
	if tzOffsetMin < -720 {
		return -720
	}
	if tzOffsetMin > 840 {
		return 840
	}
	return tzOffsetMin
}

func resolveAnalyticsWindow(window string, now time.Time) (string, *time.Time) {
	switch window {
	case "24h":
		t := now.Add(-24 * time.Hour)
		return window, &t
	case "7d":
		t := now.Add(-7 * 24 * time.Hour)
		return window, &t
	case "30d":
		t := now.Add(-30 * 24 * time.Hour)
		return window, &t
	case "all":
		return window, nil
	default:
		t := now.Add(-7 * 24 * time.Hour)
		return "7d", &t
	}
}

func buildAnalyticsSummary(events []domain.AuditEvent, completed []domain.QueueItem) generated.AnalyticsSummary {
	var summary generated.AnalyticsSummary
	var trainsPromoted, supersededCancelled, queuedPRCancelled, candidateCancelled int
	for _, ev := range events {
		switch ev.Kind {
		case string(domain.QueueEventMerged), string(domain.QueueEventMergeReconciled):
			summary.MergedByQueue++
		case string(domain.QueueEventMergedExternally):
			summary.MergedExternally++
		case string(domain.QueueEventEjected):
			summary.EjectedTotal++
		case string(domain.QueueEventRemoved):
			summary.RemovedTotal++
		case string(domain.QueueEventEnqueued):
			summary.EnqueuedTotal++
		case string(domain.QueueEventBranchUpdated):
			summary.BranchUpdates++
		case string(domain.QueueEventTrainPromoted):
			trainsPromoted++
		case string(domain.QueueEventSupersededMainCICancelled):
			supersededCancelled++
			summary.CancelledMainCi++
		case string(domain.QueueEventQueuedPRCICancelled):
			queuedPRCancelled++
			summary.CancelledMainCi++
		case string(domain.QueueEventCandidateCICancelled):
			candidateCancelled++
			summary.CancelledMainCi++
		}
	}
	summary.SpeculativeTrainsPromoted = intPtr(trainsPromoted)
	summary.CancelledSupersededMainCi = intPtr(supersededCancelled)
	summary.CancelledQueuedPrCi = intPtr(queuedPRCancelled)
	summary.CancelledCandidateCi = intPtr(candidateCancelled)
	summary.AutomatedActions = summary.MergedByQueue + summary.BranchUpdates + summary.EjectedTotal + summary.CancelledMainCi
	if denom := summary.MergedByQueue + summary.EjectedTotal; denom > 0 {
		v := round1Float32(float64(summary.MergedByQueue) * 100.0 / float64(denom))
		summary.MergeSuccessRate = &v
	}
	if denom := summary.MergedByQueue + summary.MergedExternally; denom > 0 {
		v := round1Float32(float64(summary.MergedByQueue) * 100.0 / float64(denom))
		summary.AutomationRate = &v
	}
	populateLatencySummary(&summary, completed)
	return summary
}

func populateLatencySummary(summary *generated.AnalyticsSummary, completed []domain.QueueItem) {
	var leadVals, waitVals, ciVals []int
	for _, it := range completed {
		if it.State != domain.StateMerged || !it.MergedByQueue {
			continue
		}
		if sec := it.LeadTimeSec(); sec != nil {
			leadVals = append(leadVals, *sec)
		}
		if sec := it.WaitTimeSec(); sec != nil {
			waitVals = append(waitVals, *sec)
		}
		if sec := it.CITimeSec(); sec != nil {
			ciVals = append(ciVals, *sec)
		}
	}
	summary.LeadTimeSamples = len(leadVals)
	if len(leadVals) > 0 {
		summary.AvgLeadTimeSec = avgIntPtr(leadVals)
		summary.P50LeadTimeSec = intPtr(metrics.P50(leadVals))
		summary.P95LeadTimeSec = intPtr(metrics.P95(leadVals))
	}
	if len(waitVals) > 0 {
		summary.AvgWaitTimeSec = avgIntPtr(waitVals)
		summary.P50WaitTimeSec = intPtr(metrics.P50(waitVals))
		summary.P95WaitTimeSec = intPtr(metrics.P95(waitVals))
	}
	if len(ciVals) > 0 {
		summary.AvgCiTimeSec = avgIntPtr(ciVals)
		summary.P50CiTimeSec = intPtr(metrics.P50(ciVals))
		summary.P95CiTimeSec = intPtr(metrics.P95(ciVals))
	}
}

type repoAgg struct {
	fullName         string
	poolName         string
	enrollmentMode   string
	paused           bool
	dryRun           bool
	activeCount      int
	queuedCount      int
	mergedByQueue    int
	mergedExternally int
	ejected          int
	branchUpdates    int
	cancelledMainCI  int
	leadTimes        []int
}

func (s *Server) buildRepoAnalytics(
	knownRepos []domain.KnownRepo,
	openItems []domain.QueueItem,
	events []domain.AuditEvent,
	completed []domain.QueueItem,
	repoFilter string,
) ([]generated.RepoAnalytics, int, int) {
	gp := s.policy.Global()
	repoMap := make(map[string]*repoAgg)
	knownDefaultBranch := make(map[string]string, len(knownRepos))
	managedRepos := 0
	pausedRepos := 0

	ensureRepo := func(fullName string) *repoAgg {
		key := strings.ToLower(fullName)
		if agg, ok := repoMap[key]; ok {
			return agg
		}
		owner, repo := splitRepoPair(fullName)
		defBranch := knownDefaultBranch[key]
		if defBranch == "" {
			defBranch = "main"
		}
		eff := s.policy.EffectiveLocal(owner, repo, defBranch)
		agg := &repoAgg{
			fullName:       fullName,
			poolName:       eff.PoolName,
			enrollmentMode: eff.EffectiveEnrollmentMode(),
			paused:         eff.Paused,
			dryRun:         eff.DryRun,
		}
		repoMap[key] = agg
		return agg
	}

	for _, kr := range knownRepos {
		knownDefaultBranch[strings.ToLower(kr.FullName)] = kr.DefaultBranch
		if !gp.IsRepoAllowed(kr.FullName) {
			continue
		}
		managedRepos++
		owner, repo := splitRepoPair(kr.FullName)
		if s.policy.EffectiveLocal(owner, repo, kr.DefaultBranch).Paused {
			pausedRepos++
		}
		if repoFilter == "" || strings.EqualFold(repoFilter, kr.FullName) {
			ensureRepo(kr.FullName)
		}
	}
	accumulateRepoOpenItems(openItems, repoFilter, ensureRepo)
	accumulateRepoEvents(events, ensureRepo)
	accumulateRepoLeadTimes(completed, ensureRepo)
	return finalizeRepoAnalyticsList(repoMap), managedRepos, pausedRepos
}

func accumulateRepoOpenItems(openItems []domain.QueueItem, repoFilter string, ensureRepo func(string) *repoAgg) {
	for _, it := range openItems {
		if repoFilter != "" && !strings.EqualFold(repoFilter, it.RepoFullName) {
			continue
		}
		agg := ensureRepo(it.RepoFullName)
		if it.State.IsActive() {
			agg.activeCount++
		} else {
			agg.queuedCount++
		}
	}
}

func accumulateRepoEvents(events []domain.AuditEvent, ensureRepo func(string) *repoAgg) {
	for _, ev := range events {
		if ev.RepoFullName == "" {
			continue
		}
		agg := ensureRepo(ev.RepoFullName)
		switch ev.Kind {
		case string(domain.QueueEventMerged), string(domain.QueueEventMergeReconciled):
			agg.mergedByQueue++
		case string(domain.QueueEventMergedExternally):
			agg.mergedExternally++
		case string(domain.QueueEventEjected):
			agg.ejected++
		case string(domain.QueueEventBranchUpdated):
			agg.branchUpdates++
		case string(domain.QueueEventSupersededMainCICancelled), string(domain.QueueEventQueuedPRCICancelled), string(domain.QueueEventCandidateCICancelled):
			agg.cancelledMainCI++
		}
	}
}

func accumulateRepoLeadTimes(completed []domain.QueueItem, ensureRepo func(string) *repoAgg) {
	for _, it := range completed {
		if it.State != domain.StateMerged || !it.MergedByQueue {
			continue
		}
		if sec := it.LeadTimeSec(); sec != nil {
			agg := ensureRepo(it.RepoFullName)
			agg.leadTimes = append(agg.leadTimes, *sec)
		}
	}
}

func finalizeRepoAnalyticsList(repoMap map[string]*repoAgg) []generated.RepoAnalytics {
	repoList := make([]generated.RepoAnalytics, 0, len(repoMap))
	for _, agg := range repoMap {
		item := generated.RepoAnalytics{
			RepoFullName:     agg.fullName,
			PoolName:         agg.poolName,
			EnrollmentMode:   generated.EnrollmentMode(agg.enrollmentMode),
			Paused:           agg.paused,
			DryRun:           agg.dryRun,
			ActiveCount:      agg.activeCount,
			QueuedCount:      agg.queuedCount,
			MergedByQueue:    agg.mergedByQueue,
			MergedExternally: agg.mergedExternally,
			Ejected:          agg.ejected,
			BranchUpdates:    agg.branchUpdates,
			CancelledMainCi:  agg.cancelledMainCI,
		}
		if denom := agg.mergedByQueue + agg.ejected; denom > 0 {
			v := round1Float32(float64(agg.mergedByQueue) * 100.0 / float64(denom))
			item.SuccessRate = &v
		}
		if len(agg.leadTimes) > 0 {
			item.AvgLeadTimeSec = avgIntPtr(agg.leadTimes)
		}
		item.HealthScore = computeRepoHealthScore(agg, item.SuccessRate, item.AvgLeadTimeSec)
		repoList = append(repoList, item)
	}
	sort.Slice(repoList, func(i, j int) bool {
		scoreI := repoList[i].MergedByQueue + repoList[i].BranchUpdates + repoList[i].Ejected + repoList[i].ActiveCount + repoList[i].QueuedCount
		scoreJ := repoList[j].MergedByQueue + repoList[j].BranchUpdates + repoList[j].Ejected + repoList[j].ActiveCount + repoList[j].QueuedCount
		if scoreI != scoreJ {
			return scoreI > scoreJ
		}
		return repoList[i].RepoFullName < repoList[j].RepoFullName
	})
	return repoList
}

func buildEjectionReasonStats(
	completed []domain.QueueItem,
	events []domain.AuditEvent,
	ejectedTotal int,
) []generated.EjectionReasonStat {
	ejectCounts := make(map[domain.EjectCategory]int)
	completedEjected := 0
	for _, it := range completed {
		if it.State != domain.StateEjected {
			continue
		}
		completedEjected++
		cat := it.EjectCategory
		if cat == "" {
			cat = domain.ClassifyEjectReason(it.LastError)
		}
		ejectCounts[cat]++
	}
	if completedEjected == 0 && ejectedTotal > 0 {
		for _, ev := range events {
			if ev.Kind == "ejected" {
				ejectCounts[domain.ClassifyEjectReason(ev.Message)]++
				completedEjected++
			}
		}
	}
	ejectReasons := make([]generated.EjectionReasonStat, 0, len(ejectCounts))
	for cat, cnt := range ejectCounts {
		pct := float32(0)
		if completedEjected > 0 {
			pct = round1Float32(float64(cnt) * 100.0 / float64(completedEjected))
		}
		ejectReasons = append(ejectReasons, generated.EjectionReasonStat{
			Category:   generated.EjectCategory(cat),
			Count:      cnt,
			Percentage: pct,
		})
	}
	sort.Slice(ejectReasons, func(i, j int) bool {
		if ejectReasons[i].Count != ejectReasons[j].Count {
			return ejectReasons[i].Count > ejectReasons[j].Count
		}
		return ejectReasons[i].Category < ejectReasons[j].Category
	})
	return ejectReasons
}
