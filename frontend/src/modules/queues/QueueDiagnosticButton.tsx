import { useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { ChevronDown, Clock, ExternalLink, RotateCw } from 'lucide-react'
import { api, type FailedJobSummary } from '@/api/client'
import { resolveApiErrorMessage } from '@/api/clientError'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  AppScrollArea,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
  Skeleton,
} from '@/components/ui/controls'
import { useAuthCapabilities } from '@/lib/useAuthCapabilities'
import { cn, formatDateTime } from '@/lib/utils'
import { useAdaptiveRefetchInterval } from '@/lib/useRealtimeStream'
import { getMessages, type Locale } from '@/locales'
import { resolveLocalizedMessage } from '@/locales/runtimeMessages'
import { useUIStore } from '@/stores/uiStore'

type DiagnosticProps = {
  repo: string
  pr: number
  attemptId?: string
  compact?: boolean
  variant?: 'ghost' | 'outline'
  className?: string
}

export function QueueDiagnosticButton({ repo, pr, attemptId, compact, variant = 'ghost', className }: DiagnosticProps) {
  const locale = useUIStore((s) => s.locale)
  const [open, setOpen] = useState(false)
  const t = getMessages(locale).queues.diagnostics
  return (
    <Dialog open={open} onOpenChange={setOpen}>
      <DialogTrigger asChild>
        <Button type="button" variant={variant} size="sm" className={className} aria-label={`${t.button} #${pr}`}>
          {compact ? `#${pr}` : t.button}
        </Button>
      </DialogTrigger>
      <DialogContent data-testid="queue-diagnostics-dialog">
        <DialogHeader>
          <DialogTitle>{t.button}</DialogTitle>
          <DialogDescription className="break-words">
            {repo} #{pr}
          </DialogDescription>
        </DialogHeader>
        {open && <DiagnosticDetails repo={repo} pr={pr} attemptId={attemptId} locale={locale} />}
      </DialogContent>
    </Dialog>
  )
}

function FailedJobLogCard({
  job,
  showLogsLabel,
  hideLogsLabel,
  noLogTailLabel,
  openLabel,
}: {
  job: FailedJobSummary
  showLogsLabel: string
  hideLogsLabel: string
  noLogTailLabel: string
  openLabel: string
}) {
  const [expanded, setExpanded] = useState(false)
  return (
    <li className="rounded-lg border border-[var(--app-border)] bg-[var(--app-surface-muted)]/40 p-2.5 space-y-2">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex items-center flex-wrap gap-1.5 min-w-0">
          <span className="font-mono text-xs font-semibold text-[var(--app-fg)] break-all">{job.name}</span>
          <Badge variant="danger">{job.conclusion}</Badge>
        </div>
        <div className="flex items-center gap-2 shrink-0">
          {job.url && (
            <a
              href={job.url}
              target="_blank"
              rel="noreferrer"
              className="inline-flex items-center gap-1 text-xs text-[var(--app-primary-text)] hover:underline"
            >
              {openLabel}
              <ExternalLink className="h-3 w-3" />
            </a>
          )}
          <Button
            type="button"
            variant="ghost"
            size="sm"
            aria-expanded={expanded}
            onClick={() => setExpanded((v) => !v)}
          >
            <ChevronDown className={cn('h-3.5 w-3.5 transition-transform', expanded && 'rotate-180')} />
            <span>{expanded ? hideLogsLabel : showLogsLabel}</span>
          </Button>
        </div>
      </div>
      {expanded && (
        <AppScrollArea
          type="hover"
          className="rounded-md border border-[var(--app-border)] bg-[var(--app-surface)]"
          viewportClassName="max-h-56"
        >
          <pre className="p-2.5 font-mono text-xs text-[var(--app-fg-muted)] whitespace-pre-wrap break-all">
            {job.log_tail?.trim() ? job.log_tail : noLogTailLabel}
          </pre>
        </AppScrollArea>
      )}
    </li>
  )
}

function DiagnosticDetails({ repo, pr, attemptId, locale }: DiagnosticProps & { locale: Locale }) {
  const messages = getMessages(locale)
  const t = messages.queues.diagnostics
  const showToast = useUIStore((s) => s.showToast)
  const qc = useQueryClient()
  const { can } = useAuthCapabilities()
  const canOperate = can('queues.operate')
  const [owner, name] = repo.split('/')
  const diagPollMs = useAdaptiveRefetchInterval(5000)
  const { data, error, refetch } = useQuery({
    queryKey: ['queue-item-diagnostics', repo, pr, attemptId],
    queryFn: ({ signal }) => api.getQueueItemDiagnostics(owner, name, pr, attemptId, signal),
    gcTime: 0,
    refetchInterval: attemptId === undefined ? diagPollMs : false,
  })
  const rerunFailedMut = useMutation({
    mutationFn: () => api.rerunFailedItem(owner, name, pr),
    onSuccess: () => {
      showToast('success', t.rerunFailedDone)
      void refetch()
      void qc.invalidateQueries({ queryKey: ['queues'] })
    },
    onError: (e: Error) => showToast('error', resolveApiErrorMessage(e, messages.apiErrors)),
  })
  if (error) {
    return (
      <div className="mt-4 space-y-3">
        <p
          role="alert"
          className="rounded-xl border border-[var(--app-danger-border)] bg-[var(--app-danger-soft)] px-3.5 py-2.5 text-xs text-[var(--app-danger)]"
        >
          {t.failure}
        </p>
        <Button type="button" variant="outline" size="sm" onClick={() => void refetch()}>
          {t.refresh}
        </Button>
      </div>
    )
  }
  if (!data) {
    return <Skeleton className="mt-4 h-24 w-full" />
  }

  const formatDate = (stamp: string) => formatDateTime(stamp, locale)
  const next = t.actions[data.next_action]
  const failedJobs = data.failed_jobs ?? []
  const canRerunFailed = canOperate && attemptId === undefined && data.state === 'WAITING_CI'
  return (
    <div className="mt-4 space-y-4 text-sm">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <p className="font-semibold">{t.reasons[data.reason] ?? t.reasons.unknown}</p>
        {canRerunFailed && (
          <Button
            type="button"
            variant="outline"
            size="sm"
            disabled={rerunFailedMut.isPending}
            onClick={() => rerunFailedMut.mutate()}
          >
            <RotateCw className={cn('h-3.5 w-3.5', rerunFailedMut.isPending && 'animate-spin')} />
            <span>{t.rerunFailed}</span>
          </Button>
        )}
      </div>
      {data.waiting_for_runner && (
        <Badge variant="warning" className="inline-flex items-center gap-1.5">
          <Clock className="h-3.5 w-3.5" />
          <span>{t.waitingForRunner.replace('{seconds}', String(data.queue_wait_sec ?? 0))}</span>
        </Badge>
      )}
      <dl className="space-y-1 text-[var(--app-fg-muted)]">
        <div className="flex flex-wrap gap-x-2">
          <dt>{t.observed}</dt>
          <dd>
            <time dateTime={data.observed_at}>{formatDate(data.observed_at)}</time>
          </dd>
        </div>
        {data.since && (
          <div className="flex flex-wrap gap-x-2">
            <dt>{t.since}</dt>
            <dd>
              <time dateTime={data.since}>{formatDate(data.since)}</time>
            </dd>
          </div>
        )}
        {data.dependencies && (
          <div className="flex flex-wrap gap-x-2">
            <dt>{t.dependencies}</dt>
            <dd>{data.dependencies.map((n) => `#${n}`).join(', ')}</dd>
          </div>
        )}
        {data.candidate_sha && (
          <div className="flex flex-wrap gap-x-2">
            <dt>{t.candidate}</dt>
            <dd className="font-mono break-all">
              {data.candidate_pr_number ? `#${data.candidate_pr_number} ` : ''}
              {data.candidate_sha}
            </dd>
          </div>
        )}
      </dl>
      {failedJobs.length > 0 && (
        <div className="space-y-2 border-t border-[var(--app-border)] pt-3">
          <h3 className="font-medium">{t.failedJobs}</h3>
          <ul className="space-y-2">
            {failedJobs.map((job) => (
              <FailedJobLogCard
                key={`${job.id}-${job.name}`}
                job={job}
                showLogsLabel={t.showLogs}
                hideLogsLabel={t.hideLogs}
                noLogTailLabel={t.noLogTail}
                openLabel={t.open}
              />
            ))}
          </ul>
        </div>
      )}
      {data.evidence.length > 0 && (
        <div className="space-y-2 border-t border-[var(--app-border)] pt-3">
          <h3 className="font-medium">{t.evidence}</h3>
          <ul className="space-y-2">
            {data.evidence.map((entry, index) => (
              <li
                key={`${entry.kind}-${entry.observed_at ?? ''}-${index}`}
                className="space-y-0.5 text-[var(--app-fg-muted)]"
              >
                <p className="break-words">
                  {resolveLocalizedMessage(entry.message_key, entry.message_params, entry.message, locale)}
                </p>
                {entry.observed_at && (
                  <time className="block text-xs" dateTime={entry.observed_at}>
                    {formatDate(entry.observed_at)}
                  </time>
                )}
                {entry.url && (
                  <a
                    href={entry.url}
                    target="_blank"
                    rel="noreferrer"
                    className="inline-flex items-center gap-1 text-[var(--app-primary-text)] hover:underline"
                  >
                    {t.open}
                    <ExternalLink className="h-3.5 w-3.5" />
                  </a>
                )}
              </li>
            ))}
          </ul>
        </div>
      )}
      {next && (
        <div className="space-y-1 border-t border-[var(--app-border)] pt-3">
          <h3 className="font-medium">{t.next}</h3>
          <p>{next}</p>
        </div>
      )}
    </div>
  )
}
