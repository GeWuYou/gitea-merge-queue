import { Link } from 'react-router-dom'
import { ArrowRight, ScrollText } from 'lucide-react'
import type { AuditEvent } from '@/api/client'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { DomainCard } from '@/components/ui/card'
import { EmptyState, Skeleton } from '@/components/ui/controls'
import { getEventMeta } from '@/lib/eventMeta'
import { cn, formatRelativeTime, shortSha } from '@/lib/utils'
import { getMessages, type Locale } from '@/locales'
import { resolveLocalizedMessage } from '@/locales/runtimeMessages'

interface RecentActivityCardProps {
  events: readonly AuditEvent[]
  loading: boolean
  selectedRepo: string
  locale: Locale
}

export function RecentActivityCard({ events, loading, selectedRepo, locale }: RecentActivityCardProps) {
  const t = getMessages(locale)

  return (
    <DomainCard
      title={t.dashboard.recentActivity}
      description={t.dashboard.recentActivityDesc}
      icon={ScrollText}
      actions={
        <Button variant="ghost" size="sm" asChild>
          <Link to={selectedRepo ? `/events?repo=${encodeURIComponent(selectedRepo)}` : '/events'}>
            <span>{t.dashboard.viewAllEvents}</span>
            <ArrowRight className="h-3.5 w-3.5" />
          </Link>
        </Button>
      }
    >
      {loading ? (
        <div className="space-y-3">
          <Skeleton className="h-12 w-full" />
          <Skeleton className="h-12 w-full" />
          <Skeleton className="h-12 w-full" />
        </div>
      ) : events.length === 0 ? (
        <EmptyState icon={ScrollText} title={t.dashboard.noRecentEvents} />
      ) : (
        <ol className="relative space-y-3 before:absolute before:left-[7px] before:top-2 before:bottom-2 before:w-px before:bg-[var(--app-border)]">
          {events.map((ev) => {
            const meta = getEventMeta(ev.kind, locale)
            return (
              <li key={ev.id} className="relative pl-6">
                <span
                  className={cn(
                    'absolute left-0 top-1.5 h-3.5 w-3.5 rounded-full border-2 border-[var(--app-surface)]',
                    meta.dotClass,
                  )}
                  aria-hidden="true"
                />
                <div className="rounded-xl border border-[var(--app-border)] bg-[var(--app-surface-muted)]/35 px-3.5 py-2.5 space-y-1">
                  <div className="flex items-center justify-between gap-2">
                    <span className="font-mono text-xs font-semibold text-[var(--app-fg)] truncate">
                      {ev.repo_full_name}
                      {ev.pr_number > 0 ? `#${ev.pr_number}` : ''}
                    </span>
                    <span className="text-[11px] text-[var(--app-fg-faint)] tabular-nums shrink-0">
                      {formatRelativeTime(ev.created_at, locale)}
                    </span>
                  </div>
                  <div className="flex items-center gap-1.5 flex-wrap">
                    <Badge variant={meta.tone} className="text-[11px] px-2 py-0" title={ev.kind}>
                      {meta.label}
                    </Badge>
                    {ev.head_sha && (
                      <span className="font-mono text-[11px] text-[var(--app-fg-faint)]">{shortSha(ev.head_sha)}</span>
                    )}
                  </div>
                  <p className="text-xs text-[var(--app-fg-muted)] leading-relaxed break-words">
                    {resolveLocalizedMessage(ev.message_key, ev.message_params, ev.message, locale)}
                  </p>
                </div>
              </li>
            )
          })}
        </ol>
      )}
    </DomainCard>
  )
}
