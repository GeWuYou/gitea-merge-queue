import { useEffect, useMemo, useState } from 'react'
import { Link, useSearchParams } from 'react-router-dom'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import {
  ArrowUp,
  CheckCircle2,
  Clock,
  ExternalLink,
  GitBranch,
  GitPullRequest,
  History,
  Layers,
  Pause,
  Play,
  RefreshCw,
  Search,
  Sliders,
  XCircle,
} from 'lucide-react'
import { api, type RepoQueueView } from '@/api/client'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { DomainCard } from '@/components/ui/card'
import { ConfirmDialog, EmptyState, Input, PageHeader, Skeleton, Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/controls'
import { StateStepper } from '@/modules/dashboard/StateStepper'
import { QueueHistoryTable } from './QueueHistoryTable'
import { QueueDiagnosticButton } from './QueueDiagnosticButton'
import { RealtimeStatusBadge } from './RealtimeStatusBadge'
import { useAuthCapabilities } from '@/lib/useAuthCapabilities'
import { useAdaptiveRefetchInterval } from '@/lib/useRealtimeStream'
import { cn, formatDuration, formatElapsedSince, formatRelativeTime, shortSha } from '@/lib/utils'
import { getMessages } from '@/locales'
import { useUIStore } from '@/stores/uiStore'

type QueueStatusFilter = 'all' | 'active' | 'paused'

function isRepoQueueActive(item: RepoQueueView): boolean {
  return Boolean(item.active_batch) || Boolean(item.active_head) || item.items.length > 0
}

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
  const { data: queuesData, isLoading: loadingQueues, isFetching } = useQuery({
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
  const hasAnyActive = queues.some((q) => Boolean(q.active_head) || Boolean(q.active_batch))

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
      (item) =>
        item.repo_full_name.toLowerCase().includes(q) ||
        (item.pool_name || '').toLowerCase().includes(q),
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

  const reconcileAllMut = useMutation({
    mutationFn: api.reconcileAll,
    onSuccess: () => {
      showToast('success', t.dashboard.reconcileAllDone)
      refreshAll()
    },
    onError: (e: Error) => showToast('error', e.message),
  })

  const reconcileMut = useMutation({
    mutationFn: (full: string) => {
      const [o, r] = splitRepo(full)
      return api.reconcileRepo(o, r)
    },
    onSuccess: () => {
      showToast('success', t.dashboard.reconcile)
      refreshAll()
    },
    onError: (e: Error) => showToast('error', e.message),
  })

  const pauseToggleMut = useMutation({
    mutationFn: ({ full, paused }: { full: string; paused: boolean }) => {
      const [o, r] = splitRepo(full)
      return paused ? api.resumeRepo(o, r) : api.pauseRepo(o, r)
    },
    onSuccess: refreshAll,
    onError: (e: Error) => showToast('error', e.message),
  })

  const promoteMut = useMutation({
    mutationFn: ({ full, pr }: { full: string; pr: number }) => {
      const [o, r] = splitRepo(full)
      return api.promoteItem(o, r, pr)
    },
    onSuccess: refreshAll,
    onError: (e: Error) => showToast('error', e.message),
  })

  const ejectMut = useMutation({
    mutationFn: ({ full, pr }: { full: string; pr: number }) => {
      const [o, r] = splitRepo(full)
      return api.ejectItem(o, r, pr)
    },
    onSuccess: () => {
      setEjectTarget(null)
      refreshAll()
    },
    onError: (e: Error) => showToast('error', e.message),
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
    onError: (e: Error) => showToast('error', e.message),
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
    <div className="space-y-6">
      <PageHeader
        title={t.queues.title}
        description={t.queues.subtitle}
        actions={
          <div className="flex flex-wrap items-center gap-2 w-full sm:w-auto">
            <RealtimeStatusBadge />
            {canOperate && (
              <Button
                variant="outline"
                size="sm"
                onClick={() => reconcileAllMut.mutate()}
                disabled={reconcileAllMut.isPending}
                className="flex-1 sm:flex-none"
              >
                <RefreshCw className={cn('h-3.5 w-3.5', reconcileAllMut.isPending && 'animate-spin')} />
                <span>{t.dashboard.reconcileAll}</span>
              </Button>
            )}
            <Button
              variant="outline"
              size="sm"
              onClick={refreshAll}
              disabled={isFetching}
              className="flex-1 sm:flex-none"
            >
              <RefreshCw className={cn('h-3.5 w-3.5', isFetching && 'animate-spin')} />
              <span>{t.status.refresh}</span>
            </Button>
          </div>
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
                      'rounded-lg px-2.5 sm:px-3 py-1.5 text-xs font-medium transition-colors cursor-pointer whitespace-nowrap text-center tabular-nums',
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

          <DomainCard
            title={t.dashboard.repoQueues}
            description={t.dashboard.repoQueuesDesc}
            icon={GitPullRequest}
          >
            {loadingQueues ? (
              <div className="space-y-3">
                <Skeleton className="h-28 w-full" />
              </div>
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
                {filteredQueues.map((q: RepoQueueView) => {
                  const avgLeadSec = avgLeadByRepo.get(q.repo_full_name.toLowerCase())
                  return (
                    <div
                      key={q.repo_full_name}
                      className="rounded-xl border border-[var(--app-border)] bg-[var(--app-surface-muted)]/35 overflow-hidden"
                    >
                      <div className="flex flex-col sm:flex-row sm:items-center justify-between gap-2.5 px-3.5 sm:px-4 py-3 sm:py-3.5 bg-[var(--app-surface)] border-b border-[var(--app-border)]">
                        <div className="flex items-center flex-wrap gap-1.5 sm:gap-2 min-w-0">
                          <span className="font-mono text-sm font-semibold text-[var(--app-fg)] break-all sm:truncate">
                            {q.repo_full_name}
                          </span>
                          {q.pool_name && (
                            <Badge variant="neutral">{t.queues.poolBadge.replace('{pool}', q.pool_name)}</Badge>
                          )}
                          <Badge variant={q.enrollment_mode === 'auto_ready' ? 'info' : 'neutral'}>
                            {q.enrollment_mode === 'auto_ready'
                              ? t.dashboard.enrollmentAutoReady
                              : t.dashboard.enrollmentLabel}
                          </Badge>
                          {q.batch_enabled && (
                            <Badge variant="primary">
                              <Layers className="h-3 w-3" />
                              {t.queues.batchBadge}
                            </Badge>
                          )}
                          {q.paused && (
                            <Badge variant="warning" dot>
                              {t.status.paused}
                            </Badge>
                          )}
                          {q.dry_run && <Badge variant="warning">{t.status.dryRun}</Badge>}
                        </div>
                        {canOperate && (
                          <div className="grid grid-cols-2 sm:flex sm:items-center gap-2 shrink-0">
                            <Button
                              size="sm"
                              variant="outline"
                              onClick={() => reconcileMut.mutate(q.repo_full_name)}
                              disabled={reconcileMut.isPending}
                            >
                              <RefreshCw className="h-3.5 w-3.5" />
                              <span>{t.dashboard.reconcile}</span>
                            </Button>
                            <Button
                              size="sm"
                              variant={q.paused ? 'default' : 'secondary'}
                              onClick={() => pauseToggleMut.mutate({ full: q.repo_full_name, paused: q.paused })}
                            >
                              {q.paused ? <Play className="h-3.5 w-3.5" /> : <Pause className="h-3.5 w-3.5" />}
                              <span>{q.paused ? t.dashboard.resume : t.dashboard.pause}</span>
                            </Button>
                          </div>
                        )}
                      </div>

                      <div className="p-2.5 sm:p-4 space-y-3 sm:space-y-4">
                        {/* Active Speculative Batch */}
                        {q.active_batch ? (
                          <div className="rounded-xl border border-[var(--app-primary-border)] bg-[var(--app-surface)] p-3 sm:p-4 space-y-3 shadow-2xs">
                            <div className="flex flex-col sm:flex-row sm:items-center justify-between gap-2.5">
                              <div className="flex items-start sm:items-center flex-wrap gap-1.5 sm:gap-2 min-w-0">
                                <Badge variant="primary">
                                  <Layers className="h-3 w-3" />
                                  {t.queues.batchTitle.replace('{id}', String(q.active_batch.id))}
                                </Badge>
                                <span className="font-mono text-xs text-[var(--app-fg-muted)]">
                                  {q.active_batch.batch_branch} → {q.active_batch.base_branch}
                                </span>
                                <span className="font-mono text-xs text-[var(--app-fg-faint)]">
                                  {shortSha(q.active_batch.batch_head_sha)}
                                </span>
                                {q.active_batch.batch_pr_url && (
                                  <a
                                    href={q.active_batch.batch_pr_url}
                                    target="_blank"
                                    rel="noreferrer"
                                    className="inline-flex items-center gap-1 text-xs font-medium text-[var(--app-primary-text)] hover:underline"
                                  >
                                    {t.queues.batchPRLink.replace('{pr}', String(q.active_batch.batch_pr_number))}
                                    <ExternalLink className="h-3.5 w-3.5" />
                                  </a>
                                )}
                              </div>
                              {canOperate && (
                                <Button
                                  size="sm"
                                  variant="danger"
                                  className="w-full sm:w-auto shrink-0"
                                  onClick={() => setAbortBatchTarget(q.repo_full_name)}
                                >
                                  <XCircle className="h-3.5 w-3.5" />
                                  <span>{t.queues.batchAbort}</span>
                                </Button>
                              )}
                            </div>

                            <div className="flex items-center flex-wrap gap-1.5 text-xs">
                              <span className="text-[var(--app-fg-muted)]">{t.queues.batchMembers}:</span>
                              {q.active_batch.member_prs.map((n) => (
                                <QueueDiagnosticButton key={n} repo={q.repo_full_name} pr={n} compact />
                              ))}
                            </div>

                            <StateStepper state={q.active_batch.state === 'MERGING' ? 'MERGING' : 'WAITING_CI'} />

                            <div className="flex flex-wrap items-center justify-between gap-x-3 gap-y-2 pt-2 border-t border-[var(--app-border)]/70 text-xs text-[var(--app-fg-muted)] min-w-0">
                              <span className="min-w-0 max-w-full font-mono break-words line-clamp-2 sm:truncate">
                                {q.active_batch.last_ci_summary || q.active_batch.batch_branch}
                              </span>
                              <div className="flex min-w-0 max-w-full items-center flex-wrap gap-x-3 gap-y-1.5 tabular-nums">
                                <span className="inline-flex flex-wrap items-center gap-1 min-w-0">
                                  <Clock className="h-3.5 w-3.5 text-[var(--app-fg-faint)] shrink-0" />
                                  <span>{t.queues.stageElapsed}:</span>
                                  <strong className="text-[var(--app-fg)]">
                                    {formatElapsedSince(q.active_batch.state_entered_at, nowMs)}
                                  </strong>
                                  {q.active_batch.ci_timeout_min && (
                                    <span className="text-[var(--app-fg-faint)]">
                                      ({t.queues.timeoutLimit} {q.active_batch.ci_timeout_min}m)
                                    </span>
                                  )}
                                </span>
                                {q.active_batch.last_ci_url && (
                                  <a
                                    href={q.active_batch.last_ci_url}
                                    target="_blank"
                                    rel="noreferrer"
                                    className="inline-flex items-center gap-1 text-[var(--app-primary-text)] font-medium hover:underline whitespace-nowrap"
                                  >
                                    {t.dashboard.viewCI}
                                    <ExternalLink className="h-3.5 w-3.5 shrink-0" />
                                  </a>
                                )}
                              </div>
                            </div>
                          </div>
                        ) : q.active_head ? (
                          <div className="rounded-xl border border-[var(--app-primary-border)] bg-[var(--app-surface)] p-3 sm:p-4 space-y-3 shadow-2xs">
                            <div className="flex flex-col sm:flex-row sm:items-center justify-between gap-2.5">
                              <div className="flex items-start sm:items-center flex-wrap gap-1.5 sm:gap-2 min-w-0">
                                <Badge variant="primary">#{q.active_head.pr_number}</Badge>
                                <a
                                  href={q.active_head.html_url || '#'}
                                  target="_blank"
                                  rel="noreferrer"
                                  className="text-sm font-semibold text-[var(--app-fg)] hover:text-[var(--app-primary-text)] hover:underline line-clamp-2 sm:truncate min-w-0"
                                >
                                  {q.active_head.title}
                                </a>
                                <span className="font-mono text-xs text-[var(--app-fg-faint)]">
                                  {shortSha(q.active_head.head_sha)}
                                </span>
                                {(q.active_head.branch_update_count ?? 0) > 0 && (
                                  <Badge variant="info">
                                    <GitBranch className="h-3 w-3" />
                                    {t.queues.branchUpdatesBadge.replace(
                                      '{count}',
                                      String(q.active_head.branch_update_count),
                                    )}
                                  </Badge>
                                )}
                              </div>
                              <div className="flex flex-wrap gap-2">
                                <QueueDiagnosticButton repo={q.repo_full_name} pr={q.active_head.pr_number} />
                                {canOperate && (
                                  <Button
                                    size="sm"
                                    variant="danger"
                                    onClick={() =>
                                      setEjectTarget({ full: q.repo_full_name, pr: q.active_head!.pr_number })
                                    }
                                  >
                                    <XCircle className="h-3.5 w-3.5" />
                                    <span>{t.dashboard.eject}</span>
                                  </Button>
                                )}
                              </div>
                            </div>

                            <StateStepper state={q.active_head.state} />

                            <div className="flex flex-wrap items-center justify-between gap-x-3 gap-y-2 pt-2 border-t border-[var(--app-border)]/70 text-xs text-[var(--app-fg-muted)] min-w-0">
                              <span className="min-w-0 max-w-full font-mono break-words line-clamp-2 sm:truncate">
                                {q.active_head.last_ci_summary ||
                                  `${q.active_head.head_branch} → ${q.active_head.base_branch}`}
                              </span>
                              <div className="flex min-w-0 max-w-full items-center flex-wrap gap-x-3 gap-y-1.5 tabular-nums">
                                <span className="inline-flex flex-wrap items-center gap-1 min-w-0">
                                  <Clock className="h-3.5 w-3.5 text-[var(--app-fg-faint)] shrink-0" />
                                  <span>{t.queues.stageElapsed}:</span>
                                  <strong className="text-[var(--app-fg)]">
                                    {formatElapsedSince(q.active_head.state_entered_at, nowMs)}
                                  </strong>
                                  {q.active_head.ci_timeout_min && (
                                    <span className="text-[var(--app-fg-faint)]">
                                      ({t.queues.timeoutLimit} {q.active_head.ci_timeout_min}m)
                                    </span>
                                  )}
                                </span>
                                {q.active_head.last_ci_url && (
                                  <a
                                    href={q.active_head.last_ci_url}
                                    target="_blank"
                                    rel="noreferrer"
                                    className="inline-flex items-center gap-1 text-[var(--app-primary-text)] font-medium hover:underline whitespace-nowrap"
                                  >
                                    {t.dashboard.viewCI}
                                    <ExternalLink className="h-3.5 w-3.5 shrink-0" />
                                  </a>
                                )}
                                <span className="whitespace-nowrap">{formatRelativeTime(q.active_head.updated_at, locale)}</span>
                              </div>
                            </div>
                          </div>
                        ) : (
                          <div className="rounded-xl border border-[var(--app-border)] bg-[var(--app-surface)] px-4 py-3.5 flex flex-wrap items-center justify-between gap-3">
                            <div className="flex items-center gap-3 min-w-0">
                              <span className="inline-flex h-8 w-8 shrink-0 items-center justify-center rounded-lg bg-[var(--app-success-soft)] text-[var(--app-success)]">
                                <CheckCircle2 className="h-4 w-4" />
                              </span>
                              <div className="min-w-0">
                                <div className="text-sm font-medium text-[var(--app-fg)]">
                                  {t.dashboard.noActive}
                                </div>
                                <div className="text-xs text-[var(--app-fg-muted)]">
                                  {q.enrollment_mode === 'auto_ready'
                                    ? t.dashboard.idleHintAutoReady
                                    : t.dashboard.idleHint}
                                </div>
                              </div>
                            </div>
                          </div>
                        )}

                        {/* Waiting Queue */}
                        {q.items.length > 0 && (
                          <div className="space-y-2">
                            <div className="text-xs font-semibold text-[var(--app-fg-muted)]">
                              {t.dashboard.waitingQueue} ({q.items.length})
                            </div>
                            <div className="divide-y divide-[var(--app-border)] rounded-xl border border-[var(--app-border)] bg-[var(--app-surface)] overflow-hidden">
                              {q.items.map((item, idx) => {
                                const position = idx + (q.active_head ? 1 : 0)
                                const etaSec =
                                  avgLeadSec && position > 0 ? Math.round(avgLeadSec * position) : null
                                return (
                                  <div
                                    key={item.id}
                                    className="px-3.5 sm:px-4 py-3 flex flex-col sm:flex-row sm:items-center justify-between gap-2.5 text-sm hover:bg-[var(--app-surface-hover)] transition-colors"
                                  >
                                    <div className="flex items-start sm:items-center flex-wrap gap-1.5 sm:gap-2 min-w-0">
                                      <Badge variant={item.state === 'WAITING_DEP' ? 'warning' : 'neutral'}>
                                        #{item.pr_number}
                                      </Badge>
                                      <a
                                        href={item.html_url || '#'}
                                        target="_blank"
                                        rel="noreferrer"
                                        className="font-medium text-[var(--app-fg)] hover:text-[var(--app-primary-text)] hover:underline line-clamp-2 sm:truncate min-w-0"
                                      >
                                        {item.title}
                                      </a>
                                      {item.priority_label && <Badge variant="info">{item.priority_label}</Badge>}
                                      {(item.depends_on?.length ?? 0) > 0 && (
                                        <Badge variant="warning">
                                          {t.dashboard.dependsOn}:{' '}
                                          {item.depends_on!.map((d) => `#${d}`).join(', ')}
                                        </Badge>
                                      )}
                                      {etaSec && (
                                        <span className="text-[11px] text-[var(--app-fg-faint)] tabular-nums">
                                          · {t.queues.etaPrefix} ~{formatDuration(etaSec)}
                                        </span>
                                      )}
                                    </div>
                                    <div className="flex flex-wrap items-center sm:justify-end gap-1.5 pt-1 sm:pt-0 border-t sm:border-t-0 border-[var(--app-border)]/60">
                                      <span className="font-mono text-xs text-[var(--app-fg-faint)] mr-1">
                                        {t.queues.weightPrefix.replace('{weight}', String(item.priority_weight))}
                                      </span>
                                      <QueueDiagnosticButton repo={q.repo_full_name} pr={item.pr_number} />
                                      {canOperate && (
                                        <div className="flex items-center gap-1.5">
                                          <Button
                                            size="sm"
                                            variant="ghost"
                                            onClick={() =>
                                              promoteMut.mutate({ full: q.repo_full_name, pr: item.pr_number })
                                            }
                                          >
                                            <ArrowUp className="h-3.5 w-3.5" />
                                            <span>{t.dashboard.promote}</span>
                                          </Button>
                                          <Button
                                            size="iconSm"
                                            variant="ghost"
                                            aria-label={t.dashboard.eject}
                                            onClick={() =>
                                              setEjectTarget({ full: q.repo_full_name, pr: item.pr_number })
                                            }
                                          >
                                            <XCircle className="h-4 w-4 text-[var(--app-danger)]" />
                                          </Button>
                                        </div>
                                      )}
                                    </div>
                                  </div>
                                )
                              })}
                            </div>
                          </div>
                        )}
                      </div>
                    </div>
                  )
                })}
              </div>
            )}
          </DomainCard>
        </TabsContent>

        <TabsContent value="history">
          <QueueHistoryTable initialRepo={initialRepo} initialState={initialState} />
        </TabsContent>
      </Tabs>

      <ConfirmDialog
        open={Boolean(ejectTarget)}
        onOpenChange={(open) => !open && setEjectTarget(null)}
        title={t.dashboard.ejectConfirmTitle}
        description={
          ejectTarget
            ? `${ejectTarget.full}#${ejectTarget.pr} — ${t.dashboard.ejectConfirmDesc}`
            : t.dashboard.ejectConfirmDesc
        }
        confirmLabel={t.dashboard.eject}
        cancelLabel={t.status.cancel}
        danger
        loading={ejectMut.isPending}
        onConfirm={() => {
          if (ejectTarget) ejectMut.mutate(ejectTarget)
        }}
      />
      <ConfirmDialog
        open={Boolean(abortBatchTarget)}
        onOpenChange={(open) => !open && setAbortBatchTarget(null)}
        title={t.queues.batchAbortConfirmTitle}
        description={
          abortBatchTarget
            ? `${abortBatchTarget} — ${t.queues.batchAbortConfirmDesc}`
            : t.queues.batchAbortConfirmDesc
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
