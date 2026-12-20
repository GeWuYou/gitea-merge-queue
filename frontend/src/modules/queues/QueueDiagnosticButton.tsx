import { useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { ExternalLink } from 'lucide-react'
import { api } from '@/api/client'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
  Skeleton,
} from '@/components/ui/controls'
import { formatDateTime } from '@/lib/utils'
import { useAdaptiveRefetchInterval } from '@/lib/useRealtimeStream'
import { getMessages, type Locale } from '@/locales'
import { resolveLocalizedMessage } from '@/locales/runtimeMessages'
import { useUIStore } from '@/stores/uiStore'

type DiagnosticProps = {
  repo: string
  pr: number
  attemptId?: string
  compact?: boolean
}

export function QueueDiagnosticButton({ repo, pr, attemptId, compact }: DiagnosticProps) {
  const locale = useUIStore((s) => s.locale)
  const [open, setOpen] = useState(false)
  const t = getMessages(locale).queues.diagnostics
  return (
    <Dialog open={open} onOpenChange={setOpen}>
      <DialogTrigger asChild>
        <Button type="button" variant="ghost" size="sm" aria-label={`${t.button} #${pr}`}>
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

function DiagnosticDetails({ repo, pr, attemptId, locale }: DiagnosticProps & { locale: Locale }) {
  const t = getMessages(locale).queues.diagnostics
  const [owner, name] = repo.split('/')
  const diagPollMs = useAdaptiveRefetchInterval(5000)
  const { data, error, refetch } = useQuery({
    queryKey: ['queue-item-diagnostics', repo, pr, attemptId],
    queryFn: ({ signal }) => api.getQueueItemDiagnostics(owner, name, pr, attemptId, signal),
    gcTime: 0,
    refetchInterval: attemptId === undefined ? diagPollMs : false,
  })
  if (error) {
    return (
      <div className="mt-4 space-y-3">
        <p role="alert" className="text-sm">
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
  return (
    <div className="mt-4 space-y-4 text-sm">
      <p className="font-semibold">{t.reasons[data.reason] ?? t.reasons.unknown}</p>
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
