import { Activity, Clock, GitBranch, GitMerge, Info, LayoutGrid, ShieldAlert, Sparkles, Timer, Zap } from 'lucide-react'
import type { AnalyticsResponse, OverviewResponse } from '@/api/client'
import { Badge } from '@/components/ui/badge'
import { DomainCard } from '@/components/ui/card'
import { AppHoverPopover, Skeleton } from '@/components/ui/controls'
import { cn, formatDateOnly, formatDuration, formatNumber, formatPercent, formatTimeOnly } from '@/lib/utils'
import { getMessages } from '@/locales'
import { useUIStore } from '@/stores/uiStore'

interface PlatformImpactCardProps {
  analytics?: AnalyticsResponse
  overview?: OverviewResponse
  isLoading: boolean
  windowLabel: string
}

interface KpiDetailRow {
  label: string
  value: string
}

export function PlatformImpactCard({ analytics, overview, isLoading, windowLabel }: PlatformImpactCardProps) {
  const locale = useUIStore((s) => s.locale)
  const t = getMessages(locale)
  const summary = analytics?.summary
  const rt = analytics?.runtime

  const activeHeads = overview?.active_heads ?? 0
  const totalQueued = overview?.total_queued ?? 0
  const mainSavedCI = summary?.cancelled_main_ci ?? 0
  const supersededCancelled = summary?.cancelled_superseded_main_ci
  const queuedPRCancelled = summary?.cancelled_queued_pr_ci
  const candidateCancelled = summary?.cancelled_candidate_ci
  const trainsPromoted = summary?.speculative_trains_promoted ?? 0
  const batchSavedCI = summary?.batch_ci_runs_saved ?? 0
  const totalSavedCI = mainSavedCI + batchSavedCI
  const batchesMerged = summary?.batches_merged ?? 0
  const batchesCreated = summary?.batches_created ?? 0
  const hasBatchROI = batchesCreated > 0 || batchSavedCI > 0 || trainsPromoted > 0

  const savedCIRows: KpiDetailRow[] = [
    { label: t.dashboard.kpiDetailMainCancelled, value: formatNumber(mainSavedCI, locale) },
  ]
  if (supersededCancelled !== undefined || queuedPRCancelled !== undefined || candidateCancelled !== undefined) {
    savedCIRows.push(
      { label: t.dashboard.kpiDetailSupersededMainCancelled, value: formatNumber(supersededCancelled ?? 0, locale) },
      { label: t.dashboard.kpiDetailQueuedPRCancelled, value: formatNumber(queuedPRCancelled ?? 0, locale) },
      { label: t.dashboard.kpiDetailCandidateCancelled, value: formatNumber(candidateCancelled ?? 0, locale) },
    )
  }
  if (hasBatchROI) {
    savedCIRows.push(
      { label: t.dashboard.kpiDetailBatchSaved, value: formatNumber(batchSavedCI, locale) },
      { label: t.dashboard.kpiDetailBatchesMerged, value: formatNumber(batchesMerged, locale) },
      { label: t.dashboard.kpiDetailTrainsPromoted, value: formatNumber(trainsPromoted, locale) },
    )
  }

  const metrics = [
    {
      key: 'auto_merged',
      label: t.dashboard.kpiAutoMerged,
      value: formatNumber(summary?.merged_by_queue ?? 0, locale),
      description: t.dashboard.kpiAutoMergedInfo,
      rows: [
        { label: t.dashboard.kpiDetailExternalManual, value: formatNumber(summary?.merged_externally ?? 0, locale) },
        { label: t.dashboard.kpiDetailAutomationRate, value: formatPercent(summary?.automation_rate) },
      ] satisfies KpiDetailRow[],
      icon: GitMerge,
      iconClass: 'bg-[var(--app-success-soft)] text-[var(--app-success)] border-[var(--app-success-border)]',
      valueClass: 'text-[var(--app-success)]',
    },
    {
      key: 'branch_updates',
      label: t.dashboard.kpiBranchUpdates,
      value: formatNumber(summary?.branch_updates ?? 0, locale),
      description: t.dashboard.kpiBranchUpdatesSub,
      rows: [
        { label: t.dashboard.kpiDetailTotalUpdates, value: formatNumber(summary?.branch_updates ?? 0, locale) },
      ] satisfies KpiDetailRow[],
      icon: GitBranch,
      iconClass:
        'bg-[var(--app-chart-updates-soft)] text-[var(--app-chart-updates)] border-[var(--app-chart-updates-border)]',
      valueClass: 'text-[var(--app-chart-updates)]',
    },
    {
      key: 'ejected',
      label: t.dashboard.kpiEjected,
      value: formatNumber(summary?.ejected_total ?? 0, locale),
      description: t.dashboard.kpiEjectedInfo,
      rows: [
        { label: t.dashboard.kpiDetailPassRate, value: formatPercent(summary?.merge_success_rate) },
      ] satisfies KpiDetailRow[],
      icon: ShieldAlert,
      iconClass: 'bg-[var(--app-danger-soft)] text-[var(--app-danger)] border-[var(--app-danger-border)]',
      valueClass: (summary?.ejected_total ?? 0) > 0 ? 'text-[var(--app-danger)]' : 'text-[var(--app-fg)]',
    },
    {
      key: 'saved_ci',
      label: t.dashboard.kpiSavedCI,
      value: formatNumber(totalSavedCI, locale),
      description: t.dashboard.kpiSavedCISub,
      rows: savedCIRows,
      icon: Zap,
      iconClass: 'bg-[var(--app-warning-soft)] text-[var(--app-warning)] border-[var(--app-warning-border)]',
      valueClass: totalSavedCI > 0 ? 'text-[var(--app-warning)]' : 'text-[var(--app-fg)]',
    },
    {
      key: 'live_load',
      label: t.dashboard.kpiLiveLoad,
      value: `${activeHeads} / ${totalQueued}`,
      description: t.dashboard.kpiLiveLoadInfo,
      rows: [
        {
          label: t.dashboard.kpiDetailManagedRepos,
          value: formatNumber(rt?.managed_repos ?? overview?.managed_repos ?? 0, locale),
        },
        { label: t.dashboard.kpiDetailPausedRepos, value: formatNumber(rt?.paused_repos ?? 0, locale) },
        { label: t.dashboard.kpiDetailOldestQueued, value: formatDuration(summary?.oldest_queued_age_sec) },
      ] satisfies KpiDetailRow[],
      icon: Activity,
      iconClass: 'bg-[var(--app-info-soft)] text-[var(--app-info)] border-[var(--app-info-border)]',
      valueClass: activeHeads > 0 ? 'text-[var(--app-primary-text)]' : 'text-[var(--app-fg)]',
    },
    {
      key: 'lead_time',
      label: t.dashboard.kpiLeadTime,
      value: formatDuration(summary?.avg_lead_time_sec),
      description: t.dashboard.kpiLeadTimeInfo,
      rows: [
        { label: t.dashboard.kpiDetailMedianP50, value: formatDuration(summary?.p50_lead_time_sec) },
        { label: t.dashboard.kpiDetailP95Lead, value: formatDuration(summary?.p95_lead_time_sec) },
        { label: t.dashboard.kpiDetailSamples, value: formatNumber(summary?.lead_time_samples ?? 0, locale) },
      ] satisfies KpiDetailRow[],
      icon: Clock,
      iconClass: 'bg-[var(--app-surface-muted)] text-[var(--app-fg-muted)] border-[var(--app-border)]',
      valueClass: 'text-[var(--app-fg)]',
    },
    {
      key: 'wait_vs_ci',
      label: t.dashboard.kpiWaitVsCI,
      value: (
        <span className="inline-flex flex-wrap items-baseline gap-x-1">
          <span className="whitespace-nowrap">{formatDuration(summary?.avg_wait_time_sec)}</span>
          <span className="text-[var(--app-fg-faint)] font-normal">/</span>
          <span className="whitespace-nowrap">{formatDuration(summary?.avg_ci_time_sec)}</span>
        </span>
      ),
      description: t.dashboard.kpiWaitVsCIInfo,
      rows: [
        { label: t.dashboard.kpiDetailAvgWait, value: formatDuration(summary?.avg_wait_time_sec) },
        { label: t.dashboard.kpiDetailP50Wait, value: formatDuration(summary?.p50_wait_time_sec) },
        { label: t.dashboard.kpiDetailP95Wait, value: formatDuration(summary?.p95_wait_time_sec) },
        { label: t.dashboard.kpiDetailAvgCI, value: formatDuration(summary?.avg_ci_time_sec) },
        { label: t.dashboard.kpiDetailP95CI, value: formatDuration(summary?.p95_ci_time_sec) },
      ] satisfies KpiDetailRow[],
      icon: Timer,
      iconClass: 'bg-[var(--app-surface-muted)] text-[var(--app-fg-muted)] border-[var(--app-border)]',
      valueClass: 'text-[var(--app-fg)]',
    },
    {
      key: 'automated_actions',
      label: t.dashboard.kpiAutomatedActions,
      value: formatNumber(summary?.automated_actions ?? 0, locale),
      description: t.dashboard.kpiAutomatedActionsSub,
      rows: [
        { label: t.dashboard.seriesMerged, value: formatNumber(summary?.merged_by_queue ?? 0, locale) },
        { label: t.dashboard.seriesUpdates, value: formatNumber(summary?.branch_updates ?? 0, locale) },
        { label: t.dashboard.seriesEjected, value: formatNumber(summary?.ejected_total ?? 0, locale) },
        { label: t.dashboard.seriesSavedCI, value: formatNumber(totalSavedCI, locale) },
      ] satisfies KpiDetailRow[],
      icon: Sparkles,
      iconClass: 'bg-[var(--app-primary-soft)] text-[var(--app-primary-text)] border-[var(--app-primary-border)]',
      valueClass: 'text-[var(--app-primary-text)]',
    },
  ]

  const generatedTimeText = analytics?.generated_at ? formatTimeOnly(analytics.generated_at, locale) : ''
  const observingSinceText = analytics?.data_since ? formatDateOnly(analytics.data_since, locale) : ''

  return (
    <DomainCard
      title={t.dashboard.impactTitle}
      description={t.dashboard.impactDesc}
      icon={LayoutGrid}
      actions={<Badge variant="primary">{windowLabel}</Badge>}
    >
      {isLoading && !analytics ? (
        <div className="grid grid-cols-2 @2xl/card:grid-cols-4 gap-2.5 sm:gap-3.5">
          {Array.from({ length: 8 }).map((_, i) => (
            <Skeleton key={i} className="h-[76px] w-full rounded-xl" />
          ))}
        </div>
      ) : (
        <>
          <div className="grid grid-cols-2 @2xl/card:grid-cols-4 gap-2.5 sm:gap-3.5">
            {metrics.map((m) => {
              const Icon = m.icon
              return (
                <AppHoverPopover
                  key={m.key}
                  side="top"
                  align="center"
                  testId={`kpi-popover-${m.key}`}
                  trigger={
                    <button
                      type="button"
                      aria-label={`${m.label} — ${t.dashboard.kpiInfoAria}`}
                      className="inline-flex h-9 w-9 sm:h-7 sm:w-7 -m-2 sm:-m-1 shrink-0 items-center justify-center rounded-md text-[var(--app-fg-faint)] hover:text-[var(--app-primary-text)] hover:bg-[var(--app-surface-muted)] cursor-pointer transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--app-ring)]"
                    >
                      <Info className="h-3.5 w-3.5" aria-hidden="true" />
                    </button>
                  }
                  content={
                    <div className="space-y-2.5">
                      <div className="space-y-1">
                        <div className="font-semibold text-[var(--app-fg)] text-xs">{m.label}</div>
                        <p className="text-[11px] text-[var(--app-fg-muted)] leading-relaxed m-0">{m.description}</p>
                      </div>
                      <dl className="m-0 pt-2 border-t border-[var(--app-border)] space-y-1.5">
                        {m.rows.map((row) => (
                          <div key={row.label} className="flex items-center justify-between gap-3 text-[11px]">
                            <dt className="text-[var(--app-fg-muted)] truncate">{row.label}</dt>
                            <dd className="font-mono font-semibold text-[var(--app-fg)] tabular-nums shrink-0 m-0">
                              {row.value}
                            </dd>
                          </div>
                        ))}
                      </dl>
                    </div>
                  }
                >
                  {({ onPointerEnter, onPointerLeave, triggerNode }) => (
                    <div
                      data-testid={`kpi-card-${m.key}`}
                      onPointerEnter={onPointerEnter}
                      onPointerLeave={onPointerLeave}
                      className="h-full rounded-xl border border-[var(--app-border)] bg-[var(--app-surface-muted)]/35 p-3 sm:px-4 sm:py-3.5 flex items-start justify-between gap-2 sm:gap-3 min-w-0 transition-colors hover:bg-[var(--app-surface-hover)]"
                    >
                      <dl className="min-w-0 flex-1 m-0">
                        <dt className="flex items-center gap-1 text-[11px] sm:text-xs font-medium text-[var(--app-fg-muted)] leading-snug">
                          <span className="line-clamp-2">{m.label}</span>
                          {triggerNode}
                        </dt>
                        <dd
                          className={cn(
                            'text-lg sm:text-2xl font-bold tracking-tight mt-1.5 tabular-nums leading-tight m-0 break-words',
                            m.valueClass,
                          )}
                        >
                          {m.value}
                        </dd>
                      </dl>
                      <span
                        className={cn(
                          'inline-flex h-7 w-7 sm:h-9 sm:w-9 shrink-0 items-center justify-center rounded-lg sm:rounded-xl border',
                          m.iconClass,
                        )}
                        aria-hidden="true"
                      >
                        <Icon className="h-3.5 w-3.5 sm:h-4.5 sm:w-4.5" />
                      </span>
                    </div>
                  )}
                </AppHoverPopover>
              )
            })}
          </div>

          {(summary?.p95_lead_time_sec != null ||
            summary?.p50_wait_time_sec != null ||
            summary?.p95_wait_time_sec != null ||
            summary?.oldest_queued_age_sec != null) && (
            <div
              data-testid="slo-latency-strip"
              className="mt-3 flex flex-wrap items-center gap-2 rounded-xl border border-[var(--app-border)] bg-[var(--app-surface-muted)]/30 px-3 py-2 text-xs"
            >
              <Badge variant="neutral" className="font-mono tabular-nums">
                {t.dashboard.sloP95Lead}: {formatDuration(summary?.p95_lead_time_sec)}
              </Badge>
              <Badge variant="neutral" className="font-mono tabular-nums">
                {t.dashboard.sloWaitP50P95}: {formatDuration(summary?.p50_wait_time_sec)} /{' '}
                {formatDuration(summary?.p95_wait_time_sec)}
              </Badge>
              <Badge
                variant={(summary?.oldest_queued_age_sec ?? 0) >= 3600 ? 'warning' : 'neutral'}
                className="font-mono tabular-nums"
              >
                {t.dashboard.sloOldestQueued}: {formatDuration(summary?.oldest_queued_age_sec)}
              </Badge>
            </div>
          )}

          {(generatedTimeText || observingSinceText) && (
            <div className="mt-3.5 flex flex-wrap items-center justify-between gap-2 text-[11px] text-[var(--app-fg-faint)]">
              <span>{observingSinceText ? `${t.dashboard.observingSince} ${observingSinceText}` : ''}</span>
              {generatedTimeText && (
                <span className="tabular-nums">
                  {t.dashboard.generatedAt} {generatedTimeText}
                </span>
              )}
            </div>
          )}
        </>
      )}
    </DomainCard>
  )
}
