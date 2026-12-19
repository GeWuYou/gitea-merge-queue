import { useSearchParams } from 'react-router-dom'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { ChevronLeft, ChevronRight, RefreshCw, ScrollText, Search, X } from 'lucide-react'
import { api } from '@/api/client'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card } from '@/components/ui/card'
import { AppSelect, EmptyState, Input, PageHeader, Skeleton } from '@/components/ui/controls'
import { ALL_EVENT_KINDS, getEventMeta } from '@/lib/eventMeta'
import { cn, formatRelativeTime, shortSha } from '@/lib/utils'
import { getMessages } from '@/locales'
import { useUIStore } from '@/stores/uiStore'

const PAGE_SIZE = 50

export function AuditLogPage() {
  const locale = useUIStore((s) => s.locale)
  const t = getMessages(locale)
  const qc = useQueryClient()
  const [searchParams, setSearchParams] = useSearchParams()

  const repoFilter = searchParams.get('repo') ?? ''
  const kindFilter = searchParams.get('kind') ?? ''
  const prParam = searchParams.get('pr') ?? ''
  const prNum = Number.parseInt(prParam, 10)
  const validPR = Number.isFinite(prNum) && prNum > 0 ? prNum : undefined
  const pageRaw = Number.parseInt(searchParams.get('page') ?? '1', 10)
  const page = Number.isFinite(pageRaw) && pageRaw > 0 ? pageRaw : 1

  const updateParams = (patch: Record<string, string | null>) => {
    const next = new URLSearchParams(searchParams)
    for (const [k, v] of Object.entries(patch)) {
      if (!v) next.delete(k)
      else next.set(k, v)
    }
    setSearchParams(next, { replace: true })
  }

  const { data, isLoading, isFetching } = useQuery({
    queryKey: ['events', repoFilter, kindFilter, validPR ?? 0, page],
    queryFn: () =>
      api.listEvents({
        repo: repoFilter.trim() || undefined,
        pr: validPR,
        kind: kindFilter || undefined,
        limit: PAGE_SIZE,
        offset: (page - 1) * PAGE_SIZE,
      }),
    refetchInterval: 8000,
  })

  const events = data?.events ?? []
  const total = data?.total ?? events.length
  const totalPages = Math.max(1, Math.ceil(total / PAGE_SIZE))
  const hasFilters = Boolean(repoFilter || kindFilter || validPR)

  const kindOptions = [
    { value: '', label: t.events.filterKind },
    ...ALL_EVENT_KINDS.map((k) => ({
      value: k,
      label: getEventMeta(k, locale).label,
    })),
  ]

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
        <div className="px-4 sm:px-5 py-3.5 sm:py-4 border-b border-[var(--app-border)] flex flex-col sm:flex-row sm:items-center gap-2.5 sm:gap-3">
          <div className="relative w-full sm:flex-1 sm:max-w-sm">
            <Search className="h-4 w-4 text-[var(--app-fg-faint)] absolute left-3 top-2.5" />
            <Input
              value={repoFilter}
              onChange={(e) => updateParams({ repo: e.target.value, page: null })}
              placeholder={t.events.filterRepo}
              className="pl-9"
            />
          </div>
          <AppSelect
            value={kindFilter}
            onValueChange={(v) => updateParams({ kind: v, page: null })}
            className="w-full sm:w-56"
            ariaLabel={t.events.filterKind}
            options={kindOptions}
          />
          {hasFilters && (
            <Button
              variant="ghost"
              size="sm"
              className="w-full sm:w-auto"
              onClick={() => updateParams({ repo: null, kind: null, pr: null, page: null })}
            >
              <X className="h-3.5 w-3.5" />
              <span>{t.events.clearFilters}</span>
            </Button>
          )}
        </div>

        {isLoading ? (
          <div className="p-4 sm:p-5 space-y-3">
            <Skeleton className="h-10 w-full" />
            <Skeleton className="h-10 w-full" />
            <Skeleton className="h-10 w-full" />
          </div>
        ) : events.length === 0 ? (
          <div className="p-5 sm:p-6">
            <EmptyState icon={ScrollText} title={t.events.empty} />
          </div>
        ) : (
          <>
            {/* Mobile & Tablet Compact Event Cards (< lg, Aruhaia AppDataTable pattern) */}
            <div className="lg:hidden p-3.5 grid grid-cols-1 md:grid-cols-2 gap-2.5" data-testid="audit-events-mobile-cards">
              {events.map((ev) => {
                const meta = getEventMeta(ev.kind, locale)
                return (
                  <article
                    key={ev.id}
                    className="rounded-xl border border-[var(--app-border)] bg-[var(--app-surface-muted)]/35 p-3.5 space-y-2"
                  >
                    <div className="flex items-center justify-between gap-2">
                      <div className="flex items-center flex-wrap gap-1.5">
                        <Badge variant={meta.tone} title={ev.kind}>
                          {meta.label}
                        </Badge>
                        {ev.actor && (
                          <Badge variant="neutral" className="font-mono text-[10px]">
                            @{ev.actor}
                          </Badge>
                        )}
                      </div>
                      <span
                        className="text-[11px] text-[var(--app-fg-faint)] tabular-nums shrink-0"
                        title={new Date(ev.created_at).toLocaleString()}
                      >
                        {formatRelativeTime(ev.created_at, locale)}
                      </span>
                    </div>
                    <div className="space-y-1 font-mono text-xs">
                      <div className="flex items-center justify-between gap-2 min-w-0">
                        <span className="font-semibold text-[var(--app-fg)] break-all">
                          {ev.repo_full_name}
                          {ev.pr_number > 0 ? `#${ev.pr_number}` : ''}
                        </span>
                        {ev.head_sha && (
                          <span className="text-[11px] text-[var(--app-fg-faint)] shrink-0">
                            {shortSha(ev.head_sha)}
                          </span>
                        )}
                      </div>
                      {(ev.from_state || ev.to_state) && (
                        <div className="text-[11px] text-[var(--app-fg-muted)]">
                          {ev.from_state || '·'} → {ev.to_state || '·'}
                        </div>
                      )}
                    </div>
                    <p className="text-xs text-[var(--app-fg-muted)] leading-relaxed break-words">{ev.message}</p>
                  </article>
                )
              })}
            </div>

            {/* Desktop Table (>= lg) */}
            <div className="hidden lg:block overflow-x-auto">
              <table className="w-full text-left text-sm">
              <thead className="border-b border-[var(--app-border)] bg-[var(--app-surface-muted)]/60 text-xs text-[var(--app-fg-muted)]">
                <tr>
                  <th className="px-5 py-3 font-semibold">{t.events.time}</th>
                  <th className="px-5 py-3 font-semibold">{t.events.repo}</th>
                  <th className="px-5 py-3 font-semibold">{t.events.kind}</th>
                  <th className="px-5 py-3 font-semibold">{t.events.actor}</th>
                  <th className="px-5 py-3 font-semibold">{t.events.transition}</th>
                  <th className="px-5 py-3 font-semibold">{t.events.message}</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-[var(--app-border)]">
                {events.map((ev) => {
                  const meta = getEventMeta(ev.kind, locale)
                  return (
                    <tr key={ev.id} className="hover:bg-[var(--app-surface-hover)] transition-colors">
                      <td
                        className="px-5 py-3.5 whitespace-nowrap text-xs text-[var(--app-fg-muted)] tabular-nums"
                        title={new Date(ev.created_at).toLocaleString()}
                      >
                        {formatRelativeTime(ev.created_at, locale)}
                      </td>
                      <td className="px-5 py-3.5 whitespace-nowrap font-mono text-xs font-semibold text-[var(--app-fg)]">
                        {ev.repo_full_name}
                        {ev.pr_number > 0 ? `#${ev.pr_number}` : ''}
                      </td>
                      <td className="px-5 py-3.5 whitespace-nowrap">
                        <Badge variant={meta.tone} title={ev.kind}>
                          {meta.label}
                        </Badge>
                      </td>
                      <td className="px-5 py-3.5 whitespace-nowrap font-mono text-xs text-[var(--app-fg-muted)]">
                        {ev.actor ? `@${ev.actor}` : 'bot'}
                      </td>
                      <td className="px-5 py-3.5 whitespace-nowrap font-mono text-xs text-[var(--app-fg-muted)]">
                        {ev.from_state || ev.to_state ? `${ev.from_state || '·'} → ${ev.to_state || '·'}` : '—'}
                        {ev.head_sha ? ` (${shortSha(ev.head_sha)})` : ''}
                      </td>
                      <td className="px-5 py-3.5 text-sm text-[var(--app-fg)]">{ev.message}</td>
                    </tr>
                  )
                })}
              </tbody>
              </table>
            </div>
          </>
        )}

        {total > PAGE_SIZE && (
          <div className="px-4 sm:px-5 py-3 border-t border-[var(--app-border)] flex flex-col sm:flex-row items-center justify-between gap-2.5 text-xs text-[var(--app-fg-muted)]">
            <span className="tabular-nums">
              {t.queues.pageInfo
                .replace('{page}', String(page))
                .replace('{totalPages}', String(totalPages))
                .replace('{total}', String(total))}
            </span>
            <div className="flex items-center gap-2">
              <Button
                variant="outline"
                size="sm"
                disabled={page <= 1}
                onClick={() => updateParams({ page: page - 1 <= 1 ? null : String(page - 1) })}
              >
                <ChevronLeft className="h-3.5 w-3.5" />
                <span>{t.queues.prevPage}</span>
              </Button>
              <Button
                variant="outline"
                size="sm"
                disabled={page >= totalPages}
                onClick={() => updateParams({ page: String(page + 1) })}
              >
                <span>{t.queues.nextPage}</span>
                <ChevronRight className="h-3.5 w-3.5" />
              </Button>
            </div>
          </div>
        )}
      </Card>
    </div>
  )
}
