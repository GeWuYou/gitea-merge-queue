import { useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import {
  ChevronLeft,
  ChevronRight,
  ExternalLink,
  History,
  RotateCcw,
  Search,
} from 'lucide-react'
import { api, type QueueHistoryItem } from '@/api/client'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card } from '@/components/ui/card'
import { QueueDiagnosticButton } from './QueueDiagnosticButton'
import { AppSelect, ConfirmDialog, EmptyState, Input, Skeleton } from '@/components/ui/controls'
import { getEjectCategoryMeta } from '@/lib/eventMeta'
import { useAuthCapabilities } from '@/lib/useAuthCapabilities'
import { formatDuration, formatRelativeTime, shortSha } from '@/lib/utils'
import { getMessages } from '@/locales'
import { useUIStore } from '@/stores/uiStore'

interface QueueHistoryTableProps {
  initialRepo?: string
  initialState?: string
}

const PAGE_SIZE = 20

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
  const [retryTarget, setRetryTarget] = useState<QueueHistoryItem | null>(null)

  const { data, isLoading } = useQuery({
    queryKey: ['queue-history', repoFilter, stateFilter, page],
    queryFn: () =>
      api.listQueueHistory({
        repo: repoFilter.trim() || undefined,
        state: stateFilter || undefined,
        limit: PAGE_SIZE,
        offset: (page - 1) * PAGE_SIZE,
      }),
    refetchInterval: 10_000,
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
      showToast('error', e.message)
    },
  })

  const items = data?.items ?? []
  const total = data?.total ?? 0
  const totalPages = Math.max(1, Math.ceil(total / PAGE_SIZE))

  return (
    <Card className="overflow-hidden">
      <div className="px-4 sm:px-5 py-3.5 sm:py-4 border-b border-[var(--app-border)] flex flex-col sm:flex-row sm:items-center gap-2.5 sm:gap-3">
        <div className="relative w-full sm:flex-1 sm:max-w-sm">
          <Search className="h-4 w-4 text-[var(--app-fg-faint)] absolute left-3 top-2.5" />
          <Input
            value={repoFilter}
            onChange={(e) => {
              setRepoFilter(e.target.value)
              setPage(1)
            }}
            placeholder={t.events.filterRepo}
            className="pl-9"
          />
        </div>
        <AppSelect
          value={stateFilter}
          onValueChange={(v) => {
            setStateFilter(v)
            setPage(1)
          }}
          className="w-full sm:w-48"
          ariaLabel={t.queues.historyAllStates}
          options={[
            { value: '', label: t.queues.historyAllStates },
            { value: 'MERGED', label: t.queues.historyStateMerged },
            { value: 'EJECTED', label: t.queues.historyStateEjected },
            { value: 'REMOVED', label: t.queues.historyStateRemoved },
          ]}
        />
      </div>

      {isLoading ? (
        <div className="p-4 sm:p-5 space-y-3">
          <Skeleton className="h-11 w-full" />
          <Skeleton className="h-11 w-full" />
          <Skeleton className="h-11 w-full" />
        </div>
      ) : items.length === 0 ? (
        <div className="p-5 sm:p-6">
          <EmptyState icon={History} title={t.queues.historyEmpty} />
        </div>
      ) : (
        <>
          {/* Mobile & Tablet Compact Cards (< lg, Aruhaia AppDataTable pattern) */}
          <div className="lg:hidden p-3.5 grid grid-cols-1 md:grid-cols-2 gap-3" data-testid="queue-history-mobile-cards">
            {items.map((item) => {
              const catMeta = item.state === 'EJECTED' ? getEjectCategoryMeta(item.eject_category, locale) : null
              return (
                <article
                  key={item.id}
                  className="rounded-xl border border-[var(--app-border)] bg-[var(--app-surface-muted)]/35 p-3.5 space-y-2.5"
                >
                  <div className="space-y-1">
                    <div className="flex items-start gap-2 min-w-0">
                      <Badge variant="neutral" className="shrink-0 mt-0.5">
                        #{item.pr_number}
                      </Badge>
                      <a
                        href={item.html_url || '#'}
                        target="_blank"
                        rel="noreferrer"
                        className="text-sm font-semibold text-[var(--app-fg)] hover:text-[var(--app-primary-text)] hover:underline line-clamp-2 min-w-0"
                      >
                        {item.title}
                      </a>
                    </div>
                    <div className="flex items-center flex-wrap gap-x-2 gap-y-0.5 text-[11px] text-[var(--app-fg-faint)] font-mono">
                      <span className="break-all">{item.repo_full_name}</span>
                      <span>· {shortSha(item.head_sha)}</span>
                      {item.author && <span>· @{item.author}</span>}
                    </div>
                  </div>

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
                  </div>

                  {item.last_error && (
                    <p className="text-xs text-[var(--app-fg-muted)] line-clamp-2 break-words leading-relaxed">
                      {item.last_error}
                    </p>
                  )}

                  <div className="grid grid-cols-3 gap-2 rounded-lg border border-[var(--app-border)] bg-[var(--app-surface)] px-2.5 py-2 text-xs">
                    <div>
                      <div className="text-[10px] text-[var(--app-fg-faint)]">{t.queues.historyColDuration}</div>
                      <div className="font-semibold tabular-nums text-[var(--app-fg)]">
                        {formatDuration(item.lead_time_sec)}
                      </div>
                    </div>
                    <div>
                      <div className="text-[10px] text-[var(--app-fg-faint)]">{t.queues.historyColUpdates}</div>
                      <div className="font-semibold tabular-nums text-[var(--app-fg)]">
                        {item.branch_update_count}
                      </div>
                    </div>
                    <div>
                      <div className="text-[10px] text-[var(--app-fg-faint)]">{t.queues.historyColCompleted}</div>
                      <div className="tabular-nums text-[var(--app-fg-muted)] truncate">
                        {formatRelativeTime(item.completed_at, locale)}
                      </div>
                    </div>
                  </div>

                  <div className="flex flex-wrap items-center gap-2 pt-1">
                      <QueueDiagnosticButton repo={item.repo_full_name} pr={item.pr_number} attemptId={item.id} />
                      {item.last_ci_url && (
                        <Button variant="outline" size="sm" className="flex-1" asChild>
                          <a href={item.last_ci_url} target="_blank" rel="noreferrer">
                            <ExternalLink className="h-3.5 w-3.5" />
                            <span>{t.dashboard.viewCI}</span>
                          </a>
                        </Button>
                      )}
                      {canOperate && item.state === 'EJECTED' && (
                        <Button
                          variant="default"
                          size="sm"
                          className="flex-1"
                          onClick={() => setRetryTarget(item)}
                          disabled={retryMut.isPending}
                        >
                          <RotateCcw className="h-3.5 w-3.5" />
                          <span>{t.queues.retry}</span>
                        </Button>
                      )}
                  </div>
                </article>
              )
            })}
          </div>

          {/* Desktop Table (>= lg) */}
          <div className="hidden lg:block overflow-x-auto">
            <table className="w-full text-left text-sm">
            <thead className="border-b border-[var(--app-border)] bg-[var(--app-surface-muted)]/60 text-xs text-[var(--app-fg-muted)]">
              <tr>
                <th className="px-5 py-3 font-semibold">{t.queues.historyColPR}</th>
                <th className="px-4 py-3 font-semibold">{t.queues.historyColResult}</th>
                <th className="px-4 py-3 font-semibold">{t.queues.historyColDuration}</th>
                <th className="px-4 py-3 font-semibold text-right">{t.queues.historyColUpdates}</th>
                <th className="px-4 py-3 font-semibold">{t.queues.historyColCompleted}</th>
                <th className="px-5 py-3 font-semibold text-right">{t.queues.historyColActions}</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-[var(--app-border)]">
              {items.map((item) => {
                const catMeta = item.state === 'EJECTED' ? getEjectCategoryMeta(item.eject_category, locale) : null
                return (
                  <tr key={item.id} className="hover:bg-[var(--app-surface-hover)] transition-colors">
                    <td className="px-5 py-3.5 max-w-[340px]">
                      <div className="flex items-center gap-2 min-w-0">
                        <Badge variant="neutral">#{item.pr_number}</Badge>
                        <a
                          href={item.html_url || '#'}
                          target="_blank"
                          rel="noreferrer"
                          className="font-medium text-[var(--app-fg)] hover:text-[var(--app-primary-text)] hover:underline truncate"
                          title={item.title}
                        >
                          {item.title}
                        </a>
                      </div>
                      <div className="mt-1 flex items-center flex-wrap gap-2 text-[11px] text-[var(--app-fg-faint)] font-mono">
                        <span>{item.repo_full_name}</span>
                        <span>· {shortSha(item.head_sha)}</span>
                        {item.author && <span>· @{item.author}</span>}
                      </div>
                    </td>

                    <td className="px-4 py-3.5 max-w-[260px]">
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
                      </div>
                      {item.last_error && (
                        <p
                          className="text-xs text-[var(--app-fg-muted)] mt-1 line-clamp-2 break-words"
                          title={item.last_error}
                        >
                          {item.last_error}
                        </p>
                      )}
                    </td>

                    <td className="px-4 py-3.5 whitespace-nowrap">
                      <div className="text-xs font-semibold tabular-nums text-[var(--app-fg)]">
                        {formatDuration(item.lead_time_sec)}
                      </div>
                      {(item.wait_time_sec != null || item.ci_time_sec != null) && (
                        <div className="text-[11px] text-[var(--app-fg-faint)] tabular-nums mt-0.5">
                          W {formatDuration(item.wait_time_sec)} · CI {formatDuration(item.ci_time_sec)}
                        </div>
                      )}
                    </td>

                    <td className="px-4 py-3.5 text-right whitespace-nowrap text-xs tabular-nums text-[var(--app-fg-muted)]">
                      {item.branch_update_count}
                    </td>

                    <td
                      className="px-4 py-3.5 whitespace-nowrap text-xs text-[var(--app-fg-muted)] tabular-nums"
                      title={new Date(item.completed_at).toLocaleString()}
                    >
                      {formatRelativeTime(item.completed_at, locale)}
                    </td>

                    <td className="px-5 py-3.5 text-right whitespace-nowrap">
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
                          <Button
                            variant="outline"
                            size="sm"
                            onClick={() => setRetryTarget(item)}
                            disabled={retryMut.isPending}
                          >
                            <RotateCcw className="h-3.5 w-3.5" />
                            <span>{t.queues.retry}</span>
                          </Button>
                        )}
                      </div>
                    </td>
                  </tr>
                )
              })}
            </tbody>
          </table>
          </div>
        </>
      )}

      {/* Pagination Bar */}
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
              onClick={() => setPage((p) => Math.max(1, p - 1))}
            >
              <ChevronLeft className="h-3.5 w-3.5" />
              <span>{t.queues.prevPage}</span>
            </Button>
            <Button
              variant="outline"
              size="sm"
              disabled={page >= totalPages}
              onClick={() => setPage((p) => Math.min(totalPages, p + 1))}
            >
              <span>{t.queues.nextPage}</span>
              <ChevronRight className="h-3.5 w-3.5" />
            </Button>
          </div>
        </div>
      )}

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
    </Card>
  )
}
