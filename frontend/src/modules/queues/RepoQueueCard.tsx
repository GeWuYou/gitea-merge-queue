import {
  ArrowUp,
  CheckCircle2,
  Clock,
  ExternalLink,
  GitBranch,
  Layers,
  Pause,
  Play,
  RefreshCw,
  XCircle,
} from 'lucide-react'
import type { RepoQueueView } from '@/api/client'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { formatCandidateRef } from '@/lib/refs'
import { cn, formatDuration, formatElapsedSince, formatRelativeTime, shortSha } from '@/lib/utils'
import { getMessages, type Locale } from '@/locales'
import { resolveLocalizedMessage } from '@/locales/runtimeMessages'
import { StateStepper } from '@/modules/dashboard/StateStepper'
import { QueueDiagnosticButton } from './QueueDiagnosticButton'

export function getActiveBatches(item: RepoQueueView) {
  return item.active_batches && item.active_batches.length > 0
    ? item.active_batches
    : item.active_batch
      ? [item.active_batch]
      : []
}

export function isRepoQueueActive(item: RepoQueueView): boolean {
  return getActiveBatches(item).length > 0 || Boolean(item.active_head) || item.items.length > 0
}

function LaneBadge({ lane, template }: { lane?: string; template: string }) {
  if (!lane) return null
  return (
    <Badge variant={lane === 'shared' ? 'warning' : 'neutral'} className="font-mono">
      {template.replace('{lane}', lane)}
    </Badge>
  )
}

function StageElapsedFooter({
  summary,
  stateEnteredAt,
  ciTimeoutMin,
  ciUrl,
  updatedAt,
  nowMs,
  locale,
}: {
  summary: string
  stateEnteredAt?: string
  ciTimeoutMin?: number
  ciUrl?: string
  updatedAt?: string
  nowMs: number
  locale: Locale
}) {
  const t = getMessages(locale)
  return (
    <div className="flex flex-wrap items-center justify-between gap-x-3 gap-y-2 pt-2 border-t border-[var(--app-border)]/70 text-xs text-[var(--app-fg-muted)] min-w-0">
      <span className="min-w-0 max-w-full font-mono break-words line-clamp-2 sm:truncate">{summary}</span>
      <div className="flex min-w-0 max-w-full items-center flex-wrap gap-x-3 gap-y-1.5 tabular-nums">
        <span className="inline-flex flex-wrap items-center gap-1 min-w-0">
          <Clock className="h-3.5 w-3.5 text-[var(--app-fg-faint)] shrink-0" />
          <span>{t.queues.stageElapsed}:</span>
          <strong className="text-[var(--app-fg)]">{formatElapsedSince(stateEnteredAt, nowMs)}</strong>
          {Boolean(ciTimeoutMin) && (
            <span className="text-[var(--app-fg-faint)]">
              ({t.queues.timeoutLimit} {ciTimeoutMin}m)
            </span>
          )}
        </span>
        {ciUrl && (
          <a
            href={ciUrl}
            target="_blank"
            rel="noreferrer"
            className="inline-flex items-center gap-1 text-[var(--app-primary-text)] font-medium hover:underline whitespace-nowrap"
          >
            {t.dashboard.viewCI}
            <ExternalLink className="h-3.5 w-3.5 shrink-0" />
          </a>
        )}
        {updatedAt && <span className="whitespace-nowrap">{formatRelativeTime(updatedAt, locale)}</span>}
      </div>
    </div>
  )
}

export interface RepoQueueCardProps {
  queue: RepoQueueView
  avgLeadSec?: number
  nowMs: number
  locale: Locale
  canOperate: boolean
  reconcilePending: boolean
  pausePending?: boolean
  promotePending?: boolean
  onReconcile: (full: string) => void
  onTogglePause: (full: string, paused: boolean) => void
  onPromote: (full: string, pr: number) => void
  onEject: (target: { full: string; pr: number }) => void
  onAbortBatch: (full: string) => void
}

export function RepoQueueCard({
  queue: q,
  avgLeadSec,
  nowMs,
  locale,
  canOperate,
  reconcilePending,
  pausePending = false,
  promotePending = false,
  onReconcile,
  onTogglePause,
  onPromote,
  onEject,
  onAbortBatch,
}: RepoQueueCardProps) {
  const t = getMessages(locale)
  const activeBatches = getActiveBatches(q)

  return (
    <div className="rounded-xl border border-[var(--app-border)] bg-[var(--app-surface-muted)]/35 overflow-hidden">
      <div className="flex flex-col sm:flex-row sm:items-center justify-between gap-2.5 px-3 sm:px-4 py-2.5 sm:py-3.5 bg-[var(--app-surface)] border-b border-[var(--app-border)]">
        <div className="flex items-center flex-wrap gap-1.5 sm:gap-2 min-w-0">
          <span className="font-mono text-sm font-semibold text-[var(--app-fg)] break-all sm:truncate">
            {q.repo_full_name}
          </span>
          {q.pool_name && <Badge variant="neutral">{t.queues.poolBadge.replace('{pool}', q.pool_name)}</Badge>}
          <Badge variant={q.enrollment_mode === 'auto_ready' ? 'info' : 'neutral'}>
            {q.enrollment_mode === 'auto_ready' ? t.dashboard.enrollmentAutoReady : t.dashboard.enrollmentLabel}
          </Badge>
          {q.batch_enabled && (
            <Badge variant="primary">
              <Layers className="h-3 w-3" />
              {t.queues.batchBadge}
            </Badge>
          )}
          {q.paused && (
            <Badge variant="warning" dot>
              {t.status.paused}
            </Badge>
          )}
          {q.dry_run && <Badge variant="warning">{t.status.dryRun}</Badge>}
        </div>
        {canOperate && (
          <div className="grid grid-cols-2 sm:flex sm:items-center gap-2 shrink-0">
            <Button
              size="sm"
              variant="outline"
              onClick={() => onReconcile(q.repo_full_name)}
              disabled={reconcilePending}
            >
              <RefreshCw className={cn('h-3.5 w-3.5', reconcilePending && 'animate-spin')} />
              <span>{t.dashboard.reconcile}</span>
            </Button>
            <Button
              size="sm"
              variant={q.paused ? 'default' : 'secondary'}
              onClick={() => onTogglePause(q.repo_full_name, q.paused)}
              disabled={pausePending}
            >
              {q.paused ? <Play className="h-3.5 w-3.5" /> : <Pause className="h-3.5 w-3.5" />}
              <span>{q.paused ? t.dashboard.resume : t.dashboard.pause}</span>
            </Button>
          </div>
        )}
      </div>

      <div className="p-2 sm:p-3 space-y-2.5 sm:space-y-4">
        {q.active_head && (
          <div className="rounded-xl border border-[var(--app-primary-border)] bg-[var(--app-surface)] p-2.5 sm:p-4 space-y-3 shadow-2xs">
            <div className="flex flex-col sm:flex-row sm:items-center justify-between gap-2.5">
              <div className="flex items-start sm:items-center flex-wrap gap-1.5 sm:gap-2 min-w-0">
                <Badge variant="primary">#{q.active_head.pr_number}</Badge>
                <LaneBadge lane={q.active_head.lane} template={t.queues.laneBadge} />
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
                <span className="font-mono text-xs text-[var(--app-fg-faint)]">{shortSha(q.active_head.head_sha)}</span>
                {(q.active_head.branch_update_count ?? 0) > 0 && (
                  <Badge variant="info">
                    <GitBranch className="h-3 w-3" />
                    {t.queues.branchUpdatesBadge.replace('{count}', String(q.active_head.branch_update_count))}
                  </Badge>
                )}
              </div>
              <div className="flex flex-wrap gap-2">
                <QueueDiagnosticButton repo={q.repo_full_name} pr={q.active_head.pr_number} />
                {canOperate && (
                  <Button
                    size="sm"
                    variant="danger"
                    onClick={() => onEject({ full: q.repo_full_name, pr: q.active_head!.pr_number })}
                  >
                    <XCircle className="h-3.5 w-3.5" />
                    <span>{t.dashboard.eject}</span>
                  </Button>
                )}
              </div>
            </div>

            <StateStepper state={q.active_head.state} />

            <StageElapsedFooter
              summary={resolveLocalizedMessage(
                q.active_head.last_ci_summary_key,
                q.active_head.last_ci_summary_params,
                q.active_head.last_ci_summary || `${q.active_head.head_branch} → ${q.active_head.base_branch}`,
                locale,
              )}
              stateEnteredAt={q.active_head.state_entered_at}
              ciTimeoutMin={q.active_head.ci_timeout_min}
              ciUrl={q.active_head.last_ci_url}
              updatedAt={q.active_head.updated_at}
              nowMs={nowMs}
              locale={locale}
            />
          </div>
        )}

        {activeBatches.map((batch, idx, list) => (
          <div
            key={batch.id}
            className="rounded-xl border border-[var(--app-primary-border)] bg-[var(--app-surface)] p-2.5 sm:p-4 space-y-3 shadow-2xs"
          >
            <div className="flex flex-col sm:flex-row sm:items-center justify-between gap-2.5">
              <div className="flex items-start sm:items-center flex-wrap gap-1.5 sm:gap-2 min-w-0">
                <Badge variant="primary">
                  <Layers className="h-3 w-3" />
                  {t.queues.batchTitle.replace('{ref}', formatCandidateRef(batch.id))}
                </Badge>
                <LaneBadge lane={batch.lane} template={t.queues.laneBadge} />
                {(list.length > 1 || (batch.train_position ?? 0) > 0) && (
                  <Badge variant="info">
                    {t.queues.trainSlotBadge.replace('{pos}', String(batch.train_position ?? 0))}
                  </Badge>
                )}
                <span className="font-mono text-xs text-[var(--app-fg-muted)] break-all">
                  {batch.batch_branch} → {batch.base_branch}
                </span>
                <span className="font-mono text-xs text-[var(--app-fg-faint)]">{shortSha(batch.batch_head_sha)}</span>
                {batch.batch_pr_url && (
                  <a
                    href={batch.batch_pr_url}
                    target="_blank"
                    rel="noreferrer"
                    className="inline-flex items-center gap-1 text-xs font-medium text-[var(--app-primary-text)] hover:underline"
                  >
                    {t.queues.batchPRLink.replace('{pr}', String(batch.batch_pr_number))}
                    <ExternalLink className="h-3.5 w-3.5" />
                  </a>
                )}
              </div>
              {canOperate && idx === 0 && (
                <Button
                  size="sm"
                  variant="danger"
                  className="w-full sm:w-auto shrink-0"
                  onClick={() => onAbortBatch(q.repo_full_name)}
                >
                  <XCircle className="h-3.5 w-3.5" />
                  <span>{t.queues.batchAbort}</span>
                </Button>
              )}
            </div>

            <div className="flex items-center flex-wrap gap-1.5 text-xs">
              <span className="text-[var(--app-fg-muted)]">{t.queues.batchMembers}:</span>
              {batch.member_prs.map((n) => (
                <QueueDiagnosticButton key={n} repo={q.repo_full_name} pr={n} compact />
              ))}
            </div>

            <StateStepper state={batch.state === 'MERGING' ? 'MERGING' : 'WAITING_CI'} />

            <StageElapsedFooter
              summary={resolveLocalizedMessage(
                batch.last_ci_summary_key,
                batch.last_ci_summary_params,
                batch.last_ci_summary || batch.batch_branch,
                locale,
              )}
              stateEnteredAt={batch.state_entered_at}
              ciTimeoutMin={batch.ci_timeout_min}
              ciUrl={batch.last_ci_url}
              nowMs={nowMs}
              locale={locale}
            />
          </div>
        ))}

        {!q.active_head && activeBatches.length === 0 && (
          <div className="rounded-xl border border-[var(--app-border)] bg-[var(--app-surface)] px-3 sm:px-4 py-3 sm:py-3.5 flex flex-wrap items-center justify-between gap-3">
            <div className="flex items-center gap-3 min-w-0">
              <span className="inline-flex h-8 w-8 shrink-0 items-center justify-center rounded-lg bg-[var(--app-success-soft)] text-[var(--app-success)]">
                <CheckCircle2 className="h-4 w-4" />
              </span>
              <div className="min-w-0">
                <div className="text-sm font-medium text-[var(--app-fg)]">{t.dashboard.noActive}</div>
                <div className="text-xs text-[var(--app-fg-muted)]">
                  {q.enrollment_mode === 'auto_ready' ? t.dashboard.idleHintAutoReady : t.dashboard.idleHint}
                </div>
              </div>
            </div>
          </div>
        )}

        {q.items.length > 0 && (
          <div className="space-y-2">
            <div className="text-xs font-semibold text-[var(--app-fg-muted)]">
              {t.dashboard.waitingQueue} ({q.items.length})
            </div>
            <div className="divide-y divide-[var(--app-border)] rounded-xl border border-[var(--app-border)] bg-[var(--app-surface)] overflow-hidden">
              {q.items.map((item, idx) => {
                const position = idx + (q.active_head ? 1 : 0)
                const etaSec = avgLeadSec && position > 0 ? Math.round(avgLeadSec * position) : null
                return (
                  <div
                    key={item.id}
                    className="px-2.5 sm:px-4 py-2.5 sm:py-3 flex flex-col sm:flex-row sm:items-center justify-between gap-2.5 text-sm hover:bg-[var(--app-surface-hover)] transition-colors"
                  >
                    <div className="flex items-start sm:items-center flex-wrap gap-1.5 sm:gap-2 min-w-0">
                      <Badge variant={item.state === 'WAITING_DEP' ? 'warning' : 'neutral'}>#{item.pr_number}</Badge>
                      <LaneBadge lane={item.lane} template={t.queues.laneBadge} />
                      {item.html_url ? (
                        <a
                          href={item.html_url}
                          target="_blank"
                          rel="noreferrer"
                          className="font-medium text-[var(--app-fg)] hover:text-[var(--app-primary-text)] hover:underline line-clamp-2 sm:truncate min-w-0"
                        >
                          {item.title}
                        </a>
                      ) : (
                        <span className="font-medium text-[var(--app-fg)] line-clamp-2 sm:truncate min-w-0">
                          {item.title}
                        </span>
                      )}
                      {item.priority_label && <Badge variant="info">{item.priority_label}</Badge>}
                      {(item.depends_on?.length ?? 0) > 0 && (
                        <Badge variant="warning">
                          {t.dashboard.dependsOn}: {item.depends_on!.map((d) => `#${d}`).join(', ')}
                        </Badge>
                      )}
                      {etaSec && (
                        <span className="text-[11px] text-[var(--app-fg-faint)] tabular-nums">
                          · {t.queues.etaPrefix} ~{formatDuration(etaSec)}
                        </span>
                      )}
                    </div>
                    <div className="flex flex-wrap items-center sm:justify-end gap-1.5 pt-1 sm:pt-0 border-t sm:border-t-0 border-[var(--app-border)]/60">
                      <span className="font-mono text-xs text-[var(--app-fg-faint)] mr-1">
                        {t.queues.weightPrefix.replace('{weight}', String(item.priority_weight))}
                      </span>
                      <QueueDiagnosticButton repo={q.repo_full_name} pr={item.pr_number} />
                      {canOperate && (
                        <div className="flex items-center gap-1.5">
                          <Button
                            size="sm"
                            variant="ghost"
                            disabled={promotePending}
                            onClick={() => onPromote(q.repo_full_name, item.pr_number)}
                          >
                            <ArrowUp className="h-3.5 w-3.5" />
                            <span>{t.dashboard.promote}</span>
                          </Button>
                          <Button
                            size="iconSm"
                            variant="ghost"
                            className="h-9 w-9 sm:h-8 sm:w-8"
                            aria-label={`${t.dashboard.eject} #${item.pr_number}`}
                            onClick={() => onEject({ full: q.repo_full_name, pr: item.pr_number })}
                          >
                            <XCircle className="h-4 w-4 text-[var(--app-danger)]" />
                          </Button>
                        </div>
                      )}
                    </div>
                  </div>
                )
              })}
            </div>
          </div>
        )}
      </div>
    </div>
  )
}
