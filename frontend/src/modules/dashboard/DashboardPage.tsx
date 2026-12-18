import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import {
  ArrowUp,
  CheckCircle2,
  Cpu,
  ExternalLink,
  GitPullRequest,
  Pause,
  Play,
  RefreshCw,
  XCircle,
} from 'lucide-react'
import { api, type RepoQueueView } from '@/api/client'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import { StateStepper } from './StateStepper'
import { formatRelativeTime, shortSha } from '@/lib/utils'
import { getMessages } from '@/locales'
import { useUIStore } from '@/stores/uiStore'

function splitRepo(full: string): [string, string] {
  const idx = full.indexOf('/')
  return idx > 0 ? [full.slice(0, idx), full.slice(idx + 1)] : [full, '']
}

export function DashboardPage() {
  const { locale, showToast } = useUIStore()
  const t = getMessages(locale)
  const qc = useQueryClient()

  const { data: overview } = useQuery({
    queryKey: ['overview'],
    queryFn: api.getOverview,
    refetchInterval: 5000,
  })
  const { data: queuesData } = useQuery({
    queryKey: ['queues'],
    queryFn: api.listQueues,
    refetchInterval: 5000,
  })

  const refreshAll = () => {
    void qc.invalidateQueries({ queryKey: ['overview'] })
    void qc.invalidateQueries({ queryKey: ['queues'] })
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
    onSuccess: refreshAll,
    onError: (e: Error) => showToast('error', e.message),
  })

  const stats = [
    { label: t.dashboard.activeHeads, value: overview?.active_heads ?? 0, tone: 'text-[var(--accent)]' },
    { label: t.dashboard.queuedPRs, value: overview?.total_queued ?? 0, tone: 'text-[var(--fg)]' },
    { label: t.dashboard.merged24h, value: overview?.merged_24h ?? 0, tone: 'text-[var(--success)]' },
    { label: t.dashboard.ejected24h, value: overview?.ejected_24h ?? 0, tone: 'text-[var(--danger)]' },
  ]

  const queues = queuesData?.queues ?? []

  return (
    <div className="space-y-6">
      {/* KPI Row */}
      <div className="grid grid-cols-2 lg:grid-cols-4 gap-3">
        {stats.map((s) => (
          <Card key={s.label}>
            <CardContent className="p-4">
              <div className="text-[11px] text-[var(--fg-muted)] font-medium">{s.label}</div>
              <div className={`text-2xl font-semibold mt-1 tabular-nums ${s.tone}`}>{s.value}</div>
            </CardContent>
          </Card>
        ))}
      </div>

      {/* Runner Pools */}
      <section className="space-y-2.5">
        <div className="flex items-center gap-2 text-xs font-semibold text-[var(--fg-muted)] uppercase tracking-wider">
          <Cpu className="h-3.5 w-3.5" />
          <span>{t.dashboard.runnerPools}</span>
        </div>
        <div className="grid grid-cols-1 md:grid-cols-2 lg:grid-cols-3 gap-3">
          {(overview?.pools ?? []).map((pool) => {
            const pct = Math.min(100, Math.round((pool.active_count / Math.max(1, pool.max_active)) * 100))
            return (
              <Card key={pool.name}>
                <CardContent className="p-4 space-y-2.5">
                  <div className="flex items-center justify-between">
                    <span className="text-sm font-semibold font-mono">{pool.name}</span>
                    <Badge variant={pool.enabled ? (pool.active_count >= pool.max_active ? 'warning' : 'success') : 'neutral'}>
                      {pool.active_count} / {pool.max_active}
                    </Badge>
                  </div>
                  <div className="h-1.5 rounded-full bg-[var(--bg-subtle)] overflow-hidden">
                    <div
                      className="h-full bg-[var(--accent)] transition-all"
                      style={{ width: `${pct}%` }}
                    />
                  </div>
                  <div className="flex items-center justify-between text-[11px] text-[var(--fg-muted)]">
                    <span className="truncate max-w-[200px] font-mono">{pool.repo_patterns.join(', ') || '*'}</span>
                    <span className="tabular-nums">
                      {pool.queued_count} {t.dashboard.waiting}
                    </span>
                  </div>
                </CardContent>
              </Card>
            )
          })}
        </div>
      </section>

      {/* Repository Queues */}
      <section className="space-y-3">
        <div className="flex items-center gap-2 text-xs font-semibold text-[var(--fg-muted)] uppercase tracking-wider">
          <GitPullRequest className="h-3.5 w-3.5" />
          <span>{t.dashboard.repoQueues}</span>
        </div>

        {queues.length === 0 ? (
          <Card>
            <CardContent className="p-8 text-center text-xs text-[var(--fg-muted)]">
              {t.dashboard.noRepos}
            </CardContent>
          </Card>
        ) : (
          <div className="grid grid-cols-1 gap-4">
            {queues.map((q: RepoQueueView) => (
              <Card key={q.repo_full_name}>
                <CardHeader>
                  <div className="flex items-center flex-wrap gap-2">
                    <CardTitle className="font-mono">{q.repo_full_name}</CardTitle>
                    {q.pool_name && <Badge variant="neutral">pool:{q.pool_name}</Badge>}
                    {q.paused && <Badge variant="warning">{t.status.paused}</Badge>}
                    {q.dry_run && <Badge variant="warning">dry-run</Badge>}
                  </div>
                  <div className="flex items-center gap-1.5">
                    <Button
                      size="sm"
                      variant="outline"
                      onClick={() => reconcileMut.mutate(q.repo_full_name)}
                      disabled={reconcileMut.isPending}
                    >
                      <RefreshCw className="h-3 w-3" />
                      <span>{t.dashboard.reconcile}</span>
                    </Button>
                    <Button
                      size="sm"
                      variant={q.paused ? 'default' : 'secondary'}
                      onClick={() => pauseToggleMut.mutate({ full: q.repo_full_name, paused: q.paused })}
                    >
                      {q.paused ? <Play className="h-3 w-3" /> : <Pause className="h-3 w-3" />}
                      <span>{q.paused ? t.dashboard.resume : t.dashboard.pause}</span>
                    </Button>
                  </div>
                </CardHeader>

                <CardContent className="space-y-4">
                  {/* Active Head */}
                  {q.active_head ? (
                    <div className="rounded-md border border-[var(--accent)]/35 bg-[var(--accent)]/5 p-3.5 space-y-2.5">
                      <div className="flex flex-wrap items-center justify-between gap-2">
                        <div className="flex items-center gap-2 min-w-0">
                          <Badge variant="info">#{q.active_head.pr_number}</Badge>
                          <a
                            href={q.active_head.html_url || '#'}
                            target="_blank"
                            rel="noreferrer"
                            className="text-xs font-semibold hover:underline truncate"
                          >
                            {q.active_head.title}
                          </a>
                          <span className="font-mono text-[11px] text-[var(--fg-muted)]">
                            {shortSha(q.active_head.head_sha)}
                          </span>
                        </div>
                        <div className="flex items-center gap-2">
                          <StateStepper state={q.active_head.state} />
                          <Button
                            size="sm"
                            variant="danger"
                            onClick={() => ejectMut.mutate({ full: q.repo_full_name, pr: q.active_head!.pr_number })}
                          >
                            <XCircle className="h-3 w-3" />
                            <span>{t.dashboard.eject}</span>
                          </Button>
                        </div>
                      </div>
                      <div className="flex flex-wrap items-center justify-between gap-2 text-[11px] text-[var(--fg-muted)]">
                        <span className="truncate">
                          {q.active_head.last_ci_summary || `${q.active_head.head_branch} → ${q.active_head.base_branch}`}
                        </span>
                        <div className="flex items-center gap-3">
                          {q.active_head.last_ci_url && (
                            <a
                              href={q.active_head.last_ci_url}
                              target="_blank"
                              rel="noreferrer"
                              className="inline-flex items-center gap-1 text-[var(--accent)] hover:underline"
                            >
                              {t.dashboard.viewCI}
                              <ExternalLink className="h-3 w-3" />
                            </a>
                          )}
                          <span>{formatRelativeTime(q.active_head.updated_at)}</span>
                        </div>
                      </div>
                    </div>
                  ) : (
                    <div className="rounded-md border border-dashed border-[var(--border)] px-3.5 py-2.5 text-xs text-[var(--fg-muted)] flex items-center gap-2">
                      <CheckCircle2 className="h-3.5 w-3.5 text-[var(--success)]" />
                      <span>{t.dashboard.noActive}</span>
                    </div>
                  )}

                  {/* Waiting Queue */}
                  {q.items.length > 0 && (
                    <div className="space-y-1.5">
                      <div className="text-[11px] font-medium text-[var(--fg-muted)]">
                        {t.dashboard.waitingQueue} ({q.items.length})
                      </div>
                      <div className="divide-y divide-[var(--border)] rounded-md border border-[var(--border)]">
                        {q.items.map((item) => (
                          <div key={item.id} className="px-3 py-2 flex flex-wrap items-center justify-between gap-2 text-xs">
                            <div className="flex items-center gap-2 min-w-0">
                              <Badge variant={item.state === 'WAITING_DEP' ? 'warning' : 'neutral'}>
                                #{item.pr_number}
                              </Badge>
                              <a
                                href={item.html_url || '#'}
                                target="_blank"
                                rel="noreferrer"
                                className="font-medium hover:underline truncate"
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
                            <div className="flex items-center gap-1.5">
                              <span className="font-mono text-[11px] text-[var(--fg-muted)]">
                                w={item.priority_weight}
                              </span>
                              <Button
                                size="sm"
                                variant="ghost"
                                onClick={() => promoteMut.mutate({ full: q.repo_full_name, pr: item.pr_number })}
                              >
                                <ArrowUp className="h-3 w-3" />
                                <span>{t.dashboard.promote}</span>
                              </Button>
                              <Button
                                size="sm"
                                variant="ghost"
                                onClick={() => ejectMut.mutate({ full: q.repo_full_name, pr: item.pr_number })}
                              >
                                <XCircle className="h-3 w-3 text-[var(--danger)]" />
                              </Button>
                            </div>
                          </div>
                        ))}
                      </div>
                    </div>
                  )}
                </CardContent>
              </Card>
            ))}
          </div>
        )}
      </section>
    </div>
  )
}
