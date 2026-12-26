import { useCallback, useMemo, useState } from 'react'
import { keepPreviousData, useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { ExternalLink, History, RotateCcw } from 'lucide-react'
import { api, type QueueHistoryItem } from '@/api/client'
import { formatCandidateRef } from '@/lib/refs'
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
import { AppSelect, ConfirmDialog, EmptyState } from '@/components/ui/controls'
import { getEjectCategoryMeta } from '@/lib/eventMeta'
import { useAuthCapabilities } from '@/lib/useAuthCapabilities'
import { useAdaptiveRefetchInterval } from '@/lib/useRealtimeStream'
import { cn, formatDateTime, formatDuration, formatRelativeTime, shortSha } from '@/lib/utils'
import { resolveApiErrorMessage } from '@/api/clientError'
import { getMessages } from '@/locales'
import { resolveLocalizedMessage } from '@/locales/runtimeMessages'
import { useUIStore } from '@/stores/uiStore'
import { QueueDiagnosticButton } from './QueueDiagnosticButton'
import { PrTitleLink, QueueHistoryMobileCard } from './QueueHistoryMobileCard'

interface QueueHistoryTableProps {
  initialRepo?: string
  initialState?: string
}

function splitRepo(full: string): [string, string] {
  const idx = full.indexOf('/')
  return idx > 0 ? [full.slice(0, idx), full.slice(idx + 1)] : [full, '']
}

export function QueueHistoryTable({ initialRepo = '', initialState = '' }: QueueHistoryTableProps) {
  const { locale, showToast } = useUIStore()
  const t = getMessages(locale)
  const qc = useQueryClient()
  const { can } = useAuthCapabilities()
  const canOperate = can('queues.operate')

  const [repoFilter, setRepoFilter] = useState(initialRepo)
  const [stateFilter, setStateFilter] = useState(initialState)
  const [page, setPage] = useState(1)
  const [pageSize, setPageSize] = useState(20)
  const [retryTarget, setRetryTarget] = useState<QueueHistoryItem | null>(null)

  const historyPollMs = useAdaptiveRefetchInterval(10_000)
  const { data, isLoading, isPlaceholderData, isError, refetch } = useQuery({
    queryKey: ['queue-history', repoFilter, stateFilter, page, pageSize],
    queryFn: () =>
      api.listQueueHistory({
        repo: repoFilter.trim() || undefined,
        state: stateFilter || undefined,
        limit: pageSize,
        offset: (page - 1) * pageSize,
      }),
    placeholderData: keepPreviousData,
    refetchInterval: historyPollMs,
  })

  const retryMut = useMutation({
    mutationFn: (item: QueueHistoryItem) => {
      const [owner, repo] = splitRepo(item.repo_full_name)
      return api.retryItem(owner, repo, item.pr_number)
    },
    onSuccess: () => {
      setRetryTarget(null)
      showToast('success', t.queues.retrySuccess)
      void qc.invalidateQueries({ queryKey: ['queues'] })
      void qc.invalidateQueries({ queryKey: ['queue-history'] })
      void qc.invalidateQueries({ queryKey: ['overview'] })
      void qc.invalidateQueries({ queryKey: ['analytics'] })
    },
    onError: (e: Error) => {
      setRetryTarget(null)
      showToast('error', resolveApiErrorMessage(e, t.apiErrors))
    },
  })

  const items = data?.items ?? []
  const total = data?.total ?? 0

  const stateOptions = useMemo(
    () => [
      { value: '', label: t.queues.historyAllStates },
      { value: 'MERGED', label: t.queues.historyStateMerged },
      { value: 'EJECTED', label: t.queues.historyStateEjected },
      { value: 'REMOVED', label: t.queues.historyStateRemoved },
    ],
    [t.queues],
  )

  const appliedFilters = useMemo<AppliedFilterChip[]>(() => {
    const chips: AppliedFilterChip[] = []
    if (repoFilter.trim()) {
      chips.push({
        key: 'repo',
        label: t.events.repo,
        value: repoFilter.trim(),
        onRemove: () => {
          setRepoFilter('')
          setPage(1)
        },
      })
    }
    if (stateFilter) {
      const opt = stateOptions.find((o) => o.value === stateFilter)
      chips.push({
        key: 'state',
        label: t.queues.historyColResult,
        value: opt?.label ?? stateFilter,
        onRemove: () => {
          setStateFilter('')
          setPage(1)
        },
      })
    }
    return chips
  }, [repoFilter, stateFilter, stateOptions, t.events.repo, t.queues.historyColResult])

  const renderOutcomeBadges = useCallback(
    (item: QueueHistoryItem) => {
      const catMeta = item.state === 'EJECTED' ? getEjectCategoryMeta(item.eject_category, locale) : null
      return (
        <div className="flex items-center flex-wrap gap-1.5">
          {item.state === 'MERGED' ? (
            <Badge variant={item.merged_by_queue ? 'success' : 'neutral'}>
              {item.merged_by_queue ? t.queues.historyMergedQueue : t.queues.historyMergedExt}
            </Badge>
          ) : item.state === 'EJECTED' ? (
            <>
              <Badge variant="danger">{t.queues.historyStateEjected}</Badge>
              {catMeta && <Badge variant="warning">{catMeta.label}</Badge>}
            </>
          ) : (
            <Badge variant="neutral">{t.queues.historyStateRemoved}</Badge>
          )}
          {item.batch_id && (
            <Badge variant="primary">
              {t.queues.batchHistoryBadge.replace('{ref}', formatCandidateRef(item.batch_id))}
            </Badge>
          )}
        </div>
      )
    },
    [
      locale,
      t.queues.batchHistoryBadge,
      t.queues.historyMergedExt,
      t.queues.historyMergedQueue,
      t.queues.historyStateEjected,
      t.queues.historyStateRemoved,
    ],
  )

  const columns = useMemo<DataTableColumn<QueueHistoryItem>[]>(
    () => [
      {
        key: 'pr',
        label: t.queues.historyColPR,
        pinned: true,
        cellClassName: 'max-w-[340px]',
        render: (item) => (
          <>
            <div className="flex items-center gap-2 min-w-0">
              <Badge variant="neutral">#{item.pr_number}</Badge>
              <PrTitleLink
                url={item.html_url}
                title={item.title}
                className="font-medium text-[var(--app-fg)] truncate"
              />
            </div>
            <div className="mt-1 flex items-center flex-wrap gap-2 text-[11px] text-[var(--app-fg-faint)] font-mono">
              <span>{item.repo_full_name}</span>
              <span>· {shortSha(item.head_sha)}</span>
              {item.author && <span>· @{item.author}</span>}
            </div>
          </>
        ),
      },
      {
        key: 'result',
        label: t.queues.historyColResult,
        cellClassName: 'max-w-[260px]',
        render: (item) => (
          <>
            {renderOutcomeBadges(item)}
            {item.last_error && (
              <p className="text-xs text-[var(--app-fg-muted)] mt-1 line-clamp-2 break-words">
                {resolveLocalizedMessage(item.last_error_key, item.last_error_params, item.last_error, locale)}
              </p>
            )}
          </>
        ),
      },
      {
        key: 'commit_author',
        label: t.queues.historyColCommitAuthor,
        defaultHidden: true,
        cellClassName: 'whitespace-nowrap font-mono text-xs text-[var(--app-fg-muted)]',
        render: (item) => `${shortSha(item.head_sha)}${item.author ? ` · @${item.author}` : ''}`,
      },
      {
        key: 'duration',
        label: t.queues.historyColDuration,
        cellClassName: 'whitespace-nowrap',
        render: (item) => (
          <>
            <div className="text-xs font-semibold tabular-nums text-[var(--app-fg)]">
              {formatDuration(item.lead_time_sec)}
            </div>
            {(item.wait_time_sec != null || item.ci_time_sec != null) && (
              <div className="text-[11px] text-[var(--app-fg-faint)] tabular-nums mt-0.5">
                {t.queues.stageWaitShort} {formatDuration(item.wait_time_sec)} · {t.queues.stageCIShort}{' '}
                {formatDuration(item.ci_time_sec)}
              </div>
            )}
          </>
        ),
      },
      {
        key: 'updates',
        label: t.queues.historyColUpdates,
        align: 'right',
        cellClassName: 'whitespace-nowrap text-xs tabular-nums text-[var(--app-fg-muted)]',
        render: (item) => item.branch_update_count,
      },
      {
        key: 'completed',
        label: t.queues.historyColCompleted,
        cellClassName: 'whitespace-nowrap text-xs text-[var(--app-fg-muted)] tabular-nums',
        render: (item) => (
          <time dateTime={item.completed_at} title={formatDateTime(item.completed_at, locale)}>
            {formatRelativeTime(item.completed_at, locale)}
          </time>
        ),
      },
      {
        key: 'actions',
        label: t.queues.historyColActions,
        pinned: true,
        align: 'right',
        cellClassName: 'whitespace-nowrap',
        render: (item) => (
          <div className="inline-flex items-center gap-1.5">
            <QueueDiagnosticButton repo={item.repo_full_name} pr={item.pr_number} attemptId={item.id} />
            {item.last_ci_url && (
              <Button variant="ghost" size="sm" asChild>
                <a href={item.last_ci_url} target="_blank" rel="noreferrer">
                  <ExternalLink className="h-3.5 w-3.5" />
                  <span>{t.dashboard.viewCI}</span>
                </a>
              </Button>
            )}
            {canOperate && item.state === 'EJECTED' && (
              <Button variant="outline" size="sm" onClick={() => setRetryTarget(item)} disabled={retryMut.isPending}>
                <RotateCcw className="h-3.5 w-3.5" />
                <span>{t.queues.retry}</span>
              </Button>
            )}
          </div>
        ),
      },
    ],
    [canOperate, locale, renderOutcomeBadges, retryMut.isPending, t.dashboard.viewCI, t.queues],
  )

  const columnSettings = useTableColumnSettings('queue-history', columns)

  return (
    <AppListPanel
      toolbar={
        <AppListFilterToolbar
          searchValue={repoFilter}
          onSearchChange={(val) => {
            setRepoFilter(val)
            setPage(1)
          }}
          searchPlaceholder={t.events.filterRepo}
          filters={
            <AppSelect
              layout="compact"
              value={stateFilter}
              onValueChange={(v) => {
                setStateFilter(v)
                setPage(1)
              }}
              ariaLabel={t.queues.historyAllStates}
              options={stateOptions}
            />
          }
          trailing={<AppTableColumnSettings controller={columnSettings} hideBelow="lg" />}
          appliedFilters={appliedFilters}
          onResetAll={() => {
            setRepoFilter('')
            setStateFilter('')
            setPage(1)
          }}
        />
      }
    >
      <div className={cn('transition-opacity duration-[var(--app-motion-ui)]', isPlaceholderData && 'opacity-60')}>
        <AppDataTable
          columns={columns}
          columnSettings={columnSettings}
          rows={items}
          rowKey={(item) => item.id}
          loading={isLoading}
          error={isError ? t.dataTable.errorTitle : undefined}
          onRetry={() => void refetch()}
          empty={<EmptyState icon={History} title={t.queues.historyEmpty} />}
          mobileCardsTestId="queue-history-mobile-cards"
          renderMobileCard={(item) => (
            <QueueHistoryMobileCard
              item={item}
              locale={locale}
              canOperate={canOperate}
              retryPending={retryMut.isPending}
              renderOutcomeBadges={renderOutcomeBadges}
              onRetry={setRetryTarget}
            />
          )}
          pagination={{
            mode: 'server',
            page,
            pageSize,
            total,
            onPageChange: setPage,
            onPageSizeChange: (nextSize) => {
              setPageSize(nextSize)
              setPage(1)
            },
          }}
        />
      </div>

      <ConfirmDialog
        open={Boolean(retryTarget)}
        onOpenChange={(open) => !open && setRetryTarget(null)}
        title={t.queues.retryConfirmTitle}
        description={
          retryTarget
            ? `${retryTarget.repo_full_name}#${retryTarget.pr_number} — ${t.queues.retryConfirmDesc}`
            : t.queues.retryConfirmDesc
        }
        confirmLabel={t.queues.retry}
        cancelLabel={t.status.cancel}
        loading={retryMut.isPending}
        onConfirm={() => {
          if (retryTarget) retryMut.mutate(retryTarget)
        }}
      />
    </AppListPanel>
  )
}
