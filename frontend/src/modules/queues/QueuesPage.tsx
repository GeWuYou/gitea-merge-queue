import { useEffect, useMemo, useState } from 'react'
import { Link, useSearchParams } from 'react-router-dom'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { GitPullRequest, History, RefreshCw, Search, Sliders } from 'lucide-react'
import { api, type RepoQueueView } from '@/api/client'
import { Button } from '@/components/ui/button'
import { DomainCard } from '@/components/ui/card'
import {
  ConfirmDialog,
  EmptyState,
  Input,
  PageHeader,
  Skeleton,
  Tabs,
  TabsContent,
  TabsList,
  TabsTrigger,
} from '@/components/ui/controls'
import { EjectConfirmDialog } from '@/components/ui/EjectConfirmDialog'
import { useAuthCapabilities } from '@/lib/useAuthCapabilities'
import { useQueueControlMutations } from '@/lib/useQueueControlMutations'
import { useAdaptiveRefetchInterval } from '@/lib/useRealtimeStream'
import { cn } from '@/lib/utils'
import { resolveApiErrorMessage } from '@/api/clientError'
import { getMessages } from '@/locales'
import { useUIStore } from '@/stores/uiStore'
import { QueueHistoryTable } from './QueueHistoryTable'
import { getActiveBatches, isRepoQueueActive, RepoQueueCard } from './RepoQueueCard'

type QueueStatusFilter = 'all' | 'active' | 'paused'

function parseQueueStatusFilter(raw: string | null): QueueStatusFilter {
  if (raw === 'active' || raw === 'paused') return raw
  return 'all'
}

function splitRepo(full: string): [string, string] {
  const idx = full.indexOf('/')
  return idx > 0 ? [full.slice(0, idx), full.slice(idx + 1)] : [full, '']
}

export function QueuesPage() {
  const { locale, showToast } = useUIStore()
  const t = getMessages(locale)
  const qc = useQueryClient()
  const { can } = useAuthCapabilities()
  const canOperate = can('queues.operate')
  const [searchParams, setSearchParams] = useSearchParams()

  const activeTab = searchParams.get('tab') === 'history' ? 'history' : 'live'
  const statusFilter = parseQueueStatusFilter(searchParams.get('status'))
  const initialRepo = searchParams.get('repo') ?? ''
  const initialState = searchParams.get('state') ?? ''

  const [query, setQuery] = useState(initialRepo)
  const [ejectTarget, setEjectTarget] = useState<{ full: string; pr: number } | null>(null)
  const [abortBatchTarget, setAbortBatchTarget] = useState<string | null>(null)
  const [nowMs, setNowMs] = useState(() => Date.now())

  const queuesPollMs = useAdaptiveRefetchInterval(5000)
  const {
    data: queuesData,
    isLoading: loadingQueues,
    isError: queuesError,
    refetch: refetchQueues,
  } = useQuery({
    queryKey: ['queues'],
    queryFn: api.listQueues,
    refetchInterval: queuesPollMs,
  })
  const { data: analytics } = useQuery({
    queryKey: ['analytics', '30d', '', 0],
    queryFn: () => api.getAnalytics({ window: '30d' }),
    staleTime: 30_000,
  })

  const queues = useMemo(() => queuesData?.queues ?? [], [queuesData?.queues])
  const hasAnyActive = queues.some((q) => Boolean(q.active_head) || getActiveBatches(q).length > 0)

  useEffect(() => {
    if (!hasAnyActive) return
    const timer = window.setInterval(() => setNowMs(Date.now()), 1000)
    return () => window.clearInterval(timer)
  }, [hasAnyActive])

  const avgLeadByRepo = useMemo(() => {
    const m = new Map<string, number>()
    for (const r of analytics?.repos ?? []) {
      if (r.avg_lead_time_sec && r.avg_lead_time_sec > 0) {
        m.set(r.repo_full_name.toLowerCase(), r.avg_lead_time_sec)
      }
    }
    return m
  }, [analytics?.repos])

  const searchMatchedQueues = useMemo(() => {
    const q = query.trim().toLowerCase()
    if (!q) return queues
    return queues.filter(
      (item) => item.repo_full_name.toLowerCase().includes(q) || (item.pool_name || '').toLowerCase().includes(q),
    )
  }, [queues, query])

  const statusCounts = useMemo(() => {
    let active = 0
    let paused = 0
    for (const item of searchMatchedQueues) {
      if (isRepoQueueActive(item)) active += 1
      if (item.paused) paused += 1
    }
    return { all: searchMatchedQueues.length, active, paused }
  }, [searchMatchedQueues])

  const filteredQueues = useMemo(() => {
    if (statusFilter === 'active') return searchMatchedQueues.filter(isRepoQueueActive)
    if (statusFilter === 'paused') return searchMatchedQueues.filter((item) => item.paused)
    return searchMatchedQueues
  }, [searchMatchedQueues, statusFilter])

  const refreshAll = () => {
    void qc.invalidateQueries({ queryKey: ['queues'] })
    void qc.invalidateQueries({ queryKey: ['queue-history'] })
    void qc.invalidateQueries({ queryKey: ['overview'] })
    void qc.invalidateQueries({ queryKey: ['analytics'] })
  }

  const { reconcileAllMut, reconcileMut, ejectMut } = useQueueControlMutations({
    reconcileAllDoneLabel: t.dashboard.reconcileAllDone,
    reconcileRepoDoneLabel: t.dashboard.reconcile,
    onRefresh: refreshAll,
    onEjected: () => setEjectTarget(null),
  })

  const pauseToggleMut = useMutation({
    mutationFn: ({ full, paused }: { full: string; paused: boolean }) => {
      const [o, r] = splitRepo(full)
      return paused ? api.resumeRepo(o, r) : api.pauseRepo(o, r)
    },
    onSuccess: refreshAll,
    onError: (e: Error) => showToast('error', resolveApiErrorMessage(e, t.apiErrors)),
  })

  const promoteMut = useMutation({
    mutationFn: ({ full, pr }: { full: string; pr: number }) => {
      const [o, r] = splitRepo(full)
      return api.promoteItem(o, r, pr)
    },
    onSuccess: refreshAll,
    onError: (e: Error) => showToast('error', resolveApiErrorMessage(e, t.apiErrors)),
  })

  const abortBatchMut = useMutation({
    mutationFn: (full: string) => {
      const [o, r] = splitRepo(full)
      return api.abortRepoBatch(o, r)
    },
    onSuccess: () => {
      setAbortBatchTarget(null)
      showToast('success', t.queues.batchAborted)
      refreshAll()
    },
    onError: (e: Error) => showToast('error', resolveApiErrorMessage(e, t.apiErrors)),
  })

  const handleTabChange = (nextTab: string) => {
    setSearchParams(
      (prev) => {
        const next = new URLSearchParams(prev)
        if (nextTab === 'history') next.set('tab', 'history')
        else next.delete('tab')
        return next
      },
      { replace: true },
    )
  }

  const handleStatusFilterChange = (nextStatus: QueueStatusFilter) => {
    setSearchParams(
      (prev) => {
        const next = new URLSearchParams(prev)
        if (nextStatus === 'all') next.delete('status')
        else next.set('status', nextStatus)
        return next
      },
      { replace: true },
    )
  }

  const statusFilterTabs: { id: QueueStatusFilter; label: string }[] = [
    { id: 'all', label: t.queues.filterAll.replace('{count}', String(statusCounts.all)) },
    { id: 'active', label: t.queues.filterActive.replace('{count}', String(statusCounts.active)) },
    { id: 'paused', label: t.queues.filterPaused.replace('{count}', String(statusCounts.paused)) },
  ]

  return (
    <div className="space-y-4 sm:space-y-6">
      <PageHeader
        title={t.queues.title}
        description={t.queues.subtitle}
        actions={
          canOperate ? (
            <Button
              variant="outline"
              size="sm"
              onClick={() => reconcileAllMut.mutate()}
              disabled={reconcileAllMut.isPending}
              className="w-full sm:w-auto"
            >
              <RefreshCw className={cn('h-3.5 w-3.5', reconcileAllMut.isPending && 'animate-spin')} />
              <span>{t.dashboard.reconcileAll}</span>
            </Button>
          ) : undefined
        }
      />

      <Tabs value={activeTab} onValueChange={handleTabChange} className="space-y-4 sm:space-y-5">
        <TabsList>
          <TabsTrigger value="live">
            <GitPullRequest className="h-4 w-4" />
            <span>{t.queues.tabLive}</span>
          </TabsTrigger>
          <TabsTrigger value="history">
            <History className="h-4 w-4" />
            <span>{t.queues.tabHistory}</span>
          </TabsTrigger>
        </TabsList>

        <TabsContent value="live" className="space-y-4 sm:space-y-5">
          <div className="flex flex-col sm:flex-row sm:items-center justify-between gap-2.5 sm:gap-3">
            <div className="relative w-full sm:w-80">
              <Search className="h-4 w-4 text-[var(--app-fg-faint)] absolute left-3 top-2.5" />
              <Input
                value={query}
                onChange={(e) => setQuery(e.target.value)}
                placeholder={t.queues.searchRepo}
                aria-label={t.queues.searchRepo}
                className="pl-9"
              />
            </div>
            <div
              role="group"
              aria-label={t.queues.statusFilterLabel}
              className="grid grid-cols-3 sm:inline-flex items-center rounded-xl border border-[var(--app-border)] bg-[var(--app-surface)] p-1 shadow-2xs w-full sm:w-auto"
            >
              {statusFilterTabs.map((tab) => {
                const active = statusFilter === tab.id
                return (
                  <button
                    key={tab.id}
                    type="button"
                    onClick={() => handleStatusFilterChange(tab.id)}
                    aria-pressed={active}
                    className={cn(
                      'rounded-lg px-2.5 sm:px-3 min-h-9 sm:min-h-8 py-1.5 text-xs font-medium transition-colors cursor-pointer whitespace-nowrap text-center tabular-nums focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--app-ring)]',
                      active
                        ? 'bg-[var(--app-primary-soft)] text-[var(--app-primary-text)] shadow-2xs'
                        : 'text-[var(--app-fg-muted)] hover:text-[var(--app-fg)]',
                    )}
                  >
                    {tab.label}
                  </button>
                )
              })}
            </div>
          </div>

          <DomainCard title={t.dashboard.repoQueues} description={t.dashboard.repoQueuesDesc} icon={GitPullRequest}>
            {queuesError && !queuesData ? (
              <div
                role="alert"
                className="rounded-xl border border-[var(--app-danger-border)] bg-[var(--app-danger-soft)] px-4 py-3 flex flex-wrap items-center justify-between gap-2 text-xs font-medium text-[var(--app-danger)]"
              >
                <span>{t.status.loadFailed}</span>
                <Button
                  variant="outline"
                  size="sm"
                  className="h-8 text-xs bg-[var(--app-surface)]"
                  onClick={() => void refetchQueues()}
                >
                  {t.status.retry}
                </Button>
              </div>
            ) : loadingQueues ? (
              <div className="space-y-3">
                <Skeleton className="h-28 w-full" />
              </div>
            ) : queues.length > 0 && filteredQueues.length === 0 ? (
              <EmptyState
                icon={GitPullRequest}
                title={t.queues.filterNoMatch}
                action={
                  <Button
                    variant="outline"
                    size="sm"
                    onClick={() => {
                      setQuery('')
                      handleStatusFilterChange('all')
                    }}
                  >
                    <span>{t.queues.clearFilters}</span>
                  </Button>
                }
              />
            ) : filteredQueues.length === 0 ? (
              <EmptyState
                icon={GitPullRequest}
                title={t.dashboard.noRepos}
                action={
                  <Button variant="outline" size="sm" asChild>
                    <Link to="/policies">
                      <Sliders className="h-3.5 w-3.5" />
                      <span>{t.nav.policies}</span>
                    </Link>
                  </Button>
                }
              />
            ) : (
              <div className="space-y-4">
                {filteredQueues.map((q: RepoQueueView) => (
                  <RepoQueueCard
                    key={q.repo_full_name}
                    queue={q}
                    avgLeadSec={avgLeadByRepo.get(q.repo_full_name.toLowerCase())}
                    nowMs={nowMs}
                    locale={locale}
                    canOperate={canOperate}
                    reconcilePending={reconcileMut.isPending}
                    pausePending={pauseToggleMut.isPending}
                    promotePending={promoteMut.isPending}
                    onReconcile={(full) => reconcileMut.mutate(full)}
                    onTogglePause={(full, paused) => pauseToggleMut.mutate({ full, paused })}
                    onPromote={(full, pr) => promoteMut.mutate({ full, pr })}
                    onEject={setEjectTarget}
                    onAbortBatch={setAbortBatchTarget}
                  />
                ))}
              </div>
            )}
          </DomainCard>
        </TabsContent>

        <TabsContent value="history">
          <QueueHistoryTable initialRepo={initialRepo} initialState={initialState} />
        </TabsContent>
      </Tabs>

      <EjectConfirmDialog
        target={ejectTarget}
        title={t.dashboard.ejectConfirmTitle}
        description={t.dashboard.ejectConfirmDesc}
        confirmLabel={t.dashboard.eject}
        cancelLabel={t.status.cancel}
        loading={ejectMut.isPending}
        onClose={() => setEjectTarget(null)}
        onConfirm={(target) => ejectMut.mutate(target)}
      />
      <ConfirmDialog
        open={Boolean(abortBatchTarget)}
        onOpenChange={(open) => !open && setAbortBatchTarget(null)}
        title={t.queues.batchAbortConfirmTitle}
        description={
          abortBatchTarget ? `${abortBatchTarget} — ${t.queues.batchAbortConfirmDesc}` : t.queues.batchAbortConfirmDesc
        }
        confirmLabel={t.queues.batchAbort}
        cancelLabel={t.status.cancel}
        danger
        loading={abortBatchMut.isPending}
        onConfirm={() => {
          if (abortBatchTarget) abortBatchMut.mutate(abortBatchTarget)
        }}
      />
    </div>
  )
}
