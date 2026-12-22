// Package metrics exposes MergeRail operational metrics in Prometheus text exposition format.
package metrics

import (
	"fmt"
	"net/http"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/policy"
	"github.com/GeWuYou/mergerail/internal/runnermon"
	"github.com/GeWuYou/mergerail/internal/scheduler"
	"github.com/GeWuYou/mergerail/internal/store"
	"github.com/gin-gonic/gin"
)

// RunnerSnapshotProvider supplies cached Forge runner topology snapshots without outbound HTTP.
type RunnerSnapshotProvider interface {
	Snapshot() runnermon.Snapshot
}

// NewHandler serves a zero-dependency Prometheus / OpenMetrics 0.0.4 text endpoint backed by SQLite and engine state.
func NewHandler(version, forgeType string, st store.Store, pm *policy.Manager, eng *scheduler.Engine, runnerMon ...RunnerSnapshotProvider) gin.HandlerFunc {
	var rm RunnerSnapshotProvider
	if len(runnerMon) > 0 && runnerMon[0] != nil {
		rm = runnerMon[0]
	} else if eng != nil && eng.RunnerMonitor() != nil {
		rm = eng.RunnerMonitor()
	}
	return func(c *gin.Context) {
		ctx := c.Request.Context()
		gp := pm.Global()
		pools := pm.Pools()
		openItems, err := st.ListOpenQueueItems(ctx)
		if err != nil {
			c.String(http.StatusInternalServerError, "# error collecting queue items\n")
			return
		}
		activeBatches, err := st.ListActiveBatches(ctx)
		if err != nil {
			c.String(http.StatusInternalServerError, "# error collecting active batches\n")
			return
		}
		knownRepos, _ := st.ListKnownRepos(ctx)
		eventsByKind, _ := st.CountAllEventsByKind(ctx)
		repoKindCounts, _ := st.CountRepoEventsByKind(ctx)
		whByOutcome, _ := st.CountWebhookDeliveriesByOutcome(ctx)
		since30d := time.Now().UTC().Add(-30 * 24 * time.Hour)
		completed30d, _ := st.ListCompletedItemsSince(ctx, &since30d, "")
		ejectByCat, _ := st.CountEjectedByCategory(ctx)

		activeHeads, queuedItems := countOpenQueueItems(openItems)
		managedRepos, pausedRepos := countManagedRepos(gp, pm, knownRepos)
		botLogin := ""
		if u, ok := eng.BotUser(); ok {
			botLogin = u.Login
		}
		rt := eng.RuntimeSnapshot()

		var b strings.Builder
		b.Grow(4096)
		writeCoreMetrics(&b, coreMetricsSnapshot{
			version:          version,
			forgeType:        forgeType,
			botLogin:         botLogin,
			uptimeSec:        rt.UptimeSec,
			enabled:          gp.Enabled,
			dryRun:           gp.DryRun,
			activeHeads:      activeHeads,
			queuedItems:      queuedItems,
			activeBatches:    len(activeBatches),
			managedRepos:     managedRepos,
			pausedRepos:      pausedRepos,
			unprotectedRepos: rt.UnprotectedRepos,
		})
		writePoolMetrics(&b, pools, openItems, activeBatches)
		if rm != nil {
			writeRunnerMetrics(&b, rm.Snapshot())
		} else {
			writeRunnerMetrics(&b, runnermon.Snapshot{})
		}
		writeEventMetrics(&b, eventsByKind, repoKindCounts)
		writeOutcomeAndLeadMetrics(&b, ejectByCat, whByOutcome, completed30d)
		writeRuntimeMetrics(&b)

		c.Data(http.StatusOK, "text/plain; version=0.0.4; charset=utf-8", []byte(b.String()))
	}
}

type coreMetricsSnapshot struct {
	version          string
	forgeType        string
	botLogin         string
	uptimeSec        int
	enabled          bool
	dryRun           bool
	activeHeads      int
	queuedItems      int
	activeBatches    int
	managedRepos     int
	pausedRepos      int
	unprotectedRepos int
}

func countOpenQueueItems(openItems []domain.QueueItem) (activeHeads, queuedItems int) {
	for _, it := range openItems {
		if it.State.IsActive() {
			activeHeads++
		} else {
			queuedItems++
		}
	}
	return activeHeads, queuedItems
}

func countManagedRepos(gp domain.GlobalPolicy, pm *policy.Manager, knownRepos []domain.KnownRepo) (managed, paused int) {
	for _, kr := range knownRepos {
		if !gp.IsRepoAllowed(kr.FullName) {
			continue
		}
		managed++
		owner, repo, ok := splitRepo(kr.FullName)
		if ok && pm.EffectiveLocal(owner, repo, kr.DefaultBranch).Paused {
			paused++
		}
	}
	return managed, paused
}

func writeCoreMetrics(b *strings.Builder, s coreMetricsSnapshot) {
	fmt.Fprintf(b, "# HELP mergerail_info Build, forge, and bot metadata for MergeRail.\n")
	fmt.Fprintf(b, "# TYPE mergerail_info gauge\n")
	fmt.Fprintf(b, "mergerail_info{version=\"%s\",forge_type=\"%s\",bot_login=\"%s\"} 1\n", escapeLabel(s.version), escapeLabel(s.forgeType), escapeLabel(s.botLogin))

	fmt.Fprintf(b, "# HELP mergerail_uptime_seconds Process uptime in seconds.\n")
	fmt.Fprintf(b, "# TYPE mergerail_uptime_seconds gauge\n")
	fmt.Fprintf(b, "mergerail_uptime_seconds %d\n", s.uptimeSec)

	fmt.Fprintf(b, "# HELP mergerail_engine_enabled Whether global merge queue scheduling is enabled (1=yes, 0=no).\n")
	fmt.Fprintf(b, "# TYPE mergerail_engine_enabled gauge\n")
	fmt.Fprintf(b, "mergerail_engine_enabled %d\n", boolInt(s.enabled))

	fmt.Fprintf(b, "# HELP mergerail_engine_dry_run Whether global dry-run mode is enabled (1=yes, 0=no).\n")
	fmt.Fprintf(b, "# TYPE mergerail_engine_dry_run gauge\n")
	fmt.Fprintf(b, "mergerail_engine_dry_run %d\n", boolInt(s.dryRun))

	fmt.Fprintf(b, "# HELP mergerail_active_heads Current active head PR count across all repositories.\n")
	fmt.Fprintf(b, "# TYPE mergerail_active_heads gauge\n")
	fmt.Fprintf(b, "mergerail_active_heads %d\n", s.activeHeads)

	fmt.Fprintf(b, "# HELP mergerail_queued_items Current waiting PR count across all repositories.\n")
	fmt.Fprintf(b, "# TYPE mergerail_queued_items gauge\n")
	fmt.Fprintf(b, "mergerail_queued_items %d\n", s.queuedItems)

	fmt.Fprintf(b, "# HELP mergerail_active_batches Active speculative batches currently in BUILDING / WAITING_CI / MERGING.\n")
	fmt.Fprintf(b, "# TYPE mergerail_active_batches gauge\n")
	fmt.Fprintf(b, "mergerail_active_batches %d\n", s.activeBatches)

	fmt.Fprintf(b, "# HELP mergerail_managed_repos Discovered repositories matched by allowlist/denylist.\n")
	fmt.Fprintf(b, "# TYPE mergerail_managed_repos gauge\n")
	fmt.Fprintf(b, "mergerail_managed_repos %d\n", s.managedRepos)

	fmt.Fprintf(b, "# HELP mergerail_paused_repos Managed repositories currently paused.\n")
	fmt.Fprintf(b, "# TYPE mergerail_paused_repos gauge\n")
	fmt.Fprintf(b, "mergerail_paused_repos %d\n", s.pausedRepos)

	fmt.Fprintf(b, "# HELP mergerail_unprotected_repos Managed repositories missing default branch protection.\n")
	fmt.Fprintf(b, "# TYPE mergerail_unprotected_repos gauge\n")
	fmt.Fprintf(b, "mergerail_unprotected_repos %d\n", s.unprotectedRepos)
}

func writePoolMetrics(b *strings.Builder, pools []domain.RunnerPool, openItems []domain.QueueItem, activeBatches []domain.QueueBatch) {
	if len(pools) == 0 {
		return
	}
	resolvePool := func(repo string) *domain.RunnerPool { return policy.ResolveRunnerPool(pools, repo) }
	fmt.Fprintf(b, "# HELP mergerail_pool_max_active Configured max active heads per runner pool.\n")
	fmt.Fprintf(b, "# TYPE mergerail_pool_max_active gauge\n")
	for i := range pools {
		p := pools[i]
		fmt.Fprintf(b, "mergerail_pool_max_active{pool=\"%s\"} %d\n", escapeLabel(p.Name), p.MaxActive)
	}
	fmt.Fprintf(b, "# HELP mergerail_pool_active Current active heads per runner pool.\n")
	fmt.Fprintf(b, "# TYPE mergerail_pool_active gauge\n")
	for i := range pools {
		p := pools[i]
		fmt.Fprintf(b, "mergerail_pool_active{pool=\"%s\"} %d\n", escapeLabel(p.Name), scheduler.CountPoolActive(openItems, activeBatches, &p, resolvePool))
	}
	fmt.Fprintf(b, "# HELP mergerail_pool_queued Current queued items per runner pool.\n")
	fmt.Fprintf(b, "# TYPE mergerail_pool_queued gauge\n")
	for i := range pools {
		p := pools[i]
		fmt.Fprintf(b, "mergerail_pool_queued{pool=\"%s\"} %d\n", escapeLabel(p.Name), scheduler.CountPoolQueued(openItems, &p, resolvePool))
	}
}

func writeEventMetrics(b *strings.Builder, eventsByKind map[string]int, repoKindCounts []domain.RepoKindCount) {
	fmt.Fprintf(b, "# HELP mergerail_events_total Cumulative merge queue audit events by kind.\n")
	fmt.Fprintf(b, "# TYPE mergerail_events_total counter\n")
	knownKinds := []string{
		string(domain.QueueEventEnqueued),
		string(domain.QueueEventBranchUpdated),
		string(domain.QueueEventMerged),
		string(domain.QueueEventMergeReconciled),
		string(domain.QueueEventMergedExternally),
		string(domain.QueueEventEjected),
		string(domain.QueueEventRemoved),
		string(domain.QueueEventSupersededMainCICancelled),
		string(domain.QueueEventQueuedPRCICancelled),
		string(domain.QueueEventCandidateCICancelled),
		string(domain.QueueEventBatchCreated),
		string(domain.QueueEventBatchMemberDeferred),
		string(domain.QueueEventBatchConflictEjected),
		string(domain.QueueEventBatchMerged),
		string(domain.QueueEventBatchFallback),
		string(domain.QueueEventBatchAborted),
		string(domain.QueueEventTrainPromoted),
		string(domain.QueueEventTrainCascadeAborted),
	}
	seenKinds := make(map[string]bool, len(knownKinds))
	for _, k := range knownKinds {
		seenKinds[k] = true
		fmt.Fprintf(b, "mergerail_events_total{kind=\"%s\"} %d\n", escapeLabel(k), eventsByKind[k])
	}
	extraKinds := make([]string, 0)
	for k := range eventsByKind {
		if !seenKinds[k] {
			extraKinds = append(extraKinds, k)
		}
	}
	sort.Strings(extraKinds)
	for _, k := range extraKinds {
		fmt.Fprintf(b, "mergerail_events_total{kind=\"%s\"} %d\n", escapeLabel(k), eventsByKind[k])
	}

	if len(repoKindCounts) == 0 {
		return
	}
	fmt.Fprintf(b, "# HELP mergerail_repo_events_total Cumulative key merge queue events per repository.\n")
	fmt.Fprintf(b, "# TYPE mergerail_repo_events_total counter\n")
	for _, rc := range repoKindCounts {
		fmt.Fprintf(b, "mergerail_repo_events_total{repo=\"%s\",kind=\"%s\"} %d\n",
			escapeLabel(rc.RepoFullName), escapeLabel(rc.Kind), rc.Count)
	}
}

func writeOutcomeAndLeadMetrics(b *strings.Builder, ejectByCat map[domain.EjectCategory]int, whByOutcome map[string]int, completed30d []domain.QueueItem) {
	fmt.Fprintf(b, "# HELP mergerail_ejected_by_category_total Cumulative ejected PR count by root-cause category.\n")
	fmt.Fprintf(b, "# TYPE mergerail_ejected_by_category_total counter\n")
	allCats := []domain.EjectCategory{
		domain.EjectCIFailed, domain.EjectConflict, domain.EjectCITimeout,
		domain.EjectCIMissing, domain.EjectActivePush, domain.EjectManual,
		domain.EjectUpdateFailed, domain.EjectMergeRejected, domain.EjectOther,
	}
	for _, cat := range allCats {
		fmt.Fprintf(b, "mergerail_ejected_by_category_total{category=\"%s\"} %d\n", escapeLabel(string(cat)), ejectByCat[cat])
	}

	fmt.Fprintf(b, "# HELP mergerail_webhook_deliveries_total Recorded webhook deliveries by outcome (last 30d retention).\n")
	fmt.Fprintf(b, "# TYPE mergerail_webhook_deliveries_total counter\n")
	for _, out := range []string{"accepted", "ignored", "invalid_signature", "bad_request"} {
		fmt.Fprintf(b, "mergerail_webhook_deliveries_total{outcome=\"%s\"} %d\n", out, whByOutcome[out])
	}

	leadSamples := make([]int, 0)
	leadSum := 0
	for _, it := range completed30d {
		if it.State != domain.StateMerged || !it.MergedByQueue {
			continue
		}
		if sec := it.LeadTimeSec(); sec != nil {
			leadSamples = append(leadSamples, *sec)
			leadSum += *sec
		}
	}
	if len(leadSamples) == 0 {
		return
	}
	sort.Ints(leadSamples)
	avg := float64(leadSum) / float64(len(leadSamples))
	p50 := leadSamples[(len(leadSamples)-1)/2]
	fmt.Fprintf(b, "# HELP mergerail_lead_time_seconds_avg Average end-to-end merge lead time in seconds (30d).\n")
	fmt.Fprintf(b, "# TYPE mergerail_lead_time_seconds_avg gauge\n")
	fmt.Fprintf(b, "mergerail_lead_time_seconds_avg %.1f\n", avg)
	fmt.Fprintf(b, "# HELP mergerail_lead_time_seconds_p50 Median (P50) end-to-end merge lead time in seconds (30d).\n")
	fmt.Fprintf(b, "# TYPE mergerail_lead_time_seconds_p50 gauge\n")
	fmt.Fprintf(b, "mergerail_lead_time_seconds_p50 %d\n", p50)
}

func writeRunnerMetrics(b *strings.Builder, s runnermon.Snapshot) {
	fmt.Fprintf(b, "# HELP mergerail_forge_runners_online Cached count of online Forge Actions runners (direct or job-observed).\n")
	fmt.Fprintf(b, "# TYPE mergerail_forge_runners_online gauge\n")
	fmt.Fprintf(b, "mergerail_forge_runners_online %d\n", s.OnlineCount)

	fmt.Fprintf(b, "# HELP mergerail_forge_runners_offline Cached count of offline Forge Actions runners.\n")
	fmt.Fprintf(b, "# TYPE mergerail_forge_runners_offline gauge\n")
	fmt.Fprintf(b, "mergerail_forge_runners_offline %d\n", s.OfflineCount)

	fmt.Fprintf(b, "# HELP mergerail_forge_runners_stale Cached count of offline Forge Actions runners inactive for >24h.\n")
	fmt.Fprintf(b, "# TYPE mergerail_forge_runners_stale gauge\n")
	fmt.Fprintf(b, "mergerail_forge_runners_stale %d\n", s.StaleCount)

	fmt.Fprintf(b, "# HELP mergerail_forge_jobs_waiting Cached count of queued/waiting Forge Actions jobs.\n")
	fmt.Fprintf(b, "# TYPE mergerail_forge_jobs_waiting gauge\n")
	fmt.Fprintf(b, "mergerail_forge_jobs_waiting %d\n", s.WaitingJobsTotal)

	fmt.Fprintf(b, "# HELP mergerail_forge_jobs_running Cached count of in-progress Forge Actions jobs.\n")
	fmt.Fprintf(b, "# TYPE mergerail_forge_jobs_running gauge\n")
	fmt.Fprintf(b, "mergerail_forge_jobs_running %d\n", s.RunningJobsTotal)

	fmt.Fprintf(b, "# HELP mergerail_forge_jobs_max_wait_seconds Oldest waiting Forge Actions job age in seconds.\n")
	fmt.Fprintf(b, "# TYPE mergerail_forge_jobs_max_wait_seconds gauge\n")
	fmt.Fprintf(b, "mergerail_forge_jobs_max_wait_seconds %d\n", s.MaxWaitSec)
}

func writeRuntimeMetrics(b *strings.Builder) {
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)
	fmt.Fprintf(b, "# HELP mergerail_go_goroutines Current number of Go goroutines.\n")
	fmt.Fprintf(b, "# TYPE mergerail_go_goroutines gauge\n")
	fmt.Fprintf(b, "mergerail_go_goroutines %d\n", runtime.NumGoroutine())
	fmt.Fprintf(b, "# HELP mergerail_go_mem_alloc_bytes Bytes of allocated Go heap objects.\n")
	fmt.Fprintf(b, "# TYPE mergerail_go_mem_alloc_bytes gauge\n")
	fmt.Fprintf(b, "mergerail_go_mem_alloc_bytes %d\n", mem.Alloc)
}

func escapeLabel(v string) string {
	v = strings.ReplaceAll(v, `\`, `\\`)
	v = strings.ReplaceAll(v, `"`, `\"`)
	v = strings.ReplaceAll(v, "\n", `\n`)
	return v
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func splitRepo(full string) (string, string, bool) {
	parts := strings.SplitN(strings.TrimSpace(full), "/", 2)
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "", "", false
	}
	return parts[0], parts[1], true
}
