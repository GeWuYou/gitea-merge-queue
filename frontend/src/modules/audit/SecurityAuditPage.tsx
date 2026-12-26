import { useCallback, useMemo, useState } from 'react'
import { keepPreviousData, useQuery } from '@tanstack/react-query'
import { Check, Copy, Lock, ShieldCheck } from 'lucide-react'
import { api, type SecurityAuditCategory, type SecurityAuditLog, type SecurityAuditResult } from '@/api/client'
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
import { AppSelect, EmptyState, PageHeader } from '@/components/ui/controls'
import {
  ALL_AUDIT_ACTIONS,
  ALL_AUDIT_CATEGORIES,
  ALL_AUDIT_RESULTS,
  getAuditActionMeta,
  getAuditActorTypeLabel,
  getAuditCategoryMeta,
  getAuditResultMeta,
} from '@/lib/auditMeta'
import { useAuthCapabilities } from '@/lib/useAuthCapabilities'
import { useDeferredPending } from '@/lib/useDeferredPending'
import { useAdaptiveRefetchInterval } from '@/lib/useRealtimeStream'
import { useUrlPagination } from '@/lib/useUrlPagination'
import { cn, formatDateTime, formatRelativeTime } from '@/lib/utils'
import { getMessages } from '@/locales'
import { resolveLocalizedMessage } from '@/locales/runtimeMessages'
import { useUIStore } from '@/stores/uiStore'
import { AuditMetadataCell } from './AuditMetadataCell'

const PAGE_SIZES = [10, 20, 50, 100] as const
const DEFAULT_PAGE_SIZE = 50

function shortRequestId(id: string): string {
  return id.length > 12 ? `${id.slice(0, 8)}…` : id
}

function formatTarget(rec: SecurityAuditLog): string {
  if (rec.target_type && rec.target_id) return `${rec.target_type}: ${rec.target_id}`
  return rec.target_id || rec.target_type || '—'
}

export function SecurityAuditPage() {
  const { locale, showToast } = useUIStore()
  const t = getMessages(locale)
  const { auth, isAdmin } = useAuthCapabilities()
  const authResolved = auth !== undefined
  const { searchParams, page, pageSize, updateParams, buildPagination } = useUrlPagination(
    PAGE_SIZES,
    DEFAULT_PAGE_SIZE,
  )
  const [copiedReqId, setCopiedReqId] = useState<string | null>(null)

  const queryFilter = searchParams.get('q') ?? ''
  const categoryRaw = searchParams.get('category') ?? ''
  const categoryFilter = (ALL_AUDIT_CATEGORIES as readonly string[]).includes(categoryRaw)
    ? (categoryRaw as SecurityAuditCategory)
    : ''
  const actionFilter = searchParams.get('action') ?? ''
  const resultRaw = searchParams.get('result') ?? ''
  const resultFilter = (ALL_AUDIT_RESULTS as readonly string[]).includes(resultRaw)
    ? (resultRaw as SecurityAuditResult)
    : ''

  const pollMs = useAdaptiveRefetchInterval(10_000)
  const { data, isLoading, isFetching, isPlaceholderData, isError, refetch } = useQuery({
    queryKey: ['security-audit-logs', categoryFilter, actionFilter, resultFilter, queryFilter, page, pageSize],
    queryFn: () =>
      api.getSecurityAuditLogs({
        category: categoryFilter || undefined,
        action: actionFilter || undefined,
        result: resultFilter || undefined,
        q: queryFilter.trim() || undefined,
        limit: pageSize,
        offset: (page - 1) * pageSize,
      }),
    enabled: authResolved && isAdmin,
    placeholderData: keepPreviousData,
    refetchInterval: pollMs,
  })

  const showPending = useDeferredPending(isFetching && isPlaceholderData)
  const items = data?.items ?? []
  const total = data?.total ?? items.length

  const copyRequestId = useCallback(
    async (reqId: string) => {
      if (!navigator.clipboard || typeof navigator.clipboard.writeText !== 'function') {
        showToast('error', t.status.clipboardUnavailable)
        return
      }
      try {
        await navigator.clipboard.writeText(reqId)
        setCopiedReqId(reqId)
        showToast('success', t.status.copied)
        window.setTimeout(() => setCopiedReqId((cur) => (cur === reqId ? null : cur)), 1800)
      } catch {
        showToast('error', t.status.clipboardUnavailable)
      }
    },
    [showToast, t.status.clipboardUnavailable, t.status.copied],
  )

  const categoryOptions = useMemo(
    () => [
      { value: '', label: t.audit.filterCategory },
      ...ALL_AUDIT_CATEGORIES.map((c) => ({
        value: c,
        label: getAuditCategoryMeta(c, locale).label,
      })),
    ],
    [locale, t.audit.filterCategory],
  )

  const actionOptions = useMemo(() => {
    const filtered = categoryFilter
      ? ALL_AUDIT_ACTIONS.filter((a) => getAuditActionMeta(a, locale).category === categoryFilter)
      : ALL_AUDIT_ACTIONS
    return [
      { value: '', label: t.audit.filterAction },
      ...filtered.map((a) => ({
        value: a,
        label: getAuditActionMeta(a, locale).label,
      })),
    ]
  }, [categoryFilter, locale, t.audit.filterAction])

  const resultOptions = useMemo(
    () => [
      { value: '', label: t.audit.filterResult },
      ...ALL_AUDIT_RESULTS.map((r) => ({
        value: r,
        label: getAuditResultMeta(r, locale).label,
      })),
    ],
    [locale, t.audit.filterResult],
  )

  const appliedFilters = useMemo<AppliedFilterChip[]>(() => {
    const chips: AppliedFilterChip[] = []
    if (categoryFilter) {
      chips.push({
        key: 'category',
        label: t.audit.category,
        value: getAuditCategoryMeta(categoryFilter, locale).label,
        onRemove: () => updateParams({ category: null, action: null, page: null }),
      })
    }
    if (actionFilter) {
      chips.push({
        key: 'action',
        label: t.audit.action,
        value: getAuditActionMeta(actionFilter, locale).label,
        onRemove: () => updateParams({ action: null, page: null }),
      })
    }
    if (resultFilter) {
      chips.push({
        key: 'result',
        label: t.audit.result,
        value: getAuditResultMeta(resultFilter, locale).label,
        onRemove: () => updateParams({ result: null, page: null }),
      })
    }
    if (queryFilter.trim()) {
      chips.push({
        key: 'q',
        label: t.audit.summary,
        value: queryFilter.trim(),
        onRemove: () => updateParams({ q: null, page: null }),
      })
    }
    return chips
  }, [actionFilter, categoryFilter, locale, queryFilter, resultFilter, t.audit, updateParams])

  const columns = useMemo<DataTableColumn<SecurityAuditLog>[]>(
    () => [
      {
        key: 'time',
        label: t.audit.time,
        pinned: true,
        cellClassName: 'whitespace-nowrap text-xs text-[var(--app-fg-muted)] tabular-nums',
        render: (rec) => (
          <time dateTime={rec.created_at} title={formatDateTime(rec.created_at, locale)}>
            {formatRelativeTime(rec.created_at, locale)}
          </time>
        ),
      },
      {
        key: 'category',
        label: t.audit.category,
        cellClassName: 'whitespace-nowrap',
        render: (rec) => {
          const meta = getAuditCategoryMeta(rec.category, locale)
          return <Badge variant={meta.tone}>{meta.label}</Badge>
        },
      },
      {
        key: 'action',
        label: t.audit.action,
        cellClassName: 'whitespace-nowrap',
        render: (rec) => {
          const meta = getAuditActionMeta(rec.action, locale)
          return (
            <Badge variant={meta.tone} title={rec.action}>
              {meta.label}
            </Badge>
          )
        },
      },
      {
        key: 'result',
        label: t.audit.result,
        cellClassName: 'whitespace-nowrap',
        render: (rec) => {
          const meta = getAuditResultMeta(rec.result, locale)
          return (
            <Badge variant={meta.tone} dot>
              {meta.label}
            </Badge>
          )
        },
      },
      {
        key: 'actor',
        label: t.audit.actor,
        cellClassName: 'whitespace-nowrap',
        render: (rec) => {
          const typeLabel = getAuditActorTypeLabel(rec.actor_type, locale)
          if (rec.actor_type === 'system' && !rec.actor_name) {
            return <Badge variant="neutral">{typeLabel}</Badge>
          }
          return (
            <div className="flex items-center gap-1.5">
              <span className="font-mono text-xs font-medium text-[var(--app-fg)]">
                {rec.actor_name ? `@${rec.actor_name}` : typeLabel}
              </span>
              <Badge variant="neutral" className="text-[10px]">
                {typeLabel}
              </Badge>
            </div>
          )
        },
      },
      {
        key: 'target',
        label: t.audit.target,
        cellClassName: 'whitespace-nowrap font-mono text-xs text-[var(--app-fg-muted)]',
        render: (rec) => formatTarget(rec),
      },
      {
        key: 'ip',
        label: t.audit.ipAddress,
        cellClassName: 'whitespace-nowrap font-mono text-xs text-[var(--app-fg-muted)] tabular-nums',
        render: (rec) => rec.ip_address || '—',
      },
      {
        key: 'requestId',
        label: t.audit.requestId,
        cellClassName: 'whitespace-nowrap',
        render: (rec) => {
          if (!rec.request_id) return <span className="text-xs text-[var(--app-fg-faint)]">—</span>
          const copied = copiedReqId === rec.request_id
          return (
            <button
              type="button"
              onClick={() => void copyRequestId(rec.request_id!)}
              title={`${t.audit.copyRequestId}: ${rec.request_id}`}
              aria-label={`${t.audit.copyRequestId} ${rec.request_id}`}
              className="inline-flex items-center gap-1 rounded-md border border-[var(--app-border)] bg-[var(--app-surface-muted)]/60 px-2 py-0.5 font-mono text-[11px] text-[var(--app-fg-muted)] hover:text-[var(--app-fg)] cursor-pointer transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--app-ring)]"
            >
              <span>{shortRequestId(rec.request_id)}</span>
              {copied ? <Check className="h-3 w-3 text-[var(--app-success)]" /> : <Copy className="h-3 w-3" />}
            </button>
          )
        },
      },
      {
        key: 'summary',
        label: t.audit.summary,
        cellClassName: 'min-w-[16rem]',
        render: (rec) => (
          <AuditMetadataCell
            id={rec.id}
            summary={resolveLocalizedMessage(rec.summary_key, rec.summary_params, rec.summary, locale)}
            metadataJson={rec.metadata_json}
          />
        ),
      },
    ],
    [copiedReqId, copyRequestId, locale, t.audit],
  )

  const columnSettings = useTableColumnSettings('security-audit-log', columns)

  if (authResolved && !isAdmin) {
    return (
      <div className="space-y-4 sm:space-y-6" data-testid="security-audit-access-denied">
        <PageHeader title={t.audit.title} description={t.audit.subtitle} />
        <EmptyState icon={Lock} title={t.audit.accessDeniedTitle} description={t.audit.accessDeniedDesc} />
      </div>
    )
  }

  return (
    <div className="space-y-4 sm:space-y-6">
      <PageHeader
        title={t.audit.title}
        description={t.audit.subtitle}
        actions={<Badge variant="neutral">{t.audit.totalCount.replace('{count}', String(total))}</Badge>}
      />

      <AppListPanel
        toolbar={
          <AppListFilterToolbar
            searchValue={queryFilter}
            onSearchChange={(val) => updateParams({ q: val, page: null })}
            searchPlaceholder={t.audit.searchPlaceholder}
            filters={
              <div className="flex flex-col sm:flex-row sm:flex-wrap items-stretch sm:items-center gap-2.5 w-full lg:w-auto min-w-0">
                <AppSelect
                  layout="compact"
                  value={categoryFilter}
                  onValueChange={(v) => updateParams({ category: v || null, action: null, page: null })}
                  ariaLabel={t.audit.filterCategory}
                  options={categoryOptions}
                />
                <AppSelect
                  layout="compact"
                  value={actionFilter}
                  onValueChange={(v) => updateParams({ action: v || null, page: null })}
                  ariaLabel={t.audit.filterAction}
                  options={actionOptions}
                />
                <AppSelect
                  layout="compact"
                  value={resultFilter}
                  onValueChange={(v) => updateParams({ result: v || null, page: null })}
                  ariaLabel={t.audit.filterResult}
                  options={resultOptions}
                />
              </div>
            }
            trailing={<AppTableColumnSettings controller={columnSettings} hideBelow="lg" />}
            appliedFilters={appliedFilters}
            onResetAll={() => updateParams({ q: null, category: null, action: null, result: null, page: null })}
          />
        }
      >
        <div className={cn('transition-opacity duration-[var(--app-motion-ui)]', showPending && 'opacity-60')}>
          <AppDataTable
            columns={columns}
            columnSettings={columnSettings}
            rows={items}
            rowKey={(rec) => rec.id}
            loading={isLoading || !authResolved}
            error={isError ? t.dataTable.errorTitle : undefined}
            onRetry={() => void refetch()}
            empty={<EmptyState icon={ShieldCheck} title={t.audit.empty} />}
            mobileCardsTestId="security-audit-mobile-cards"
            renderMobileCard={(rec) => {
              const catMeta = getAuditCategoryMeta(rec.category, locale)
              const actMeta = getAuditActionMeta(rec.action, locale)
              const resMeta = getAuditResultMeta(rec.result, locale)
              const actorTypeLabel = getAuditActorTypeLabel(rec.actor_type, locale)
              return (
                <article className="rounded-xl border border-[var(--app-border)] bg-[var(--app-surface-muted)]/35 p-3.5 space-y-2.5">
                  <div className="flex items-start justify-between gap-2">
                    <div className="flex items-center flex-wrap gap-1.5 min-w-0">
                      <Badge variant={actMeta.tone}>{actMeta.label}</Badge>
                      <Badge variant={catMeta.tone}>{catMeta.label}</Badge>
                      <Badge variant={resMeta.tone} dot>
                        {resMeta.label}
                      </Badge>
                    </div>
                    <time
                      dateTime={rec.created_at}
                      className="text-[11px] text-[var(--app-fg-faint)] tabular-nums shrink-0"
                      title={formatDateTime(rec.created_at, locale)}
                    >
                      {formatRelativeTime(rec.created_at, locale)}
                    </time>
                  </div>
                  <div className="flex flex-wrap items-center gap-2 text-xs font-mono text-[var(--app-fg-muted)]">
                    {rec.actor_type === 'system' && !rec.actor_name ? (
                      <Badge variant="neutral" className="text-[10px]">
                        {actorTypeLabel}
                      </Badge>
                    ) : (
                      <>
                        <span className="font-semibold text-[var(--app-fg)]">
                          {rec.actor_name ? `@${rec.actor_name}` : actorTypeLabel}
                        </span>
                        <Badge variant="neutral" className="text-[10px]">
                          {actorTypeLabel}
                        </Badge>
                      </>
                    )}
                    {(rec.target_type || rec.target_id) && <span className="break-all">{formatTarget(rec)}</span>}
                    {rec.ip_address && <span className="tabular-nums">{rec.ip_address}</span>}
                    {rec.request_id && (
                      <button
                        type="button"
                        onClick={() => void copyRequestId(rec.request_id!)}
                        title={`${t.audit.copyRequestId}: ${rec.request_id}`}
                        aria-label={`${t.audit.copyRequestId} ${rec.request_id}`}
                        className="inline-flex items-center gap-1 rounded-md border border-[var(--app-border)] bg-[var(--app-surface)] px-2 py-0.5 font-mono text-[11px] text-[var(--app-fg-muted)] hover:text-[var(--app-fg)] cursor-pointer transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--app-ring)]"
                      >
                        <span>{shortRequestId(rec.request_id)}</span>
                        {copiedReqId === rec.request_id ? (
                          <Check className="h-3 w-3 text-[var(--app-success)]" />
                        ) : (
                          <Copy className="h-3 w-3" />
                        )}
                      </button>
                    )}
                  </div>
                  <AuditMetadataCell
                    id={rec.id}
                    summary={resolveLocalizedMessage(rec.summary_key, rec.summary_params, rec.summary, locale)}
                    metadataJson={rec.metadata_json}
                  />
                </article>
              )
            }}
            pagination={buildPagination(total)}
          />
        </div>
      </AppListPanel>
    </div>
  )
}
