import { useEffect, useState } from 'react'
import { Link } from 'react-router-dom'
import { formatCandidateRef } from '@/lib/refs'
import {
  ArrowRight,
  CheckCircle2,
  Clock,
  ExternalLink,
  GitPullRequest,
  Layers,
  RefreshCw,
  Sliders,
  XCircle,
} from 'lucide-react'
import type { RepoAnalytics, RepoQueueView } from '@/api/client'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { DomainCard } from '@/components/ui/card'
import { EmptyState, Skeleton } from '@/components/ui/controls'
import { StateStepper } from './StateStepper'
import { cn, formatElapsedSince, formatNumber, shortSha } from '@/lib/utils'
import { getMessages } from '@/locales'
import { resolveLocalizedMessage } from '@/locales/runtimeMessages'
import { useUIStore } from '@/stores/uiStore'

interface LiveQueuePreviewCardProps {
  queues: RepoQueueView[]
  repoStats: RepoAnalytics[]
  isLoading: boolean
  canOperate?: boolean
  onReconcile: (fullName: string) => void
  onEject: (target: { full: string; pr: number }) => void
  reconciling: boolean
}

export function LiveQueuePreviewCard({
  queues,
  repoStats,
  isLoading,
  canOperate = true,
  onReconcile,
  onEject,
  reconciling,
}: LiveQueuePreviewCardProps) {
  const locale = useUIStore((s) => s.locale)
  const t = getMessages(locale)
  const [nowMs, setNowMs] = useState(() => Date.now())

  const getActiveBatches = (q: RepoQueueView) =>
    q.active_batches && q.active_batches.length > 0 ? q.active_batches : q.active_batch ? [q.active_batch] : []

  const busyQueues = queues.filter(
    (q) => getActiveBatches(q).length > 0 || Boolean(q.active_head) || q.items.length > 0,
  )
  const hasBusy = busyQueues.length > 0

  useEffect(() => {
    if (!hasBusy) return
    const timer = window.setInterval(() => setNowMs(Date.now()), 1000)
    return () => window.clearInterval(timer)
  }, [hasBusy])

  const mergedByRepo = new Map<string, number>()
  for (const r of repoStats) {
    mergedByRepo.set(r.repo_full_name.toLowerCase(), r.merged_by_queue)
  }

  return (
    <DomainCard
      title={t.dashboard.livePreviewTitle}
      description={t.dashboard.livePreviewDesc}
      icon={GitPullRequest}
      actions={
        <Button variant="outline" size="sm" asChild>
          <Link to="/queues">
            <span>{t.dashboard.openQueuesWorkbench}</span>
            <ArrowRight className="h-3.5 w-3.5" />
          </Link>
        </Button>
      }
    >
      {isLoading ? (
        <div className="space-y-3">
          <Skeleton className="h-24 w-full rounded-xl" />
        </div>
      ) : queues.length === 0 ? (
        <EmptyState
          icon={GitPullRequest}
          title={t.dashboard.noRepos}
          action={
            <Button variant="outline" size="sm" asChild>
              <Link to="/policies">
                <Sliders className="h-3.5 w-3.5" />
                <span>{t.nav.policies}</span>
              </Link>
            </Button>
          }
        />
      ) : hasBusy ? (
        <div className="space-y-3.5">
          {busyQueues.map((q) => (
            <div
              key={q.repo_full_name}
              className="rounded-xl border border-[var(--app-primary-border)] bg-[var(--app-surface)] p-4 space-y-3 shadow-2xs"
            >
              <div className="flex flex-wrap items-center justify-between gap-2">
                <div className="flex items-center flex-wrap gap-2 min-w-0">
                  <span className="font-mono text-sm font-semibold text-[var(--app-fg)] truncate">
                    {q.repo_full_name}
                  </span>
                  {q.pool_name && <Badge variant="neutral">{t.queues.poolBadge.replace('{pool}', q.pool_name)}</Badge>}
                  {q.items.length > 0 && (
                    <Badge variant="info">
                      +{q.items.length} {t.dashboard.waiting}
                    </Badge>
                  )}
                  {q.paused && (
                    <Badge variant="warning" dot>
                      {t.status.paused}
                    </Badge>
                  )}
                </div>
                {canOperate && (
                  <Button
                    size="sm"
                    variant="outline"
                    onClick={() => onReconcile(q.repo_full_name)}
                    disabled={reconciling}
                  >
                    <RefreshCw className={cn('h-3.5 w-3.5', reconciling && 'animate-spin')} />
                    <span>{t.dashboard.reconcile}</span>
                  </Button>
                )}
              </div>

              {getActiveBatches(q).map((batch, _, list) => (
                <div
                  key={batch.id}
                  className="rounded-lg border border-[var(--app-primary-border)] bg-[var(--app-primary-soft)]/35 p-3 space-y-2"
                >
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <div className="flex items-center flex-wrap gap-1.5">
                      <Badge variant="primary">
                        <Layers className="h-3 w-3" />
                        {t.queues.batchTitle.replace('{ref}', formatCandidateRef(batch.id))}
                      </Badge>
                      {(list.length > 1 || (batch.train_position ?? 0) > 0) && (
                        <Badge variant="info">
                          {t.queues.trainSlotBadge.replace('{pos}', String(batch.train_position ?? 0))}
                        </Badge>
                      )}
                      {batch.member_prs.map((n) => (
                        <Badge key={n} variant="neutral">
                          #{n}
                        </Badge>
                      ))}
                    </div>
                    {batch.batch_pr_url && (
                      <a
                        href={batch.batch_pr_url}
                        target="_blank"
                        rel="noreferrer"
                        className="inline-flex items-center gap-1 text-xs text-[var(--app-primary-text)] font-medium hover:underline"
                      >
                        {t.queues.batchPRLink.replace('{pr}', String(batch.batch_pr_number))}
                        <ExternalLink className="h-3.5 w-3.5" />
                      </a>
                    )}
                  </div>
                  <div className="flex flex-wrap items-center justify-between gap-2 text-xs text-[var(--app-fg-muted)]">
                    <span className="font-mono truncate">
                      {resolveLocalizedMessage(
                        batch.last_ci_summary_key,
                        batch.last_ci_summary_params,
                        batch.last_ci_summary || batch.batch_branch,
                        locale,
                      )}
                    </span>
                    <span className="inline-flex items-center gap-1 tabular-nums shrink-0">
                      <Clock className="h-3.5 w-3.5 text-[var(--app-fg-faint)]" />
                      {formatElapsedSince(batch.state_entered_at, nowMs)}
                    </span>
                  </div>
                </div>
              ))}

              {q.active_head && (
                <>
                  <div className="flex flex-col sm:flex-row sm:items-center justify-between gap-2">
                    <div className="flex items-start sm:items-center flex-wrap gap-1.5 sm:gap-2 min-w-0">
                      <Badge variant="primary">#{q.active_head.pr_number}</Badge>
                      {q.active_head.html_url ? (
                        <a
                          href={q.active_head.html_url}
                          target="_blank"
                          rel="noreferrer"
                          className="text-sm font-semibold text-[var(--app-fg)] hover:text-[var(--app-primary-text)] hover:underline line-clamp-2 sm:truncate min-w-0"
                        >
                          {q.active_head.title}
                        </a>
                      ) : (
                        <span className="text-sm font-semibold text-[var(--app-fg)] line-clamp-2 sm:truncate min-w-0">
                          {q.active_head.title}
                        </span>
                      )}
                      <span className="font-mono text-xs text-[var(--app-fg-faint)] shrink-0">
                        {shortSha(q.active_head.head_sha)}
                      </span>
                    </div>
                    {canOperate && (
                      <Button
                        size="sm"
                        variant="danger"
                        className="w-full sm:w-auto shrink-0"
                        onClick={() => onEject({ full: q.repo_full_name, pr: q.active_head!.pr_number })}
                      >
                        <XCircle className="h-3.5 w-3.5" />
                        <span>{t.dashboard.eject}</span>
                      </Button>
                    )}
                  </div>

                  <StateStepper state={q.active_head.state} />

                  <div className="flex flex-wrap items-center justify-between gap-2 pt-2 border-t border-[var(--app-border)]/70 text-xs text-[var(--app-fg-muted)]">
                    <span className="truncate font-mono">
                      {resolveLocalizedMessage(
                        q.active_head.last_ci_summary_key,
                        q.active_head.last_ci_summary_params,
                        q.active_head.last_ci_summary || `${q.active_head.head_branch} → ${q.active_head.base_branch}`,
                        locale,
                      )}
                    </span>
                    <div className="flex items-center gap-3 shrink-0 tabular-nums">
                      <span className="inline-flex items-center gap-1">
                        <Clock className="h-3.5 w-3.5 text-[var(--app-fg-faint)]" />
                        {formatElapsedSince(q.active_head.state_entered_at, nowMs)}
                        {q.active_head.ci_timeout_min ? ` / ${q.active_head.ci_timeout_min}m` : ''}
                      </span>
                      {q.active_head.last_ci_url && (
                        <a
                          href={q.active_head.last_ci_url}
                          target="_blank"
                          rel="noreferrer"
                          className="inline-flex items-center gap-1 text-[var(--app-primary-text)] font-medium hover:underline"
                        >
                          {t.dashboard.viewCI}
                          <ExternalLink className="h-3.5 w-3.5" />
                        </a>
                      )}
                    </div>
                  </div>
                </>
              )}
            </div>
          ))}
        </div>
      ) : (
        <div className="grid grid-cols-1 md:grid-cols-2 gap-3">
          {queues.map((q) => {
            const periodMerged = mergedByRepo.get(q.repo_full_name.toLowerCase()) ?? 0
            return (
              <div
                key={q.repo_full_name}
                className="rounded-xl border border-[var(--app-border)] bg-[var(--app-surface-muted)]/35 px-4 py-3 flex items-center justify-between gap-3"
              >
                <div className="flex items-center gap-3 min-w-0">
                  <span className="inline-flex h-8 w-8 shrink-0 items-center justify-center rounded-lg bg-[var(--app-success-soft)] text-[var(--app-success)]">
                    <CheckCircle2 className="h-4 w-4" />
                  </span>
                  <div className="min-w-0">
                    <div className="font-mono text-xs font-semibold text-[var(--app-fg)] truncate">
                      {q.repo_full_name}
                    </div>
                    <div className="flex items-center flex-wrap gap-1.5 mt-1 text-[11px] text-[var(--app-fg-muted)]">
                      <Badge
                        variant={q.enrollment_mode === 'auto_ready' ? 'info' : 'neutral'}
                        className="text-[10px] px-1.5 py-0"
                      >
                        {q.enrollment_mode === 'auto_ready'
                          ? t.dashboard.enrollmentAutoReady
                          : t.dashboard.enrollmentLabel}
                      </Badge>
                      {q.paused && (
                        <Badge variant="warning" className="text-[10px] px-1.5 py-0">
                          {t.status.paused}
                        </Badge>
                      )}
                      {q.dry_run && (
                        <Badge variant="warning" className="text-[10px] px-1.5 py-0">
                          {t.status.dryRun}
                        </Badge>
                      )}
                      <span className="tabular-nums">
                        {t.dashboard.repoColMerged}: {formatNumber(periodMerged, locale)}
                      </span>
                    </div>
                  </div>
                </div>
                {canOperate && (
                  <Button
                    size="sm"
                    variant="ghost"
                    aria-label={`${t.dashboard.reconcile} ${q.repo_full_name}`}
                    onClick={() => onReconcile(q.repo_full_name)}
                    disabled={reconciling}
                    className="shrink-0"
                  >
                    <RefreshCw className={cn('h-3.5 w-3.5', reconciling && 'animate-spin')} />
                    <span className="hidden sm:inline">{t.dashboard.reconcile}</span>
                  </Button>
                )}
              </div>
            )
          })}
        </div>
      )}
    </DomainCard>
  )
}
