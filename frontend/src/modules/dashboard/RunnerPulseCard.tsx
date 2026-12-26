import { Activity, AlertTriangle, Info } from 'lucide-react'
import type { RunnerProbeScope, RunnerTopologyResponse } from '@/api/client'
import { Badge } from '@/components/ui/badge'
import { DomainCard } from '@/components/ui/card'
import { AppHoverPopover, Skeleton } from '@/components/ui/controls'
import { cn, formatDuration, formatNumber, formatRelativeTime } from '@/lib/utils'
import { getMessages } from '@/locales'
import { useUIStore } from '@/stores/uiStore'

interface RunnerPulseCardProps {
  topology?: RunnerTopologyResponse
  isLoading: boolean
}

function scopeBadgeMeta(
  scope: RunnerProbeScope,
  t: ReturnType<typeof getMessages>,
): { label: string; variant: 'success' | 'info' | 'warning' | 'neutral' } {
  switch (scope) {
    case 'admin':
      return { label: t.dashboard.runnerPulseScopeAdmin, variant: 'success' }
    case 'org_repo':
      return { label: t.dashboard.runnerPulseScopeOrgRepo, variant: 'info' }
    case 'repo_jobs_only':
      return { label: t.dashboard.runnerPulseScopeJobsOnly, variant: 'warning' }
    default:
      return { label: t.dashboard.runnerPulseScopeUnavailable, variant: 'neutral' }
  }
}

export function RunnerPulseCard({ topology, isLoading }: RunnerPulseCardProps) {
  const locale = useUIStore((s) => s.locale)
  const t = getMessages(locale)
  const scope = topology?.probe_scope ?? 'unavailable'
  const scopeBadge = scopeBadgeMeta(scope, t)
  const isObservedOnly = scope === 'repo_jobs_only'
  const labelBacklogs = topology?.label_backlogs ?? []
  const allRunners = topology?.runners ?? []
  const visibleRunners = allRunners.slice(0, 4)
  const hiddenRunnerCount = Math.max(0, allRunners.length - visibleRunners.length)

  return (
    <DomainCard
      title={t.dashboard.runnerPulseTitle}
      description={t.dashboard.runnerPulseDesc}
      icon={Activity}
      actions={
        <div className="flex flex-wrap items-center gap-1.5">
          {(topology?.stale_count ?? 0) > 0 && (
            <Badge variant="warning" data-testid="runner-stale-badge">
              <AlertTriangle className="h-3 w-3" aria-hidden="true" />
              <span>{t.dashboard.runnerPulseStaleBadge.replace('{count}', String(topology?.stale_count ?? 0))}</span>
            </Badge>
          )}
          <Badge variant={scopeBadge.variant}>{scopeBadge.label}</Badge>
        </div>
      }
    >
      {isLoading && !topology ? (
        <div className="grid grid-cols-2 gap-2.5">
          <Skeleton className="h-16 w-full rounded-xl" />
          <Skeleton className="h-16 w-full rounded-xl" />
          <Skeleton className="h-16 w-full rounded-xl" />
          <Skeleton className="h-16 w-full rounded-xl" />
        </div>
      ) : scope === 'unavailable' ? (
        <p className="text-xs text-[var(--app-fg-muted)] leading-relaxed m-0">{t.dashboard.runnerPulseUnavailable}</p>
      ) : (
        <div className="space-y-3" data-testid="runner-pulse-card">
          <div className="grid grid-cols-2 gap-2.5">
            <div className="rounded-xl border border-[var(--app-border)] bg-[var(--app-surface-muted)]/40 px-3 py-2.5">
              <div className="text-[11px] text-[var(--app-fg-muted)]">
                {isObservedOnly ? t.dashboard.runnerPulseObserved : t.dashboard.runnerPulseOnline}
              </div>
              <div
                className={cn(
                  'mt-1 text-lg font-bold tabular-nums',
                  (topology?.online_count ?? 0) > 0 ? 'text-[var(--app-success)]' : 'text-[var(--app-danger)]',
                )}
              >
                {formatNumber(topology?.online_count ?? 0, locale)}
                {!isObservedOnly && (topology?.offline_count ?? 0) > 0 && (
                  <span className="ml-1 text-xs font-normal text-[var(--app-fg-faint)]">
                    / {formatNumber((topology?.online_count ?? 0) + (topology?.offline_count ?? 0), locale)}
                  </span>
                )}
              </div>
            </div>

            <div className="rounded-xl border border-[var(--app-border)] bg-[var(--app-surface-muted)]/40 px-3 py-2.5">
              <div className="text-[11px] text-[var(--app-fg-muted)]">{t.dashboard.runnerPulseWaiting}</div>
              <div
                className={cn(
                  'mt-1 text-lg font-bold tabular-nums',
                  (topology?.waiting_jobs_total ?? 0) > 0 ? 'text-[var(--app-warning)]' : 'text-[var(--app-fg)]',
                )}
              >
                {formatNumber(topology?.waiting_jobs_total ?? 0, locale)}
              </div>
            </div>

            <div className="rounded-xl border border-[var(--app-border)] bg-[var(--app-surface-muted)]/40 px-3 py-2.5">
              <div className="text-[11px] text-[var(--app-fg-muted)]">{t.dashboard.runnerPulseRunning}</div>
              <div
                className={cn(
                  'mt-1 text-lg font-bold tabular-nums',
                  (topology?.running_jobs_total ?? 0) > 0 ? 'text-[var(--app-primary-text)]' : 'text-[var(--app-fg)]',
                )}
              >
                {formatNumber(topology?.running_jobs_total ?? 0, locale)}
              </div>
            </div>

            <div className="rounded-xl border border-[var(--app-border)] bg-[var(--app-surface-muted)]/40 px-3 py-2.5">
              <div className="text-[11px] text-[var(--app-fg-muted)]">{t.dashboard.runnerPulseMaxWait}</div>
              <div className="mt-1 text-lg font-bold tabular-nums text-[var(--app-fg)]">
                {formatDuration(topology?.max_wait_sec ?? 0)}
              </div>
            </div>
          </div>

          {visibleRunners.length > 0 && (
            <div className="space-y-1.5">
              {visibleRunners.map((r) => {
                const isObservedUnverified = !r.online && (r.observed_only || r.status === 'unverified')
                const variant = r.online ? (r.busy ? 'warning' : 'success') : r.stale ? 'danger' : 'neutral'
                const label = r.online
                  ? r.busy
                    ? t.dashboard.runnerPulseBusy
                    : t.dashboard.runnerPulseIdle
                  : isObservedUnverified
                    ? t.dashboard.runnerPulseUnverified
                    : r.stale
                      ? t.dashboard.runnerPulseStale
                      : t.dashboard.runnerPulseOffline
                return (
                  <div
                    key={`${r.id}-${r.name}`}
                    className="flex items-center justify-between gap-2 rounded-lg border border-[var(--app-border)]/80 bg-[var(--app-surface-muted)]/30 px-2.5 py-1.5 text-xs"
                  >
                    <div className="flex items-center gap-1.5 min-w-0">
                      <span className="font-mono font-medium text-[var(--app-fg)] truncate">{r.name}</span>
                      {r.observed_only && (
                        <Badge variant="neutral" className="text-[10px] px-1.5 py-0">
                          {t.dashboard.runnerPulseObservedTag}
                        </Badge>
                      )}
                    </div>
                    <Badge variant={variant} dot className="shrink-0 text-[11px]">
                      {label}
                    </Badge>
                  </div>
                )
              })}
              {hiddenRunnerCount > 0 && (
                <div className="flex justify-end">
                  <Badge variant="neutral" className="font-mono text-[10px] px-1.5 py-0">
                    +{hiddenRunnerCount}
                  </Badge>
                </div>
              )}
            </div>
          )}

          <div className="flex flex-wrap items-center justify-between gap-2 pt-1 border-t border-[var(--app-border)]/70 text-[11px] text-[var(--app-fg-faint)]">
            <AppHoverPopover
              side="top"
              align="start"
              testId="runner-label-breakdown-popover"
              trigger={
                <button
                  type="button"
                  aria-label={t.dashboard.runnerPulseLabelBreakdownAria}
                  className="inline-flex min-h-9 sm:min-h-7 items-center gap-1 rounded-md px-1.5 py-0.5 text-xs font-medium text-[var(--app-primary-text)] hover:bg-[var(--app-surface-muted)] cursor-pointer transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--app-ring)]"
                >
                  <Info className="h-3.5 w-3.5" aria-hidden="true" />
                  <span>
                    {t.dashboard.runnerPulseLabelBreakdown} ({labelBacklogs.length})
                  </span>
                </button>
              }
              content={
                <div className="space-y-2">
                  <div className="font-semibold text-[var(--app-fg)] text-xs">
                    {t.dashboard.runnerPulseLabelBreakdown}
                  </div>
                  {labelBacklogs.length === 0 ? (
                    <p className="text-[11px] text-[var(--app-fg-muted)] m-0">{t.dashboard.runnerPulseNoLabels}</p>
                  ) : (
                    <dl className="m-0 space-y-1.5">
                      {labelBacklogs.map((lb) => (
                        <div
                          key={lb.label}
                          className="flex items-center justify-between gap-2 border-t border-[var(--app-border)]/60 pt-1.5 first:border-t-0 first:pt-0 text-[11px]"
                        >
                          <dt className="font-mono text-[var(--app-fg)] truncate">{lb.label}</dt>
                          <dd className="font-mono tabular-nums text-[var(--app-fg-muted)] shrink-0 m-0">
                            {lb.online_runners}↑ · {lb.waiting_jobs}
                            {t.dashboard.runnerPulseWaitingShort} / {lb.running_jobs}
                            {t.dashboard.runnerPulseRunningShort}
                            {lb.max_wait_sec > 0 ? ` · ${formatDuration(lb.max_wait_sec)}` : ''}
                          </dd>
                        </div>
                      ))}
                    </dl>
                  )}
                </div>
              }
            />
            {topology?.observed_at && (
              <span className="tabular-nums">
                {t.dashboard.runnerPulseObservedAt} {formatRelativeTime(topology.observed_at, locale)}
              </span>
            )}
          </div>
        </div>
      )}
    </DomainCard>
  )
}
