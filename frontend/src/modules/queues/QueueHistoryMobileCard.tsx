import type { ReactNode } from 'react'
import { ExternalLink, RotateCcw } from 'lucide-react'
import type { QueueHistoryItem } from '@/api/client'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { cn, formatDateTime, formatDuration, formatRelativeTime, shortSha } from '@/lib/utils'
import { getMessages, type Locale } from '@/locales'
import { resolveLocalizedMessage } from '@/locales/runtimeMessages'
import { QueueDiagnosticButton } from './QueueDiagnosticButton'

export function PrTitleLink({ url, title, className }: { url?: string; title: string; className: string }) {
  return url ? (
    <a
      href={url}
      target="_blank"
      rel="noreferrer"
      className={cn(className, 'hover:text-[var(--app-primary-text)] hover:underline')}
    >
      {title}
    </a>
  ) : (
    <span className={className}>{title}</span>
  )
}

interface QueueHistoryMobileCardProps {
  item: QueueHistoryItem
  locale: Locale
  canOperate: boolean
  retryPending: boolean
  renderOutcomeBadges: (item: QueueHistoryItem) => ReactNode
  onRetry: (item: QueueHistoryItem) => void
}

export function QueueHistoryMobileCard({
  item,
  locale,
  canOperate,
  retryPending,
  renderOutcomeBadges,
  onRetry,
}: QueueHistoryMobileCardProps) {
  const t = getMessages(locale)
  const hasCi = Boolean(item.last_ci_url)
  const hasRetry = canOperate && item.state === 'EJECTED'
  const actionCount = 1 + (hasCi ? 1 : 0) + (hasRetry ? 1 : 0)

  return (
    <article className="rounded-xl border border-[var(--app-border)] bg-[var(--app-surface-muted)]/35 p-3.5 space-y-2.5">
      <div className="space-y-1">
        <div className="flex items-start gap-2 min-w-0">
          <Badge variant="neutral" className="shrink-0 mt-0.5">
            #{item.pr_number}
          </Badge>
          <PrTitleLink
            url={item.html_url}
            title={item.title}
            className="text-sm font-semibold text-[var(--app-fg)] line-clamp-2 min-w-0"
          />
        </div>
        <div className="flex items-center flex-wrap gap-x-2 gap-y-0.5 text-[11px] text-[var(--app-fg-faint)] font-mono">
          <span className="break-all">{item.repo_full_name}</span>
          <span>· {shortSha(item.head_sha)}</span>
          {item.author && <span>· @{item.author}</span>}
        </div>
      </div>

      {renderOutcomeBadges(item)}

      {item.last_error && (
        <p className="text-xs text-[var(--app-fg-muted)] line-clamp-2 break-words leading-relaxed">
          {resolveLocalizedMessage(item.last_error_key, item.last_error_params, item.last_error, locale)}
        </p>
      )}

      <div className="grid grid-cols-3 gap-2 rounded-lg border border-[var(--app-border)] bg-[var(--app-surface)] px-2.5 py-2 text-xs">
        <div>
          <div className="text-[10px] text-[var(--app-fg-faint)]">{t.queues.historyColDuration}</div>
          <div className="font-semibold tabular-nums text-[var(--app-fg)]">{formatDuration(item.lead_time_sec)}</div>
          {(item.wait_time_sec != null || item.ci_time_sec != null) && (
            <div className="text-[10px] text-[var(--app-fg-faint)] tabular-nums truncate">
              {t.queues.stageWaitShort} {formatDuration(item.wait_time_sec)} · {t.queues.stageCIShort}{' '}
              {formatDuration(item.ci_time_sec)}
            </div>
          )}
        </div>
        <div>
          <div className="text-[10px] text-[var(--app-fg-faint)]">{t.queues.historyColUpdates}</div>
          <div className="font-semibold tabular-nums text-[var(--app-fg)]">{item.branch_update_count}</div>
        </div>
        <div>
          <div className="text-[10px] text-[var(--app-fg-faint)]">{t.queues.historyColCompleted}</div>
          <time
            dateTime={item.completed_at}
            title={formatDateTime(item.completed_at, locale)}
            className="block tabular-nums text-[var(--app-fg-muted)] truncate"
          >
            {formatRelativeTime(item.completed_at, locale)}
          </time>
        </div>
      </div>

      <div className={cn('grid gap-2 pt-1', actionCount === 1 ? 'grid-cols-1' : 'grid-cols-2')}>
        <QueueDiagnosticButton
          repo={item.repo_full_name}
          pr={item.pr_number}
          attemptId={item.id}
          variant="outline"
          className="w-full"
        />
        {hasCi && (
          <Button variant="outline" size="sm" className="w-full" asChild>
            <a href={item.last_ci_url} target="_blank" rel="noreferrer">
              <ExternalLink className="h-3.5 w-3.5" />
              <span>{t.dashboard.viewCI}</span>
            </a>
          </Button>
        )}
        {hasRetry && (
          <Button
            variant="default"
            size="sm"
            className={cn('w-full', actionCount === 3 && 'col-span-2')}
            onClick={() => onRetry(item)}
            disabled={retryPending}
          >
            <RotateCcw className="h-3.5 w-3.5" />
            <span>{t.queues.retry}</span>
          </Button>
        )}
      </div>
    </article>
  )
}
