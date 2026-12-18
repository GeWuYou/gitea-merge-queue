import { useState } from 'react'
import { Link } from 'react-router-dom'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import {
  Activity,
  ArrowRight,
  ArrowUp,
  ArrowUpCircle,
  CheckCircle2,
  Cpu,
  ExternalLink,
  GitMerge,
  GitPullRequest,
  Layers,
  Pause,
  Play,
  RefreshCw,
  ScrollText,
  Server,
  ShieldAlert,
  Sliders,
  XCircle,
} from 'lucide-react'
import { api, type RepoQueueView } from '@/api/client'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, DomainCard } from '@/components/ui/card'
import { ConfirmDialog, EmptyState, PageHeader, Skeleton } from '@/components/ui/controls'
import { StateStepper } from './StateStepper'
import { cn, formatRelativeTime, shortSha } from '@/lib/utils'
import { getMessages } from '@/locales'
import { useUIStore } from '@/stores/uiStore'

function splitRepo(full: string): [string, string] {
  const idx = full.indexOf('/')
  return idx > 0 ? [full.slice(0, idx), full.slice(idx + 1)] : [full, '']
}

function eventDotTone(kind: string): string {
  if (kind.includes('merged') || kind === 'ci_passed') return 'bg-[var(--app-success)]'
  if (kind.includes('eject') || kind.includes('fail')) return 'bg-[var(--app-danger)]'
  if (kind.includes('dry_run') || kind.includes('cancel') || kind.includes('drift')) return 'bg-[var(--app-warning)]'
  return 'bg-[var(--app-primary)]'
}

export function DashboardPage() {
  const { locale, showToast, setUpdateModalOpen } = useUIStore()
  const t = getMessages(locale)
  const qc = useQueryClient()
  const [ejectTarget, setEjectTarget] = useState<{ full: string; pr: number } | null>(null)

  const { data: overview, isFetching: fetchingOverview } = useQuery({
    queryKey: ['overview'],
    queryFn: api.getOverview,
    refetchInterval: 5000,
  })
  const { data: queuesData, isLoading: loadingQueues } = useQuery({
    queryKey: ['queues'],
    queryFn: api.listQueues,
    refetchInterval: 5000,
  })
  const { data: eventsData, isLoading: loadingEvents } = useQuery({
    queryKey: ['dashboard-recent-events'],
    queryFn: () => api.listEvents({ limit: 8 }),
    refetchInterval: 8000,
  })
  const { data: updateInfo } = useQuery({
    queryKey: ['system-update'],
    queryFn: api.getSystemUpdate,
    staleTime: 60_000,
  })

  const refreshAll = () => {
    void qc.invalidateQueries({ queryKey: ['overview'] })
    void qc.invalidateQueries({ queryKey: ['queues'] })
    void qc.invalidateQueries({ queryKey: ['dashboard-recent-events'] })
  }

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

  const merged24h = overview?.merged_24h ?? 0
  const ejected24h = overview?.ejected_24h ?? 0
  const totalFinished = merged24h + ejected24h
  const passRate = totalFinished > 0 ? `${Math.round((merged24h / totalFinished) * 100)}%` : '—'

  const kpis = [
    {
      label: t.dashboard.activeHeads,
      sub: t.dashboard.activeHeadsSub,
      value: overview?.active_heads ?? 0,
      icon: Activity,
      iconClass: 'bg-[var(--app-primary-soft)] text-[var(--app-primary-text)] border-[var(--app-primary-border)]',
      valueClass: 'text-[var(--app-primary-text)]',
    },
    {
      label: t.dashboard.queuedPRs,
      sub: t.dashboard.queuedPRsSub,
      value: overview?.total_queued ?? 0,
      icon: Layers,
      iconClass: 'bg-[var(--app-info-soft)] text-[var(--app-info)] border-[var(--app-info-border)]',
      valueClass: 'text-[var(--app-fg)]',
    },
    {
      label: t.dashboard.merged24h,
      sub: `${t.dashboard.merged24hSub}: ${passRate}`,
      value: merged24h,
      icon: GitMerge,
      iconClass: 'bg-[var(--app-success-soft)] text-[var(--app-success)] border-[var(--app-success-border)]',
      valueClass: 'text-[var(--app-success)]',
    },
    {
      label: t.dashboard.ejected24h,
      sub: t.dashboard.ejected24hSub,
      value: ejected24h,
      icon: ShieldAlert,
      iconClass: 'bg-[var(--app-danger-soft)] text-[var(--app-danger)] border-[var(--app-danger-border)]',
      valueClass: ejected24h > 0 ? 'text-[var(--app-danger)]' : 'text-[var(--app-fg)]',
    },
  ]

  const queues = queuesData?.queues ?? []
  const pools = overview?.pools ?? []
  const recentEvents = eventsData?.events ?? []

  return (
    <div className="space-y-6">
      <PageHeader
        title={t.dashboard.title}
        description={t.dashboard.description}
        actions={
          <>
            <Badge variant="neutral" dot pulse className="py-1 px-3">
              {t.status.autoPolling}
            </Badge>
            <Button variant="outline" size="sm" onClick={refreshAll} disabled={fetchingOverview}>
              <RefreshCw className={cn('h-3.5 w-3.5', fetchingOverview && 'animate-spin')} />
              <span>{t.status.refresh}</span>
            </Button>
          </>
        }
      />

      {/* Top Full-Width KPI Overview Row */}
      <div className="grid grid-cols-1 sm:grid-cols-2 xl:grid-cols-4 gap-4">
        {kpis.map((item) => {
          const Icon = item.icon
          return (
            <Card key={item.label} className="p-5 hover:shadow-[var(--app-shadow-card-hover)]">
              <div className="flex items-start justify-between gap-3">
                <div className="min-w-0">
                  <div className="text-xs font-medium text-[var(--app-fg-muted)]">{item.label}</div>
                  <div className={cn('text-3xl font-bold tracking-tight mt-2 tabular-nums leading-none', item.valueClass)}>
                    {item.value}
                  </div>
                  <div className="text-xs text-[var(--app-fg-faint)] mt-2 truncate">{item.sub}</div>
                </div>
                <span
                  className={cn(
                    'inline-flex h-10 w-10 shrink-0 items-center justify-center rounded-xl border',
                    item.iconClass,
                  )}
                  aria-hidden="true"
                >
                  <Icon className="h-5 w-5" />
                </span>
              </div>
            </Card>
          )
        })}
      </div>

      {/* Main 12-Column Responsive Domain Grid (Aruhaia-style balanced dual column) */}
      <div className="grid grid-cols-1 xl:grid-cols-12 gap-6 items-start">
        {/* Left Primary Operations Column (8 cols) */}
        <div className="xl:col-span-8 space-y-6 min-w-0">
          {/* Repository Queues */}
          <DomainCard
            title={t.dashboard.repoQueues}
            description={t.dashboard.repoQueuesDesc}
            icon={GitPullRequest}
          >
            {loadingQueues ? (
              <div className="space-y-3">
                <Skeleton className="h-28 w-full" />
              </div>
            ) : queues.length === 0 ? (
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
                {queues.map((q: RepoQueueView) => (
                  <div
                    key={q.repo_full_name}
                    className="rounded-xl border border-[var(--app-border)] bg-[var(--app-surface-muted)]/35 overflow-hidden"
                  >
                    <div className="flex flex-wrap items-center justify-between gap-3 px-4 py-3.5 bg-[var(--app-surface)] border-b border-[var(--app-border)]">
                      <div className="flex items-center flex-wrap gap-2 min-w-0">
                        <span className="font-mono text-sm font-semibold text-[var(--app-fg)] truncate">
                          {q.repo_full_name}
                        </span>
                        {q.pool_name && <Badge variant="neutral">pool: {q.pool_name}</Badge>}
                        <Badge variant={q.enrollment_mode === 'auto_ready' ? 'info' : 'neutral'}>
                          {q.enrollment_mode === 'auto_ready'
                            ? t.dashboard.enrollmentAutoReady
                            : t.dashboard.enrollmentLabel}
                        </Badge>
                        {q.paused && <Badge variant="warning" dot>{t.status.paused}</Badge>}
                        {q.dry_run && <Badge variant="warning">dry-run</Badge>}
                      </div>
                      <div className="flex items-center gap-2">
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
                    </div>

                    <div className="p-4 space-y-4">
                      {/* Active Head */}
                      {q.active_head ? (
                        <div className="rounded-xl border border-[var(--app-primary-border)] bg-[var(--app-surface)] p-4 space-y-3 shadow-2xs">
                          <div className="flex flex-wrap items-center justify-between gap-2.5">
                            <div className="flex items-center gap-2 min-w-0">
                              <Badge variant="primary">#{q.active_head.pr_number}</Badge>
                              <a
                                href={q.active_head.html_url || '#'}
                                target="_blank"
                                rel="noreferrer"
                                className="text-sm font-semibold text-[var(--app-fg)] hover:text-[var(--app-primary-text)] hover:underline truncate"
                              >
                                {q.active_head.title}
                              </a>
                              <span className="font-mono text-xs text-[var(--app-fg-faint)]">
                                {shortSha(q.active_head.head_sha)}
                              </span>
                            </div>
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
                          </div>

                          <StateStepper state={q.active_head.state} />

                          <div className="flex flex-wrap items-center justify-between gap-2 pt-2 border-t border-[var(--app-border)]/70 text-xs text-[var(--app-fg-muted)]">
                            <span className="truncate font-mono">
                              {q.active_head.last_ci_summary ||
                                `${q.active_head.head_branch} → ${q.active_head.base_branch}`}
                            </span>
                            <div className="flex items-center gap-3 shrink-0">
                              {q.active_head.last_ci_url && (
                                <a
                                  href={q.active_head.last_ci_url}
                                  target="_blank"
                                  rel="noreferrer"
                                  className="inline-flex items-center gap-1 text-[var(--app-primary-text)] font-medium hover:underline"
                                >
                                  {t.dashboard.viewCI}
                                  <ExternalLink className="h-3.5 w-3.5" />
                                </a>
                              )}
                              <span>{formatRelativeTime(q.active_head.updated_at)}</span>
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
                              <div className="text-sm font-medium text-[var(--app-fg)]">{t.dashboard.noActive}</div>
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
                            {q.items.map((item) => (
                              <div
                                key={item.id}
                                className="px-4 py-3 flex flex-wrap items-center justify-between gap-2 text-sm hover:bg-[var(--app-surface-hover)] transition-colors"
                              >
                                <div className="flex items-center flex-wrap gap-2 min-w-0">
                                  <Badge variant={item.state === 'WAITING_DEP' ? 'warning' : 'neutral'}>
                                    #{item.pr_number}
                                  </Badge>
                                  <a
                                    href={item.html_url || '#'}
                                    target="_blank"
                                    rel="noreferrer"
                                    className="font-medium text-[var(--app-fg)] hover:text-[var(--app-primary-text)] hover:underline truncate"
                                  >
                                    {item.title}
                                  </a>
                                  {item.priority_label && <Badge variant="info">{item.priority_label}</Badge>}
                                  {(item.depends_on?.length ?? 0) > 0 && (
                                    <Badge variant="warning">
                                      {t.dashboard.dependsOn}: {item.depends_on!.map((d) => `#${d}`).join(', ')}
                                    </Badge>
                                  )}
                                </div>
                                <div className="flex items-center gap-1.5 shrink-0">
                                  <span className="font-mono text-xs text-[var(--app-fg-faint)] mr-1">
                                    w={item.priority_weight}
                                  </span>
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
                              </div>
                            ))}
                          </div>
                        </div>
                      )}
                    </div>
                  </div>
                ))}
              </div>
            )}
          </DomainCard>

          {/* Runner Pools */}
          <DomainCard
            title={t.dashboard.runnerPools}
            description={t.dashboard.runnerPoolsDesc}
            icon={Cpu}
            actions={
              <Button variant="outline" size="sm" asChild>
                <Link to="/policies">
                  <Sliders className="h-3.5 w-3.5" />
                  <span>{t.dashboard.managePools}</span>
                </Link>
              </Button>
            }
          >
            <div className="grid grid-cols-1 md:grid-cols-2 gap-4">
              {pools.map((pool) => {
                const pct = Math.min(100, Math.round((pool.active_count / Math.max(1, pool.max_active)) * 100))
                const saturated = pool.active_count >= pool.max_active
                return (
                  <div
                    key={pool.name}
                    className="rounded-xl border border-[var(--app-border)] bg-[var(--app-surface-muted)]/40 p-4 space-y-3"
                  >
                    <div className="flex items-center justify-between gap-2">
                      <span className="text-sm font-semibold font-mono text-[var(--app-fg)]">{pool.name}</span>
                      <Badge
                        variant={!pool.enabled ? 'neutral' : saturated ? 'warning' : 'success'}
                        dot
                      >
                        {pool.active_count} / {pool.max_active}
                      </Badge>
                    </div>
                    <div className="h-2 rounded-full bg-[var(--app-border)]/70 overflow-hidden">
                      <div
                        className={cn(
                          'h-full rounded-full transition-all duration-300',
                          saturated ? 'bg-[var(--app-warning)]' : 'bg-[var(--app-primary)]',
                        )}
                        style={{ width: `${Math.max(pct, pool.active_count > 0 ? 8 : 0)}%` }}
                      />
                    </div>
                    <div className="flex flex-wrap items-center justify-between gap-2 text-xs text-[var(--app-fg-muted)]">
                      <div className="flex flex-wrap gap-1 min-w-0">
                        {(pool.repo_patterns.length ? pool.repo_patterns : ['*']).slice(0, 3).map((pat) => (
                          <span
                            key={pat}
                            className="inline-block rounded-md border border-[var(--app-border)] bg-[var(--app-surface)] px-1.5 py-0.5 font-mono text-[11px] truncate max-w-[160px]"
                          >
                            {pat}
                          </span>
                        ))}
                      </div>
                      <span className="tabular-nums shrink-0">
                        {pool.queued_count} {t.dashboard.waiting}
                      </span>
                    </div>
                  </div>
                )
              })}
            </div>
          </DomainCard>
        </div>

        {/* Right Telemetry & Live Activity Column (4 cols) */}
        <div className="xl:col-span-4 space-y-6 min-w-0">
          {/* Recent Activity Feed */}
          <DomainCard
            title={t.dashboard.recentActivity}
            description={t.dashboard.recentActivityDesc}
            icon={ScrollText}
            actions={
              <Button variant="ghost" size="sm" asChild>
                <Link to="/events">
                  <span>{t.dashboard.viewAllEvents}</span>
                  <ArrowRight className="h-3.5 w-3.5" />
                </Link>
              </Button>
            }
          >
            {loadingEvents ? (
              <div className="space-y-3">
                <Skeleton className="h-12 w-full" />
                <Skeleton className="h-12 w-full" />
                <Skeleton className="h-12 w-full" />
              </div>
            ) : recentEvents.length === 0 ? (
              <EmptyState icon={ScrollText} title={t.dashboard.noRecentEvents} />
            ) : (
              <ol className="relative space-y-3 before:absolute before:left-[7px] before:top-2 before:bottom-2 before:w-px before:bg-[var(--app-border)]">
                {recentEvents.map((ev) => (
                  <li key={ev.id} className="relative pl-6">
                    <span
                      className={cn(
                        'absolute left-0 top-1.5 h-3.5 w-3.5 rounded-full border-2 border-[var(--app-surface)]',
                        eventDotTone(ev.kind),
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
                          {formatRelativeTime(ev.created_at)}
                        </span>
                      </div>
                      <div className="flex items-center gap-1.5 flex-wrap">
                        <Badge variant="neutral" className="text-[11px] px-2 py-0">
                          {ev.kind}
                        </Badge>
                        {ev.head_sha && (
                          <span className="font-mono text-[11px] text-[var(--app-fg-faint)]">
                            {shortSha(ev.head_sha)}
                          </span>
                        )}
                      </div>
                      <p className="text-xs text-[var(--app-fg-muted)] leading-relaxed break-words">
                        {ev.message}
                      </p>
                    </div>
                  </li>
                ))}
              </ol>
            )}
          </DomainCard>

          {/* Engine & Version Health Card */}
          <DomainCard
            title={t.dashboard.engineHealth}
            description={t.dashboard.engineHealthDesc}
            icon={Server}
          >
            <div className="space-y-3 text-sm">
              <div className="flex items-center justify-between gap-3 py-2 border-b border-[var(--app-border)]/70">
                <span className="text-xs text-[var(--app-fg-muted)]">{t.dashboard.giteaInstance}</span>
                {overview?.gitea_url ? (
                  <a
                    href={overview.gitea_url}
                    target="_blank"
                    rel="noreferrer"
                    className="inline-flex items-center gap-1 font-mono text-xs text-[var(--app-primary-text)] hover:underline truncate max-w-[200px]"
                  >
                    <span className="truncate">{overview.gitea_url.replace(/^https?:\/\//, '')}</span>
                    <ExternalLink className="h-3 w-3 shrink-0" />
                  </a>
                ) : (
                  <span className="text-xs text-[var(--app-fg-faint)]">—</span>
                )}
              </div>

              <div className="flex items-center justify-between gap-3 py-2 border-b border-[var(--app-border)]/70">
                <span className="text-xs text-[var(--app-fg-muted)]">{t.dashboard.engineState}</span>
                {overview?.global_enabled ? (
                  overview.global_dry_run ? (
                    <Badge variant="warning" dot>{t.status.dryRun}</Badge>
                  ) : (
                    <Badge variant="success" dot pulse>{t.status.live}</Badge>
                  )
                ) : (
                  <Badge variant="neutral" dot>{t.status.paused}</Badge>
                )}
              </div>

              <div className="flex items-center justify-between gap-3 py-2">
                <span className="text-xs text-[var(--app-fg-muted)]">{t.update.currentVersion}</span>
                <div className="flex items-center gap-2">
                  <span className="font-mono text-xs font-semibold text-[var(--app-fg)]">
                    {updateInfo?.current_version || overview?.version || 'dev'}
                  </span>
                  {updateInfo?.update_available && (
                    <Badge variant="primary" dot pulse>
                      {updateInfo.latest_tag}
                    </Badge>
                  )}
                </div>
              </div>

              <Button
                variant={updateInfo?.update_available ? 'default' : 'outline'}
                size="sm"
                className="w-full mt-1"
                onClick={() => setUpdateModalOpen(true)}
              >
                <ArrowUpCircle className="h-4 w-4" />
                <span>
                  {updateInfo?.update_available
                    ? `${t.update.applyButton} ${updateInfo.latest_tag}`
                    : t.dashboard.openUpdateCenter}
                </span>
              </Button>
            </div>
          </DomainCard>
        </div>
      </div>

      {/* Safe Eject Confirmation Dialog */}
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
    </div>
  )
}
