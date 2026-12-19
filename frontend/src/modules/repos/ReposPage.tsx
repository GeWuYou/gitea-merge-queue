import { useMemo, useState } from 'react'
import { Link } from 'react-router-dom'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import {
  CheckCircle2,
  ExternalLink,
  FolderGit2,
  History,
  Layers,
  RefreshCw,
  ScrollText,
  Search,
  ShieldAlert,
  ShieldCheck,
  Tag,
} from 'lucide-react'
import { api } from '@/api/client'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card } from '@/components/ui/card'
import { EmptyState, Input, PageHeader, Skeleton } from '@/components/ui/controls'
import { useAuthCapabilities } from '@/lib/useAuthCapabilities'
import { cn } from '@/lib/utils'
import { getMessages } from '@/locales'
import { useUIStore } from '@/stores/uiStore'

export function ReposPage() {
  const { locale, showToast } = useUIStore()
  const t = getMessages(locale)
  const qc = useQueryClient()
  const { can } = useAuthCapabilities()
  const canWriteRepos = can('repos.write')
  const [query, setQuery] = useState('')

  const { data, isLoading, isFetching } = useQuery({
    queryKey: ['repos'],
    queryFn: api.listRepos,
    refetchInterval: 30000,
  })

  const syncMut = useMutation({
    mutationFn: (fullName: string) => {
      const [owner, repo] = fullName.split('/')
      return api.syncRepoLabels(owner, repo)
    },
    onSuccess: (res) => {
      showToast('success', `${t.repos.synced}: +${res.created.length} / =${res.existing.length}`)
    },
    onError: (e: Error) => showToast('error', e.message),
  })

  const enableBatchMut = useMutation({
    mutationFn: (fullName: string) => {
      const [owner, repo] = fullName.split('/')
      return api.enableRepoBatchPrerequisites(owner, repo)
    },
    onSuccess: () => {
      showToast('success', t.repos.batchPrereqEnabled)
      void qc.invalidateQueries({ queryKey: ['repos'] })
    },
    onError: (e: Error) => showToast('error', e.message),
  })

  const repos = useMemo(() => data?.repos ?? [], [data?.repos])
  const filtered = useMemo(() => {
    const q = query.trim().toLowerCase()
    if (!q) return repos
    return repos.filter(
      (r) =>
        r.full_name.toLowerCase().includes(q) ||
        (r.pool_name || '').toLowerCase().includes(q),
    )
  }, [repos, query])

  const managedCount = repos.filter((r) => r.managed).length
  const healthyCount = repos.filter(
    (r) => r.has_branch_protection && r.status_check_enabled && r.block_on_outdated_branch,
  ).length

  return (
    <div className="space-y-6">
      <PageHeader
        title={t.repos.title}
        description={t.repos.subtitle}
        actions={
          <Button
            variant="outline"
            size="sm"
            onClick={() => void qc.invalidateQueries({ queryKey: ['repos'] })}
            disabled={isFetching}
          >
            <RefreshCw className={cn('h-3.5 w-3.5', isFetching && 'animate-spin')} />
            <span>{t.status.refresh}</span>
          </Button>
        }
      />

      {/* Summary Cards (compact 3-col row on mobile) */}
      <div className="grid grid-cols-3 gap-2.5 sm:gap-4">
        <Card className="p-3 sm:p-4 flex items-center justify-between gap-2">
          <div className="min-w-0">
            <div className="text-[11px] sm:text-xs text-[var(--app-fg-muted)] truncate">{t.repos.summaryTotal}</div>
            <div className="text-xl sm:text-2xl font-bold tabular-nums mt-1 text-[var(--app-fg)]">{repos.length}</div>
          </div>
          <span className="hidden sm:flex h-9 w-9 shrink-0 rounded-xl bg-[var(--app-primary-soft)] text-[var(--app-primary-text)] border border-[var(--app-primary-border)] items-center justify-center">
            <FolderGit2 className="h-4.5 w-4.5" />
          </span>
        </Card>
        <Card className="p-3 sm:p-4 flex items-center justify-between gap-2">
          <div className="min-w-0">
            <div className="text-[11px] sm:text-xs text-[var(--app-fg-muted)] truncate">{t.repos.summaryManaged}</div>
            <div className="text-xl sm:text-2xl font-bold tabular-nums mt-1 text-[var(--app-info)]">{managedCount}</div>
          </div>
          <span className="hidden sm:flex h-9 w-9 shrink-0 rounded-xl bg-[var(--app-info-soft)] text-[var(--app-info)] border border-[var(--app-info-border)] items-center justify-center">
            <CheckCircle2 className="h-4.5 w-4.5" />
          </span>
        </Card>
        <Card className="p-3 sm:p-4 flex items-center justify-between gap-2">
          <div className="min-w-0">
            <div className="text-[11px] sm:text-xs text-[var(--app-fg-muted)] truncate">{t.repos.summaryHealthy}</div>
            <div className="text-xl sm:text-2xl font-bold tabular-nums mt-1 text-[var(--app-success)]">{healthyCount}</div>
          </div>
          <span className="hidden sm:flex h-9 w-9 shrink-0 rounded-xl bg-[var(--app-success-soft)] text-[var(--app-success)] border border-[var(--app-success-border)] items-center justify-center">
            <ShieldCheck className="h-4.5 w-4.5" />
          </span>
        </Card>
      </div>

      {/* Filter Toolbar + Mobile Cards / Desktop Table */}
      <Card className="overflow-hidden">
        <div className="px-4 sm:px-5 py-3.5 sm:py-4 border-b border-[var(--app-border)] flex items-center justify-between gap-2.5">
          <div className="relative flex-1 sm:flex-none sm:w-80 min-w-0">
            <Search className="h-4 w-4 text-[var(--app-fg-faint)] absolute left-3 top-2.5" />
            <Input
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              placeholder={t.repos.searchPlaceholder}
              className="pl-9"
            />
          </div>
          <Badge variant="neutral" className="shrink-0">
            {filtered.length} / {repos.length}
          </Badge>
        </div>

        {isLoading ? (
          <div className="p-4 sm:p-5 space-y-3">
            <Skeleton className="h-12 w-full" />
            <Skeleton className="h-12 w-full" />
            <Skeleton className="h-12 w-full" />
          </div>
        ) : filtered.length === 0 ? (
          <div className="p-5 sm:p-6">
            <EmptyState icon={FolderGit2} title={t.repos.empty} />
          </div>
        ) : (
          <>
            {/* Mobile & Tablet Compact Repo Cards (< lg) */}
            <div className="lg:hidden p-3.5 grid grid-cols-1 md:grid-cols-2 gap-3" data-testid="repos-mobile-cards">
              {filtered.map((r) => (
                <article
                  key={r.full_name}
                  className="rounded-xl border border-[var(--app-border)] bg-[var(--app-surface-muted)]/35 p-3.5 space-y-3"
                >
                  <div className="space-y-1.5">
                    <a
                      href={r.html_url || '#'}
                      target="_blank"
                      rel="noreferrer"
                      className="font-mono text-sm font-semibold text-[var(--app-fg)] hover:text-[var(--app-primary-text)] hover:underline inline-flex items-center gap-1.5 break-all"
                    >
                      <span>{r.full_name}</span>
                      <ExternalLink className="h-3.5 w-3.5 text-[var(--app-fg-faint)] shrink-0" />
                    </a>
                    <div className="flex items-center flex-wrap gap-1.5 text-xs text-[var(--app-fg-muted)]">
                      <span className="font-mono">
                        {r.default_branch} · {r.default_merge_style || 'merge'}
                      </span>
                      <Badge variant="neutral" className="font-mono text-[10px] px-1.5 py-0">
                        {r.pool_name || '—'}
                      </Badge>
                      {!r.managed && <Badge variant="neutral">{t.repos.unmanaged}</Badge>}
                      {r.managed && r.enrollment_mode && (
                        <Badge variant={r.enrollment_mode === 'auto_ready' ? 'info' : 'neutral'}>
                          {r.enrollment_mode === 'auto_ready'
                            ? t.dashboard.enrollmentAutoReady
                            : t.dashboard.enrollmentLabel}
                        </Badge>
                      )}
                      {r.managed && r.dry_run && <Badge variant="warning">dry-run</Badge>}
                    </div>
                  </div>

                  <div className="flex flex-wrap items-center gap-1.5">
                    {r.has_branch_protection ? (
                      <>
                        <Badge variant={r.status_check_enabled ? 'success' : 'warning'}>
                          <ShieldCheck className="h-3.5 w-3.5" />
                          {t.repos.statusCheck}
                        </Badge>
                        <Badge variant={r.block_on_outdated_branch ? 'success' : 'warning'}>
                          <CheckCircle2 className="h-3.5 w-3.5" />
                          {t.repos.outdatedBlock}
                        </Badge>
                        <Badge variant={r.block_admin_merge_override ? 'success' : 'neutral'}>
                          {t.repos.adminBlock}
                        </Badge>
                      </>
                    ) : (
                      <Badge variant="danger">
                        <ShieldAlert className="h-3.5 w-3.5" />
                        {t.repos.noProtection}
                      </Badge>
                    )}
                    <Badge
                      variant={r.batch_compatible ? 'success' : 'neutral'}
                      title={r.batch_incompatibility_reason || ''}
                    >
                      <Layers className="h-3 w-3" />
                      {r.batch_compatible ? t.repos.batchReady : t.repos.batchNotReady}
                    </Badge>
                  </div>

                  <div className="flex flex-wrap gap-1.5 pt-2 border-t border-[var(--app-border)]/70">
                    <Button size="sm" variant="ghost" className="flex-1" asChild>
                      <Link to={`/queues?tab=history&repo=${encodeURIComponent(r.full_name)}`}>
                        <History className="h-3.5 w-3.5" />
                        <span>{t.repos.viewHistory}</span>
                      </Link>
                    </Button>
                    <Button size="sm" variant="ghost" className="flex-1" asChild>
                      <Link to={`/events?repo=${encodeURIComponent(r.full_name)}`}>
                        <ScrollText className="h-3.5 w-3.5" />
                        <span>{t.repos.viewEvents}</span>
                      </Link>
                    </Button>
                    {canWriteRepos && (
                      <Button
                        size="sm"
                        variant="outline"
                        className="flex-1"
                        onClick={() => syncMut.mutate(r.full_name)}
                        disabled={syncMut.isPending}
                      >
                        <Tag className="h-3.5 w-3.5" />
                        <span>{t.repos.syncLabels}</span>
                      </Button>
                    )}
                    {canWriteRepos && !r.batch_compatible && (r.required_approvals ?? 0) === 0 && (
                      <Button
                        size="sm"
                        variant="secondary"
                        className="w-full"
                        onClick={() => enableBatchMut.mutate(r.full_name)}
                        disabled={enableBatchMut.isPending}
                      >
                        <Layers className="h-3.5 w-3.5" />
                        <span>{t.repos.enableBatchPrereq}</span>
                      </Button>
                    )}
                  </div>
                </article>
              ))}
            </div>

            {/* Desktop Table (>= lg) */}
            <div className="hidden lg:block overflow-x-auto">
              <table className="w-full text-left text-sm">
              <thead className="border-b border-[var(--app-border)] bg-[var(--app-surface-muted)]/60 text-xs text-[var(--app-fg-muted)]">
                <tr>
                  <th className="px-5 py-3 font-semibold">{t.repos.repo}</th>
                  <th className="px-5 py-3 font-semibold">{t.repos.branch}</th>
                  <th className="px-5 py-3 font-semibold">{t.repos.pool}</th>
                  <th className="px-5 py-3 font-semibold">{t.repos.protection}</th>
                  <th className="px-5 py-3 font-semibold text-right">{t.repos.actions}</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-[var(--app-border)]">
                {filtered.map((r) => (
                  <tr key={r.full_name} className="hover:bg-[var(--app-surface-hover)] transition-colors">
                    <td className="px-5 py-4">
                      <div className="flex items-center flex-wrap gap-2">
                        <a
                          href={r.html_url || '#'}
                          target="_blank"
                          rel="noreferrer"
                          className="font-mono font-semibold text-[var(--app-fg)] hover:text-[var(--app-primary-text)] hover:underline inline-flex items-center gap-1.5"
                        >
                          {r.full_name}
                          <ExternalLink className="h-3.5 w-3.5 text-[var(--app-fg-faint)]" />
                        </a>
                        {!r.managed && <Badge variant="neutral">{t.repos.unmanaged}</Badge>}
                        {r.managed && r.enrollment_mode && (
                          <Badge variant={r.enrollment_mode === 'auto_ready' ? 'info' : 'neutral'}>
                            {r.enrollment_mode === 'auto_ready'
                              ? t.dashboard.enrollmentAutoReady
                              : t.dashboard.enrollmentLabel}
                          </Badge>
                        )}
                        {r.managed && r.dry_run && <Badge variant="warning">dry-run</Badge>}
                      </div>
                    </td>
                    <td className="px-5 py-4 font-mono text-xs text-[var(--app-fg-muted)]">
                      {r.default_branch} · {r.default_merge_style || 'merge'}
                    </td>
                    <td className="px-5 py-4">
                      <Badge variant="neutral" className="font-mono">
                        {r.pool_name || '—'}
                      </Badge>
                    </td>
                    <td className="px-5 py-4">
                      <div className="flex flex-wrap items-center gap-1.5">
                        {r.has_branch_protection ? (
                          <>
                            <Badge variant={r.status_check_enabled ? 'success' : 'warning'}>
                              <ShieldCheck className="h-3.5 w-3.5" />
                              {t.repos.statusCheck}
                            </Badge>
                            <Badge variant={r.block_on_outdated_branch ? 'success' : 'warning'}>
                              <CheckCircle2 className="h-3.5 w-3.5" />
                              {t.repos.outdatedBlock}
                            </Badge>
                            <Badge variant={r.block_admin_merge_override ? 'success' : 'neutral'}>
                              {t.repos.adminBlock}
                            </Badge>
                          </>
                        ) : (
                          <Badge variant="danger">
                            <ShieldAlert className="h-3.5 w-3.5" />
                            {t.repos.noProtection}
                          </Badge>
                        )}
                        <Badge
                          variant={r.batch_compatible ? 'success' : 'neutral'}
                          title={r.batch_incompatibility_reason || ''}
                        >
                          <Layers className="h-3 w-3" />
                          {r.batch_compatible ? t.repos.batchReady : t.repos.batchNotReady}
                        </Badge>
                      </div>
                    </td>
                    <td className="px-5 py-4 text-right whitespace-nowrap">
                      <div className="inline-flex items-center gap-1.5">
                        <Button size="sm" variant="ghost" asChild>
                          <Link to={`/queues?tab=history&repo=${encodeURIComponent(r.full_name)}`}>
                            <History className="h-3.5 w-3.5" />
                            <span>{t.repos.viewHistory}</span>
                          </Link>
                        </Button>
                        <Button size="sm" variant="ghost" asChild>
                          <Link to={`/events?repo=${encodeURIComponent(r.full_name)}`}>
                            <ScrollText className="h-3.5 w-3.5" />
                            <span>{t.repos.viewEvents}</span>
                          </Link>
                        </Button>
                        {canWriteRepos && (
                          <Button
                            size="sm"
                            variant="outline"
                            onClick={() => syncMut.mutate(r.full_name)}
                            disabled={syncMut.isPending}
                          >
                            <Tag className="h-3.5 w-3.5" />
                            <span>{t.repos.syncLabels}</span>
                          </Button>
                        )}
                        {canWriteRepos && !r.batch_compatible && (r.required_approvals ?? 0) === 0 && (
                          <Button
                            size="sm"
                            variant="secondary"
                            onClick={() => enableBatchMut.mutate(r.full_name)}
                            disabled={enableBatchMut.isPending}
                          >
                            <Layers className="h-3.5 w-3.5" />
                            <span>{t.repos.enableBatchPrereq}</span>
                          </Button>
                        )}
                      </div>
                    </td>
                  </tr>
                ))}
              </tbody>
              </table>
            </div>
          </>
        )}
      </Card>
    </div>
  )
}
