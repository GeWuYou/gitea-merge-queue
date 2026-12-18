import { useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { RefreshCw, ScrollText, Search } from 'lucide-react'
import { api } from '@/api/client'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card } from '@/components/ui/card'
import { AppSelect, EmptyState, Input, PageHeader, Skeleton } from '@/components/ui/controls'
import { cn, formatRelativeTime, shortSha } from '@/lib/utils'
import { getMessages } from '@/locales'
import { useUIStore } from '@/stores/uiStore'

function kindVariant(kind: string): 'success' | 'danger' | 'warning' | 'info' | 'neutral' {
  if (kind.includes('merged') || kind === 'ci_passed') return 'success'
  if (kind.includes('eject') || kind.includes('fail')) return 'danger'
  if (kind.includes('dry_run') || kind.includes('cancel') || kind.includes('drift')) return 'warning'
  if (kind.includes('enqueued') || kind.includes('updated') || kind.includes('promoted')) return 'info'
  return 'neutral'
}

export function AuditLogPage() {
  const locale = useUIStore((s) => s.locale)
  const t = getMessages(locale)
  const qc = useQueryClient()
  const [repoFilter, setRepoFilter] = useState('')
  const [kindFilter, setKindFilter] = useState('')

  const { data, isLoading, isFetching } = useQuery({
    queryKey: ['events', repoFilter, kindFilter],
    queryFn: () =>
      api.listEvents({
        repo: repoFilter.trim() || undefined,
        kind: kindFilter || undefined,
        limit: 100,
      }),
    refetchInterval: 8000,
  })

  const events = data?.events ?? []
  const total = data?.total ?? events.length

  return (
    <div className="space-y-6">
      <PageHeader
        title={t.events.title}
        description={t.events.subtitle}
        actions={
          <>
            <Badge variant="neutral">{t.events.totalCount.replace('{count}', String(total))}</Badge>
            <Button
              variant="outline"
              size="sm"
              onClick={() => void qc.invalidateQueries({ queryKey: ['events'] })}
              disabled={isFetching}
            >
              <RefreshCw className={cn('h-3.5 w-3.5', isFetching && 'animate-spin')} />
              <span>{t.status.refresh}</span>
            </Button>
          </>
        }
      />

      <Card className="overflow-hidden">
        <div className="px-5 py-4 border-b border-[var(--app-border)] flex flex-wrap items-center gap-3">
          <div className="relative flex-1 min-w-[220px] max-w-sm">
            <Search className="h-4 w-4 text-[var(--app-fg-faint)] absolute left-3 top-2.5" />
            <Input
              value={repoFilter}
              onChange={(e) => setRepoFilter(e.target.value)}
              placeholder={t.events.filterRepo}
              className="pl-9"
            />
          </div>
          <AppSelect
            value={kindFilter}
            onValueChange={setKindFilter}
            className="w-56"
            ariaLabel={t.events.filterKind}
            options={[
              { value: '', label: t.events.filterKind },
              { value: 'enqueued', label: 'enqueued' },
              { value: 'branch_updated', label: 'branch_updated' },
              { value: 'ci_passed', label: 'ci_passed' },
              { value: 'merged', label: 'merged' },
              { value: 'ejected', label: 'ejected' },
              { value: 'superseded_main_ci_cancelled', label: 'superseded_main_ci_cancelled' },
              { value: 'dry_run_skip', label: 'dry_run_skip' },
            ]}
          />
        </div>

        <div className="overflow-x-auto">
          {isLoading ? (
            <div className="p-5 space-y-3">
              <Skeleton className="h-10 w-full" />
              <Skeleton className="h-10 w-full" />
              <Skeleton className="h-10 w-full" />
            </div>
          ) : events.length === 0 ? (
            <div className="p-6">
              <EmptyState icon={ScrollText} title={t.events.empty} />
            </div>
          ) : (
            <table className="w-full text-left text-sm">
              <thead className="border-b border-[var(--app-border)] bg-[var(--app-surface-muted)]/60 text-xs text-[var(--app-fg-muted)]">
                <tr>
                  <th className="px-5 py-3 font-semibold">{t.events.time}</th>
                  <th className="px-5 py-3 font-semibold">{t.events.repo}</th>
                  <th className="px-5 py-3 font-semibold">{t.events.kind}</th>
                  <th className="px-5 py-3 font-semibold">{t.events.transition}</th>
                  <th className="px-5 py-3 font-semibold">{t.events.message}</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-[var(--app-border)]">
                {events.map((ev) => (
                  <tr key={ev.id} className="hover:bg-[var(--app-surface-hover)] transition-colors">
                    <td
                      className="px-5 py-3.5 whitespace-nowrap text-xs text-[var(--app-fg-muted)] tabular-nums"
                      title={new Date(ev.created_at).toLocaleString()}
                    >
                      {formatRelativeTime(ev.created_at)}
                    </td>
                    <td className="px-5 py-3.5 whitespace-nowrap font-mono text-xs font-semibold text-[var(--app-fg)]">
                      {ev.repo_full_name}
                      {ev.pr_number > 0 ? `#${ev.pr_number}` : ''}
                    </td>
                    <td className="px-5 py-3.5 whitespace-nowrap">
                      <Badge variant={kindVariant(ev.kind)}>{ev.kind}</Badge>
                    </td>
                    <td className="px-5 py-3.5 whitespace-nowrap font-mono text-xs text-[var(--app-fg-muted)]">
                      {ev.from_state || ev.to_state ? `${ev.from_state || '·'} → ${ev.to_state || '·'}` : '—'}
                      {ev.head_sha ? ` (${shortSha(ev.head_sha)})` : ''}
                    </td>
                    <td className="px-5 py-3.5 text-sm text-[var(--app-fg)]">{ev.message}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          )}
        </div>
      </Card>
    </div>
  )
}
