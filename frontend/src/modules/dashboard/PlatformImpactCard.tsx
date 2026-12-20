import { Activity, Clock, GitBranch, GitMerge, LayoutGrid, ShieldAlert, Sparkles, Timer, Zap } from 'lucide-react'
import type { AnalyticsResponse, OverviewResponse } from '@/api/client'
import { Badge } from '@/components/ui/badge'
import { DomainCard } from '@/components/ui/card'
import { Skeleton } from '@/components/ui/controls'
import { cn, formatDateOnly, formatDuration, formatNumber, formatPercent, formatTimeOnly } from '@/lib/utils'
import { getMessages } from '@/locales'
import { useUIStore } from '@/stores/uiStore'

interface PlatformImpactCardProps {
  analytics?: AnalyticsResponse
  overview?: OverviewResponse
  isLoading: boolean
  windowLabel: string
}

export function PlatformImpactCard({ analytics, overview, isLoading, windowLabel }: PlatformImpactCardProps) {
  const locale = useUIStore((s) => s.locale)
  const t = getMessages(locale)
  const summary = analytics?.summary
  const rt = analytics?.runtime

  const activeHeads = overview?.active_heads ?? 0
  const totalQueued = overview?.total_queued ?? 0
  const mainSavedCI = summary?.cancelled_main_ci ?? 0
  const batchSavedCI = summary?.batch_ci_runs_saved ?? 0
  const totalSavedCI = mainSavedCI + batchSavedCI
  const batchesMerged = summary?.batches_merged ?? 0
  const hasBatchROI = (summary?.batches_created ?? 0) > 0 || batchSavedCI > 0

  const metrics = [
    {
      key: 'auto_merged',
      label: t.dashboard.kpiAutoMerged,
      value: formatNumber(summary?.merged_by_queue ?? 0, locale),
      sub: t.dashboard.kpiAutoMergedSub
        .replace('{ext}', formatNumber(summary?.merged_externally ?? 0, locale))
        .replace('{rate}', formatPercent(summary?.automation_rate)),
      icon: GitMerge,
      iconClass: 'bg-[var(--app-success-soft)] text-[var(--app-success)] border-[var(--app-success-border)]',
      valueClass: 'text-[var(--app-success)]',
    },
    {
      key: 'branch_updates',
      label: t.dashboard.kpiBranchUpdates,
      value: formatNumber(summary?.branch_updates ?? 0, locale),
      sub: t.dashboard.kpiBranchUpdatesSub,
      icon: GitBranch,
      iconClass:
        'bg-[var(--app-chart-updates-soft)] text-[var(--app-chart-updates)] border-[var(--app-chart-updates-border)]',
      valueClass: 'text-[var(--app-chart-updates)]',
    },
    {
      key: 'ejected',
      label: t.dashboard.kpiEjected,
      value: formatNumber(summary?.ejected_total ?? 0, locale),
      sub: t.dashboard.kpiEjectedSub.replace('{rate}', formatPercent(summary?.merge_success_rate)),
      icon: ShieldAlert,
      iconClass: 'bg-[var(--app-danger-soft)] text-[var(--app-danger)] border-[var(--app-danger-border)]',
      valueClass: (summary?.ejected_total ?? 0) > 0 ? 'text-[var(--app-danger)]' : 'text-[var(--app-fg)]',
    },
    {
      key: 'saved_ci',
      label: t.dashboard.kpiSavedCI,
      value: formatNumber(totalSavedCI, locale),
      sub: hasBatchROI
        ? t.dashboard.kpiSavedCISubWithBatch
            .replace('{main}', formatNumber(mainSavedCI, locale))
            .replace('{batch}', formatNumber(batchSavedCI, locale))
            .replace('{merged}', formatNumber(batchesMerged, locale))
        : t.dashboard.kpiSavedCISub,
      icon: Zap,
      iconClass: 'bg-[var(--app-warning-soft)] text-[var(--app-warning)] border-[var(--app-warning-border)]',
      valueClass: totalSavedCI > 0 ? 'text-[var(--app-warning)]' : 'text-[var(--app-fg)]',
    },
    {
      key: 'live_load',
      label: t.dashboard.kpiLiveLoad,
      value: `${activeHeads} / ${totalQueued}`,
      sub: t.dashboard.kpiLiveLoadSub
        .replace('{managed}', formatNumber(rt?.managed_repos ?? overview?.managed_repos ?? 0, locale))
        .replace('{paused}', formatNumber(rt?.paused_repos ?? 0, locale)),
      icon: Activity,
      iconClass: 'bg-[var(--app-info-soft)] text-[var(--app-info)] border-[var(--app-info-border)]',
      valueClass: activeHeads > 0 ? 'text-[var(--app-primary-text)]' : 'text-[var(--app-fg)]',
    },
    {
      key: 'lead_time',
      label: t.dashboard.kpiLeadTime,
      value: formatDuration(summary?.avg_lead_time_sec),
      sub: t.dashboard.kpiLeadTimeSub
        .replace('{p50}', formatDuration(summary?.p50_lead_time_sec))
        .replace('{samples}', formatNumber(summary?.lead_time_samples ?? 0, locale)),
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
      sub: t.dashboard.kpiWaitVsCISub
        .replace('{wait}', formatDuration(summary?.avg_wait_time_sec))
        .replace('{ci}', formatDuration(summary?.avg_ci_time_sec)),
      icon: Timer,
      iconClass: 'bg-[var(--app-surface-muted)] text-[var(--app-fg-muted)] border-[var(--app-border)]',
      valueClass: 'text-[var(--app-fg)]',
    },
    {
      key: 'automated_actions',
      label: t.dashboard.kpiAutomatedActions,
      value: formatNumber(summary?.automated_actions ?? 0, locale),
      sub: t.dashboard.kpiAutomatedActionsSub,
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
        <div className="grid grid-cols-2 xl:grid-cols-4 gap-2.5 sm:gap-3.5">
          {Array.from({ length: 8 }).map((_, i) => (
            <Skeleton key={i} className="h-[88px] w-full rounded-xl" />
          ))}
        </div>
      ) : (
        <>
          <div className="grid grid-cols-2 xl:grid-cols-4 gap-2.5 sm:gap-3.5">
            {metrics.map((m) => {
              const Icon = m.icon
              return (
                <div
                  key={m.key}
                  className="rounded-xl border border-[var(--app-border)] bg-[var(--app-surface-muted)]/35 p-3 sm:px-4 sm:py-3.5 flex items-start justify-between gap-2 sm:gap-3 min-w-0 transition-colors hover:bg-[var(--app-surface-hover)]"
                >
                  <dl className="min-w-0 flex-1 m-0">
                    <dt className="text-[11px] sm:text-xs font-medium text-[var(--app-fg-muted)] leading-snug line-clamp-2">
                      {m.label}
                    </dt>
                    <dd
                      className={cn(
                        'text-lg sm:text-2xl font-bold tracking-tight mt-1.5 tabular-nums leading-tight m-0 break-words',
                        m.valueClass,
                      )}
                    >
                      {m.value}
                    </dd>
                    <dd
                      className="text-[11px] text-[var(--app-fg-faint)] mt-1.5 leading-snug line-clamp-2 m-0"
                      title={m.sub}
                    >
                      {m.sub}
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
              )
            })}
          </div>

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
