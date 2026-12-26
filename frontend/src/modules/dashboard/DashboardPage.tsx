import { useMemo, useState } from 'react'
import { Link } from 'react-router-dom'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { AlertTriangle, ArrowRight, Cpu, RefreshCw, Sliders } from 'lucide-react'
import { api } from '@/api/client'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { DomainCard } from '@/components/ui/card'
import { AppSelect, EmptyState, PageHeader } from '@/components/ui/controls'
import { EjectConfirmDialog } from '@/components/ui/EjectConfirmDialog'
import { EjectionBreakdownCard } from './EjectionBreakdownCard'
import { EnginePulseCard } from './EnginePulseCard'
import { FlakyJobsCard } from './FlakyJobsCard'
import { LiveQueuePreviewCard } from './LiveQueuePreviewCard'
import { PlatformImpactCard } from './PlatformImpactCard'
import { RecentActivityCard } from './RecentActivityCard'
import { RepoImpactCard } from './RepoImpactCard'
import { RunnerPulseCard } from './RunnerPulseCard'
import { ThroughputTrendCard } from './ThroughputTrendCard'
import { useAuthCapabilities } from '@/lib/useAuthCapabilities'
import { useQueueControlMutations } from '@/lib/useQueueControlMutations'
import { useAdaptiveRefetchInterval } from '@/lib/useRealtimeStream'
import { cn } from '@/lib/utils'
import { getMessages } from '@/locales'
import { useUIStore } from '@/stores/uiStore'

type TimeWindow = '24h' | '7d' | '30d' | 'all'

export function DashboardPage() {
  const locale = useUIStore((s) => s.locale)
  const t = getMessages(locale)
  const qc = useQueryClient()
  const { can } = useAuthCapabilities()
  const canOperateQueues = can('queues.operate')

  const [timeWindow, setTimeWindow] = useState<TimeWindow>('7d')
  const [selectedRepo, setSelectedRepo] = useState<string>('')
  const [ejectTarget, setEjectTarget] = useState<{ full: string; pr: number } | null>(null)

  const tzOffsetMin = useMemo(() => -new Date().getTimezoneOffset(), [])
  const fastPollMs = useAdaptiveRefetchInterval(5000)
  const eventsPollMs = useAdaptiveRefetchInterval(8000)
  const analyticsPollMs = useAdaptiveRefetchInterval(10_000)

  const { data: overview, isError: overviewError } = useQuery({
    queryKey: ['overview'],
    queryFn: api.getOverview,
    refetchInterval: fastPollMs,
  })
  const {
    data: analytics,
    isLoading: loadingAnalytics,
    isError: analyticsError,
  } = useQuery({
    queryKey: ['analytics', timeWindow, selectedRepo, tzOffsetMin],
    queryFn: () => api.getAnalytics({ window: timeWindow, repo: selectedRepo || undefined, tzOffsetMin }),
    refetchInterval: analyticsPollMs,
  })
  const {
    data: queuesData,
    isLoading: loadingQueues,
    isError: queuesError,
  } = useQuery({
    queryKey: ['queues'],
    queryFn: api.listQueues,
    refetchInterval: fastPollMs,
  })
  const { data: eventsData, isLoading: loadingEvents } = useQuery({
    queryKey: ['dashboard-recent-events', selectedRepo],
    queryFn: () => api.listEvents({ repo: selectedRepo || undefined, limit: 8 }),
    refetchInterval: eventsPollMs,
  })
  const { data: updateInfo } = useQuery({
    queryKey: ['system-update'],
    queryFn: api.getSystemUpdate,
    staleTime: 60_000,
  })
  const { data: runnersData, isLoading: loadingRunners } = useQuery({
    queryKey: ['runners'],
    queryFn: api.listRunners,
    refetchInterval: analyticsPollMs,
  })

  const refreshAll = () => {
    for (const key of ['overview', 'analytics', 'flaky-jobs', 'queues', 'runners', 'dashboard-recent-events']) {
      void qc.invalidateQueries({ queryKey: [key] })
    }
  }

  const { reconcileAllMut, reconcileMut, ejectMut } = useQueueControlMutations({
    reconcileAllDoneLabel: t.dashboard.reconcileAllDone,
    reconcileRepoDoneLabel: t.dashboard.reconcile,
    onRefresh: refreshAll,
    onEjected: () => setEjectTarget(null),
  })

  const queues = useMemo(() => queuesData?.queues ?? [], [queuesData?.queues])
  const filteredQueues = useMemo(() => {
    if (!selectedRepo) return queues
    return queues.filter((q) => q.repo_full_name.toLowerCase() === selectedRepo.toLowerCase())
  }, [queues, selectedRepo])

  const pools = overview?.pools ?? []
  const recentEvents = eventsData?.events ?? []
  const repoOptions = useMemo(() => {
    const names = new Set<string>()
    for (const q of queues) names.add(q.repo_full_name)
    for (const r of analytics?.repos ?? []) names.add(r.repo_full_name)
    if (selectedRepo) names.add(selectedRepo)
    return [{ value: '', label: t.dashboard.allRepos }, ...[...names].sort().map((n) => ({ value: n, label: n }))]
  }, [queues, analytics?.repos, selectedRepo, t.dashboard.allRepos])

  const windowTabs: { id: TimeWindow; label: string }[] = [
    { id: '24h', label: t.dashboard.window24h },
    { id: '7d', label: t.dashboard.window7d },
    { id: '30d', label: t.dashboard.window30d },
    { id: 'all', label: t.dashboard.windowAll },
  ]
  const activeWindowLabel = windowTabs.find((w) => w.id === timeWindow)?.label ?? timeWindow

  const hasCoreError = (overviewError && !overview) || (analyticsError && !analytics) || (queuesError && !queuesData)

  const alerts: { key: string; tone: 'warning' | 'danger'; text: string; to: string; linkLabel: string }[] = []
  if (overview && !overview.global_enabled) {
    alerts.push({
      key: 'paused',
      tone: 'warning',
      text: t.dashboard.bannerPaused,
      to: '/policies',
      linkLabel: t.dashboard.bannerGoPolicies,
    })
  } else if (overview?.global_dry_run) {
    alerts.push({
      key: 'dry_run',
      tone: 'warning',
      text: t.dashboard.bannerDryRun,
      to: '/policies',
      linkLabel: t.dashboard.bannerGoPolicies,
    })
  }
  if ((analytics?.webhook.invalid_sig_24h ?? 0) > 0) {
    alerts.push({
      key: 'webhook_sig',
      tone: 'danger',
      text: t.dashboard.bannerWebhookSig.replace('{count}', String(analytics?.webhook.invalid_sig_24h ?? 0)),
      to: '/events',
      linkLabel: t.dashboard.viewAllEvents,
    })
  }
  if ((analytics?.runtime.unprotected_repos ?? 0) > 0) {
    alerts.push({
      key: 'unprotected',
      tone: 'warning',
      text: t.dashboard.bannerUnprotected.replace('{count}', String(analytics?.runtime.unprotected_repos ?? 0)),
      to: '/repos',
      linkLabel: t.dashboard.bannerGoRepos,
    })
  }

  return (
    <div className="space-y-4 sm:space-y-6">
      <PageHeader
        title={t.dashboard.title}
        description={t.dashboard.description}
        actions={
          canOperateQueues ? (
            <Button
              variant="outline"
              size="sm"
              onClick={() => reconcileAllMut.mutate()}
              disabled={reconcileAllMut.isPending}
              className="w-full sm:w-auto"
            >
              <RefreshCw className={cn('h-3.5 w-3.5', reconcileAllMut.isPending && 'animate-spin')} />
              <span>{t.dashboard.reconcileAll}</span>
            </Button>
          ) : undefined
        }
      />

      {/* Aruhaia-style Filter Toolbar: equal 4-col segmented control + full-width repo select on mobile */}
      <div className="flex flex-col sm:flex-row sm:items-center sm:justify-between gap-2.5 min-w-0">
        <div
          role="group"
          aria-label={t.dashboard.timeWindow}
          className="grid grid-cols-4 sm:inline-flex items-center rounded-xl border border-[var(--app-border)] bg-[var(--app-surface)] p-1 shadow-2xs w-full sm:w-auto"
        >
          {windowTabs.map((w) => {
            const active = timeWindow === w.id
            return (
              <button
                key={w.id}
                type="button"
                onClick={() => setTimeWindow(w.id)}
                aria-pressed={active}
                className={cn(
                  'rounded-lg px-2 sm:px-3 min-h-9 sm:min-h-8 py-1.5 text-xs font-medium transition-colors cursor-pointer whitespace-nowrap text-center focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--app-ring)]',
                  active
                    ? 'bg-[var(--app-primary-soft)] text-[var(--app-primary-text)] shadow-2xs'
                    : 'text-[var(--app-fg-muted)] hover:text-[var(--app-fg)]',
                )}
              >
                {w.label}
              </button>
            )
          })}
        </div>

        <AppSelect
          layout="compact"
          value={selectedRepo}
          onValueChange={setSelectedRepo}
          options={repoOptions}
          ariaLabel={t.dashboard.allRepos}
          className="h-9 text-xs"
        />
      </div>

      {hasCoreError && (
        <div
          role="alert"
          className="rounded-xl border border-[var(--app-danger-border)] bg-[var(--app-danger-soft)] px-4 py-3 flex flex-wrap items-center justify-between gap-2 text-xs font-medium text-[var(--app-danger)]"
        >
          <span>{t.status.loadFailed}</span>
          <Button variant="outline" size="sm" className="h-8 text-xs bg-[var(--app-surface)]" onClick={refreshAll}>
            {t.status.retry}
          </Button>
        </div>
      )}

      {/* Actionable Health Banners (Aruhaia System Monitor Pattern) */}
      {alerts.length > 0 && (
        <div className="space-y-2">
          {alerts.map((al) => (
            <div
              key={al.key}
              role="alert"
              className={cn(
                'rounded-xl border px-3.5 sm:px-4 py-3 flex flex-col sm:flex-row sm:items-center justify-between gap-2.5 text-xs font-medium',
                al.tone === 'danger'
                  ? 'border-[var(--app-danger-border)] bg-[var(--app-danger-soft)] text-[var(--app-danger)]'
                  : 'border-[var(--app-warning-border)] bg-[var(--app-warning-soft)] text-[var(--app-warning)]',
              )}
            >
              <span className="flex items-start sm:items-center gap-2 min-w-0">
                <AlertTriangle className="h-4 w-4 shrink-0 mt-0.5 sm:mt-0" />
                <span className="leading-relaxed">{al.text}</span>
              </span>
              <Button
                variant="outline"
                size="sm"
                className="h-8 sm:h-7 text-xs bg-[var(--app-surface)] w-full sm:w-auto shrink-0"
                asChild
              >
                <Link to={al.to}>
                  <span>{al.linkLabel}</span>
                  <ArrowRight className="h-3 w-3" />
                </Link>
              </Button>
            </div>
          ))}
        </div>
      )}

      {/* Top Full-Width Platform Impact Card (Aruhaia AdminPlatformStatsCard pattern) */}
      <PlatformImpactCard
        analytics={analytics}
        overview={overview}
        isLoading={loadingAnalytics}
        windowLabel={activeWindowLabel}
      />

      {/* Main 12-Column Responsive Domain Grid (8 : 4) */}
      <div className="grid grid-cols-1 @5xl/main:grid-cols-12 gap-4 sm:gap-6 items-start">
        {/* Left Primary Analytics & Live Operations Column (8 cols) */}
        <div className="@5xl/main:col-span-8 space-y-4 sm:space-y-6 min-w-0">
          <ThroughputTrendCard trends={analytics?.trends ?? []} isLoading={loadingAnalytics} />

          <LiveQueuePreviewCard
            queues={filteredQueues}
            repoStats={analytics?.repos ?? []}
            isLoading={loadingQueues}
            canOperate={canOperateQueues}
            onReconcile={(full) => reconcileMut.mutate(full)}
            onEject={setEjectTarget}
            reconciling={reconcileMut.isPending}
          />

          <RepoImpactCard
            repos={analytics?.repos ?? []}
            selectedRepo={selectedRepo}
            onSelectRepo={setSelectedRepo}
            isLoading={loadingAnalytics}
          />

          <FlakyJobsCard timeWindow={timeWindow} selectedRepo={selectedRepo} refetchInterval={analyticsPollMs} />
        </div>

        {/* Right Breakdown, Pools, Engine Pulse & Activity Column (4 cols) */}
        <div className="@5xl/main:col-span-4 grid grid-cols-1 md:grid-cols-2 @5xl/main:grid-cols-1 gap-4 sm:gap-6 items-start min-w-0">
          <div className="md:col-span-2 @5xl/main:col-span-1 min-w-0">
            <EjectionBreakdownCard
              reasons={analytics?.ejection_reasons ?? []}
              selectedRepo={selectedRepo}
              isLoading={loadingAnalytics}
            />
          </div>

          {/* Runner Pools */}
          <DomainCard
            title={t.dashboard.runnerPools}
            description={t.dashboard.runnerPoolsDesc}
            icon={Cpu}
            actions={
              <Button variant="outline" size="sm" asChild>
                <Link to="/policies?tab=pools">
                  <Sliders className="h-3.5 w-3.5" />
                  <span>{t.dashboard.managePools}</span>
                </Link>
              </Button>
            }
          >
            {pools.length === 0 ? (
              <EmptyState icon={Cpu} title={t.dashboard.runnerPools} description={t.dashboard.runnerPoolsDesc} />
            ) : (
              <div className="space-y-3">
                {pools.map((pool) => {
                  const pct = Math.min(100, Math.round((pool.active_count / Math.max(1, pool.max_active)) * 100))
                  const saturated = pool.active_count >= pool.max_active
                  return (
                    <div
                      key={pool.name}
                      className="rounded-xl border border-[var(--app-border)] bg-[var(--app-surface-muted)]/40 p-3.5 space-y-2.5"
                    >
                      <div className="flex items-center justify-between gap-2">
                        <span className="text-sm font-semibold font-mono text-[var(--app-fg)]">{pool.name}</span>
                        <Badge variant={!pool.enabled ? 'neutral' : saturated ? 'warning' : 'success'} dot>
                          {pool.active_count} / {pool.max_active}
                        </Badge>
                      </div>
                      <div className="h-2 rounded-full bg-[var(--app-border)]/70 overflow-hidden">
                        <div
                          className={cn(
                            'h-full rounded-full transition-all duration-300',
                            saturated ? 'bg-[var(--app-warning)]' : 'bg-[var(--app-primary)]',
                          )}
                          style={{ width: `${Math.max(pct, pool.active_count > 0 ? 8 : 0)}%` }}
                        />
                      </div>
                      <div className="flex flex-wrap items-center justify-between gap-2 text-xs text-[var(--app-fg-muted)]">
                        <div className="flex flex-wrap gap-1 min-w-0">
                          {(pool.repo_patterns.length ? pool.repo_patterns : ['*']).slice(0, 3).map((pat) => (
                            <span
                              key={pat}
                              className="inline-block rounded-md border border-[var(--app-border)] bg-[var(--app-surface)] px-1.5 py-0.5 font-mono text-[11px] truncate max-w-[140px]"
                            >
                              {pat}
                            </span>
                          ))}
                          {pool.repo_patterns.length > 3 && (
                            <span className="inline-block rounded-md border border-[var(--app-border)] bg-[var(--app-surface)] px-1.5 py-0.5 font-mono text-[11px] text-[var(--app-fg-faint)]">
                              +{pool.repo_patterns.length - 3}
                            </span>
                          )}
                        </div>
                        <span className="tabular-nums shrink-0">
                          {pool.queued_count} {t.dashboard.waiting}
                        </span>
                      </div>
                    </div>
                  )
                })}
              </div>
            )}
          </DomainCard>

          <RunnerPulseCard topology={runnersData} isLoading={loadingRunners} />

          <EnginePulseCard
            overview={overview}
            webhook={analytics?.webhook}
            runtime={analytics?.runtime}
            updateInfo={updateInfo}
          />

          {/* Humanized Recent Activity Feed */}
          <div className="md:col-span-2 @5xl/main:col-span-1 min-w-0">
            <RecentActivityCard
              events={recentEvents}
              loading={loadingEvents}
              selectedRepo={selectedRepo}
              locale={locale}
            />
          </div>
        </div>
      </div>

      {/* Safe Eject Confirmation Dialog */}
      <EjectConfirmDialog
        target={ejectTarget}
        title={t.dashboard.ejectConfirmTitle}
        description={t.dashboard.ejectConfirmDesc}
        confirmLabel={t.dashboard.eject}
        cancelLabel={t.status.cancel}
        loading={ejectMut.isPending}
        onClose={() => setEjectTarget(null)}
        onConfirm={(target) => ejectMut.mutate(target)}
      />
    </div>
  )
}
