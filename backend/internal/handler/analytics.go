package handler

import (
	"context"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/GeWuYou/mergerail/internal/api/generated"
	"github.com/GeWuYou/mergerail/internal/auth"
	"github.com/GeWuYou/mergerail/internal/domain"
)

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
	if tzOffsetMin < -720 {
		tzOffsetMin = -720
	}
	if tzOffsetMin > 840 {
		tzOffsetMin = 840
	}

	var since *time.Time
	switch window {
	case "24h":
		t := now.Add(-24 * time.Hour)
		since = &t
	case "7d":
		t := now.Add(-7 * 24 * time.Hour)
		since = &t
	case "30d":
		t := now.Add(-30 * 24 * time.Hour)
		since = &t
	case "all":
		since = nil
	default:
		window = "7d"
		t := now.Add(-7 * 24 * time.Hour)
		since = &t
	}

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

	// 1. Summary event counts
	var summary generated.AnalyticsSummary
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
		case string(domain.QueueEventSupersededMainCICancelled), string(domain.QueueEventQueuedPRCICancelled), string(domain.QueueEventCandidateCICancelled):
			summary.CancelledMainCi++
		}
	}
	summary.AutomatedActions = summary.MergedByQueue + summary.BranchUpdates + summary.EjectedTotal + summary.CancelledMainCi
	if denom := summary.MergedByQueue + summary.EjectedTotal; denom > 0 {
		v := round1Float32(float64(summary.MergedByQueue) * 100.0 / float64(denom))
		summary.MergeSuccessRate = &v
	}
	if denom := summary.MergedByQueue + summary.MergedExternally; denom > 0 {
		v := round1Float32(float64(summary.MergedByQueue) * 100.0 / float64(denom))
		summary.AutomationRate = &v
	}

	// 2. Latency metrics (lead / wait / CI) over completed queue-merged items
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
		summary.P50LeadTimeSec = p50IntPtr(leadVals)
	}
	if len(waitVals) > 0 {
		summary.AvgWaitTimeSec = avgIntPtr(waitVals)
	}
	if len(ciVals) > 0 {
		summary.AvgCiTimeSec = avgIntPtr(ciVals)
	}
	s.populateBatchAnalytics(ctx, since, repoFilter, &summary)
	// 3. Time-series buckets aligned to client timezone offset
	bucketUnit, trends := buildAnalyticsTrends(window, now, firstAt, tzOffsetMin, events)

	// 4. Per-repository breakdown (zero Gitea HTTP calls via EffectiveLocal)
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
	for _, it := range completed {
		if it.State == domain.StateMerged && it.MergedByQueue {
			if sec := it.LeadTimeSec(); sec != nil {
				agg := ensureRepo(it.RepoFullName)
				agg.leadTimes = append(agg.leadTimes, *sec)
			}
		}
	}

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

	// 5. Ejection root-cause breakdown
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
	if completedEjected == 0 && summary.EjectedTotal > 0 {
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

	// 6. Webhook & runtime pulse
	rt := s.engine.RuntimeSnapshot()
	whDTO := generated.WebhookTelemetry{
		Received24H:    whStats.Received,
		Accepted24H:    whStats.Accepted,
		Ignored24H:     whStats.Ignored,
		InvalidSig24H:  whStats.InvalidSig,
		Failed24H:      whStats.Failed,
		LastReceivedAt: whStats.LastReceivedAt,
		LastEvent:      strPtrOrNil(whStats.LastEvent),
		LastRepo:       strPtrOrNil(whStats.LastRepo),
		LastOutcome:    strPtrOrNil(whStats.LastOutcome),
	}
	rtDTO := generated.EngineRuntimeStats{
		StartedAt:        rt.StartedAt,
		UptimeSec:        rt.UptimeSec,
		LastReconcileAt:  rt.LastReconcileAt,
		ManagedRepos:     managedRepos,
		PausedRepos:      pausedRepos,
		UnprotectedRepos: rt.UnprotectedRepos,
	}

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
		Webhook:         whDTO,
		Runtime:         rtDTO,
	}, nil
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

func buildAnalyticsTrends(
	window string,
	nowUTC time.Time,
	firstAt *time.Time,
	tzOffsetMin int,
	events []domain.AuditEvent,
) (string, []generated.AnalyticsTrendPoint) {
	loc := time.FixedZone("client", tzOffsetMin*60)
	nowLocal := nowUTC.In(loc)

	var unit string
	var starts []time.Time
	switch window {
	case "24h":
		unit = "hour"
		endHour := time.Date(nowLocal.Year(), nowLocal.Month(), nowLocal.Day(), nowLocal.Hour(), 0, 0, 0, loc)
		starts = make([]time.Time, 24)
		for i := range 24 {
			starts[i] = endHour.Add(time.Duration(i-23) * time.Hour)
		}
	case "7d":
		unit = "day"
		today := time.Date(nowLocal.Year(), nowLocal.Month(), nowLocal.Day(), 0, 0, 0, 0, loc)
		starts = make([]time.Time, 7)
		for i := range 7 {
			starts[i] = today.AddDate(0, 0, i-6)
		}
	case "30d":
		unit = "day"
		today := time.Date(nowLocal.Year(), nowLocal.Month(), nowLocal.Day(), 0, 0, 0, 0, loc)
		starts = make([]time.Time, 30)
		for i := range 30 {
			starts[i] = today.AddDate(0, 0, i-29)
		}
	default: // "all"
		today := time.Date(nowLocal.Year(), nowLocal.Month(), nowLocal.Day(), 0, 0, 0, 0, loc)
		startDay := today.AddDate(0, 0, -29)
		if firstAt != nil && !firstAt.IsZero() {
			fl := firstAt.In(loc)
			fd := time.Date(fl.Year(), fl.Month(), fl.Day(), 0, 0, 0, 0, loc)
			if fd.Before(startDay) {
				startDay = fd
			}
		}
		days := int(today.Sub(startDay)/(24*time.Hour)) + 1
		if days <= 90 {
			unit = "day"
			starts = make([]time.Time, days)
			for i := range days {
				starts[i] = startDay.AddDate(0, 0, i)
			}
		} else {
			unit = "week"
			// Align startDay to Monday.
			wd := (int(startDay.Weekday()) + 6) % 7
			weekStart := startDay.AddDate(0, 0, -wd)
			for !weekStart.After(today) {
				starts = append(starts, weekStart)
				weekStart = weekStart.AddDate(0, 0, 7)
			}
		}
	}

	points := make([]generated.AnalyticsTrendPoint, len(starts))
	bucketIndex := make(map[int64]int, len(starts))
	for i, st := range starts {
		lbl := st.Format("01-02")
		if unit == "hour" {
			if st.Hour() == 0 || i == 0 {
				lbl = st.Format("01-02 15:00")
			} else {
				lbl = st.Format("15:00")
			}
		}
		points[i] = generated.AnalyticsTrendPoint{
			BucketStart: st.UTC(),
			Label:       lbl,
		}
		bucketIndex[st.Unix()] = i
	}

	for _, ev := range events {
		tl := ev.CreatedAt.In(loc)
		var key time.Time
		switch unit {
		case "hour":
			key = time.Date(tl.Year(), tl.Month(), tl.Day(), tl.Hour(), 0, 0, 0, loc)
		case "day":
			key = time.Date(tl.Year(), tl.Month(), tl.Day(), 0, 0, 0, 0, loc)
		case "week":
			d := time.Date(tl.Year(), tl.Month(), tl.Day(), 0, 0, 0, 0, loc)
			wd := (int(d.Weekday()) + 6) % 7
			key = d.AddDate(0, 0, -wd)
		}
		idx, ok := bucketIndex[key.Unix()]
		if !ok {
			continue
		}
		switch ev.Kind {
		case string(domain.QueueEventMerged), string(domain.QueueEventMergeReconciled):
			points[idx].Merged++
		case string(domain.QueueEventMergedExternally):
			points[idx].MergedExternally++
		case string(domain.QueueEventEjected):
			points[idx].Ejected++
		case string(domain.QueueEventBranchUpdated):
			points[idx].BranchUpdates++
		case string(domain.QueueEventSupersededMainCICancelled), string(domain.QueueEventQueuedPRCICancelled), string(domain.QueueEventCandidateCICancelled):
			points[idx].CancelledMainCi++
		case string(domain.QueueEventEnqueued):
			points[idx].Enqueued++
		}
	}
	return unit, points
}

func splitRepoPair(full string) (string, string) {
	if parts := strings.SplitN(strings.TrimSpace(full), "/", 2); len(parts) == 2 {
		return parts[0], parts[1]
	}
	return strings.TrimSpace(full), ""
}

func round1Float32(v float64) float32 {
	return float32(math.Round(v*10) / 10)
}

func avgIntPtr(vals []int) *int {
	if len(vals) == 0 {
		return nil
	}
	sum := 0
	for _, v := range vals {
		sum += v
	}
	avg := int(math.Round(float64(sum) / float64(len(vals))))
	return &avg
}

func p50IntPtr(vals []int) *int {
	if len(vals) == 0 {
		return nil
	}
	cp := append([]int(nil), vals...)
	sort.Ints(cp)
	p50 := cp[(len(cp)-1)/2]
	return &p50
}
