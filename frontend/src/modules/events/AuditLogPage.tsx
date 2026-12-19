import { useCallback, useMemo } from 'react'
import { useSearchParams } from 'react-router-dom'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { RefreshCw, ScrollText } from 'lucide-react'
import { api, type AuditEvent } from '@/api/client'
import {
  AppDataTable,
  AppListFilterToolbar,
  AppListPanel,
  AppTableColumnSettings,
  useTableColumnSettings,
  type AppliedFilterChip,
  type DataTableColumn,
} from '@/components/data'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { AppSelect, EmptyState, Input, PageHeader } from '@/components/ui/controls'
import { ALL_EVENT_KINDS, getEventMeta } from '@/lib/eventMeta'
import { useAdaptiveRefetchInterval } from '@/lib/useRealtimeStream'
import { cn, formatDateTime, formatRelativeTime, shortSha } from '@/lib/utils'
import { getMessages } from '@/locales'
import { useUIStore } from '@/stores/uiStore'

const PAGE_SIZES = [10, 20, 50, 100] as const
const DEFAULT_PAGE_SIZE = 50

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
  const pageSizeRaw = Number.parseInt(searchParams.get('pageSize') ?? String(DEFAULT_PAGE_SIZE), 10)
  const pageSize = (PAGE_SIZES as readonly number[]).includes(pageSizeRaw) ? pageSizeRaw : DEFAULT_PAGE_SIZE

  const updateParams = useCallback(
    (patch: Record<string, string | null>) => {
      setSearchParams(
        (prev) => {
          const next = new URLSearchParams(prev)
          for (const [k, v] of Object.entries(patch)) {
            if (!v) next.delete(k)
            else next.set(k, v)
          }
          return next
        },
        { replace: true },
      )
    },
    [setSearchParams],
  )

  const eventsPollMs = useAdaptiveRefetchInterval(8000)
  const { data, isLoading, isFetching, isError, refetch } = useQuery({
    queryKey: ['events', repoFilter, kindFilter, validPR ?? 0, page, pageSize],
    queryFn: () =>
      api.listEvents({
        repo: repoFilter.trim() || undefined,
        pr: validPR,
        kind: kindFilter || undefined,
        limit: pageSize,
        offset: (page - 1) * pageSize,
      }),
    refetchInterval: eventsPollMs,
  })

  const events = data?.events ?? []
  const total = data?.total ?? events.length

  const kindOptions = useMemo(
    () => [
      { value: '', label: t.events.filterKind },
      ...ALL_EVENT_KINDS.map((k) => ({
        value: k,
        label: getEventMeta(k, locale).label,
      })),
    ],
    [locale, t.events.filterKind],
  )

  const appliedFilters = useMemo<AppliedFilterChip[]>(() => {
    const chips: AppliedFilterChip[] = []
    if (repoFilter.trim()) {
      chips.push({
        key: 'repo',
        label: t.events.repo,
        value: repoFilter.trim(),
        onRemove: () => updateParams({ repo: null, page: null }),
      })
    }
    if (kindFilter) {
      chips.push({
        key: 'kind',
        label: t.events.kind,
        value: getEventMeta(kindFilter, locale).label,
        onRemove: () => updateParams({ kind: null, page: null }),
      })
    }
    if (validPR) {
      chips.push({
        key: 'pr',
        label: t.events.filterPrLabel,
        value: `#${validPR}`,
        onRemove: () => updateParams({ pr: null, page: null }),
      })
    }
    return chips
  }, [kindFilter, locale, repoFilter, t.events.filterPrLabel, t.events.kind, t.events.repo, updateParams, validPR])

  const columns = useMemo<DataTableColumn<AuditEvent>[]>(
    () => [
      {
        key: 'time',
        label: t.events.time,
        pinned: true,
        cellClassName: 'whitespace-nowrap text-xs text-[var(--app-fg-muted)] tabular-nums',
        render: (ev) => (
          <time dateTime={ev.created_at} title={formatDateTime(ev.created_at, locale)}>
            {formatRelativeTime(ev.created_at, locale)}
          </time>
        ),
      },
      {
        key: 'repo',
        label: t.events.repo,
        cellClassName: 'whitespace-nowrap font-mono text-xs font-semibold text-[var(--app-fg)]',
        render: (ev) => `${ev.repo_full_name}${ev.pr_number > 0 ? `#${ev.pr_number}` : ''}`,
      },
      {
        key: 'kind',
        label: t.events.kind,
        cellClassName: 'whitespace-nowrap',
        render: (ev) => {
          const meta = getEventMeta(ev.kind, locale)
          return <Badge variant={meta.tone}>{meta.label}</Badge>
        },
      },
      {
        key: 'actor',
        label: t.events.actor,
        cellClassName: 'whitespace-nowrap font-mono text-xs text-[var(--app-fg-muted)]',
        render: (ev) => (ev.actor ? `@${ev.actor}` : t.status.bot),
      },
      {
        key: 'transition',
        label: t.events.transition,
        cellClassName: 'whitespace-nowrap font-mono text-xs text-[var(--app-fg-muted)]',
        render: (ev) =>
          `${ev.from_state || ev.to_state ? `${ev.from_state || '·'} → ${ev.to_state || '·'}` : '—'}${ev.head_sha ? ` (${shortSha(ev.head_sha)})` : ''}`,
      },
      {
        key: 'message',
        label: t.events.message,
        cellClassName: 'text-sm text-[var(--app-fg)]',
        render: (ev) => ev.message,
      },
    ],
    [locale, t.events, t.status.bot],
  )

  const columnSettings = useTableColumnSettings('audit-log', columns)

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

      <AppListPanel
        toolbar={
          <AppListFilterToolbar
            searchValue={repoFilter}
            onSearchChange={(val) => updateParams({ repo: val, page: null })}
            searchPlaceholder={t.events.filterRepo}
            filters={
              <>
                <AppSelect
                  value={kindFilter}
                  onValueChange={(v) => updateParams({ kind: v, page: null })}
                  className="w-full sm:w-52"
                  ariaLabel={t.events.filterKind}
                  options={kindOptions}
                />
                <Input
                  type="text"
                  inputMode="numeric"
                  value={prParam}
                  onChange={(e) =>
                    updateParams({ pr: e.target.value.replace(/[^0-9]/g, '') || null, page: null })
                  }
                  placeholder={t.events.filterPrPlaceholder}
                  aria-label={t.events.filterPrLabel}
                  className="w-full sm:w-28 font-mono text-xs tabular-nums"
                />
              </>
            }
            trailing={<AppTableColumnSettings controller={columnSettings} />}
            appliedFilters={appliedFilters}
            onResetAll={() => updateParams({ repo: null, kind: null, pr: null, page: null })}
          />
        }
      >
        <AppDataTable
          columns={columns}
          columnSettings={columnSettings}
          rows={events}
          rowKey={(ev) => ev.id}
          loading={isLoading}
          error={isError ? t.dataTable.errorTitle : undefined}
          onRetry={() => void refetch()}
          empty={<EmptyState icon={ScrollText} title={t.events.empty} />}
          mobileCardsTestId="audit-events-mobile-cards"
          renderMobileCard={(ev) => {
            const meta = getEventMeta(ev.kind, locale)
            return (
              <article className="rounded-xl border border-[var(--app-border)] bg-[var(--app-surface-muted)]/35 p-3.5 space-y-2">
                <div className="flex items-center justify-between gap-2">
                  <div className="flex items-center flex-wrap gap-1.5">
                    <Badge variant={meta.tone}>{meta.label}</Badge>
                    {ev.actor && (
                      <Badge variant="neutral" className="font-mono text-[10px]">
                        @{ev.actor}
                      </Badge>
                    )}
                  </div>
                  <time
                    dateTime={ev.created_at}
                    className="text-[11px] text-[var(--app-fg-faint)] tabular-nums shrink-0"
                    title={formatDateTime(ev.created_at, locale)}
                  >
                    {formatRelativeTime(ev.created_at, locale)}
                  </time>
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
          }}
          pagination={{
            mode: 'server',
            page,
            pageSize,
            total,
            pageSizes: PAGE_SIZES,
            onPageChange: (p) => updateParams({ page: p <= 1 ? null : String(p) }),
            onPageSizeChange: (size) =>
              updateParams({
                pageSize: size === DEFAULT_PAGE_SIZE ? null : String(size),
                page: null,
              }),
          }}
        />
      </AppListPanel>
    </div>
  )
}
