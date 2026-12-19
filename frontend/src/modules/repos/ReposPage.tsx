import { useMemo, useRef, useState } from 'react'
import { Link, useNavigate } from 'react-router-dom'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import {
  CheckCircle2,
  ClipboardCheck,
  ExternalLink,
  FolderGit2,
  History,
  Layers,
  Link2,
  Lock,
  MoreHorizontal,
  RefreshCw,
  ScrollText,
  Search,
  ShieldAlert,
  ShieldCheck,
  Tag,
  Unlink,
} from 'lucide-react'
import { api, type AvailableRepo, type LinkRepoRequest, type RepoDiagnostic } from '@/api/client'
import { AppPagination } from '@/components/ui/AppPagination'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card } from '@/components/ui/card'
import {
  AppSelect,
  ConfirmDialog,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  EmptyState,
  Input,
  Label,
  PageHeader,
  Skeleton,
  Switch,
} from '@/components/ui/controls'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { useAuthCapabilities } from '@/lib/useAuthCapabilities'
import { cn, formatDateTime } from '@/lib/utils'
import { getMessages } from '@/locales'
import { useUIStore } from '@/stores/uiStore'
import { RepoOnboardingDialog } from './RepoOnboardingDialog'

type RepoStatusFilter = 'all' | 'managed' | 'unprotected' | 'batch_pending'

function isRepoUnprotected(r: RepoDiagnostic): boolean {
  return !(r.has_branch_protection && r.status_check_enabled && r.block_on_outdated_branch)
}

export function ReposPage() {
  const { locale, showToast } = useUIStore()
  const t = getMessages(locale)
  const navigate = useNavigate()
  const qc = useQueryClient()
  const { can } = useAuthCapabilities()
  const canWriteRepos = can('repos.write')
  const canLinkRepos = can('repos.write') && can('policies.write')
  const [query, setQuery] = useState('')
  const [statusFilter, setStatusFilter] = useState<RepoStatusFilter>('all')
  const [page, setPage] = useState(1)
  const [pageSize, setPageSize] = useState(20)
  const [linkOpen, setLinkOpen] = useState(false)
  const [unlinkTarget, setUnlinkTarget] = useState<string | null>(null)
  const [onboardingTarget, setOnboardingTarget] = useState<string | null>(null)
  const [recentlyLinked, setRecentlyLinked] = useState<string | null>(null)
  const onboardingTrigger = useRef<HTMLButtonElement | null>(null)

  // Link dialog state
  const [availSearch, setAvailSearch] = useState('')
  const [selectedRepo, setSelectedRepo] = useState('')
  const [grantBot, setGrantBot] = useState(true)
  const [botPermission, setBotPermission] = useState<'admin' | 'write'>('admin')
  const [enrollOverride, setEnrollOverride] = useState<'inherit' | 'auto_ready' | 'label'>('inherit')
  const [poolName, setPoolName] = useState('__default__')
  const [dryRun, setDryRun] = useState(true)
  const [syncLabels, setSyncLabels] = useState(false)
  const [enableBatch, setEnableBatch] = useState(false)

  const { data, dataUpdatedAt, isLoading, isFetching, isError, refetch } = useQuery({
    queryKey: ['repos'],
    queryFn: api.listRepos,
    refetchOnWindowFocus: false,
    refetchOnReconnect: false,
    retry: false,
  })

  const { data: availData, isLoading: availLoading } = useQuery({
    queryKey: ['repos-available'],
    queryFn: () => api.listAvailableRepos(),
    enabled: linkOpen && canLinkRepos,
  })

  const { data: poolsData } = useQuery({
    queryKey: ['pools'],
    queryFn: api.listPools,
    enabled: linkOpen && canLinkRepos,
  })

  const syncMut = useMutation({
    mutationFn: (fullName: string) => {
      const [owner, repo] = fullName.split('/')
      return api.syncRepoLabels(owner, repo)
    },
    onSuccess: (res, fullName) => {
      showToast('success', `${t.repos.synced}: +${res.created.length} / =${res.existing.length}`)
      refreshRepoData(fullName)
    },
    onError: (e: Error) => showToast('error', e.message),
  })

  const enableBatchMut = useMutation({
    mutationFn: (fullName: string) => {
      const [owner, repo] = fullName.split('/')
      return api.enableRepoBatchPrerequisites(owner, repo)
    },
    onSuccess: (_, fullName) => {
      showToast('success', t.repos.batchPrereqEnabled)
      refreshRepoData(fullName)
    },
    onError: (e: Error) => showToast('error', e.message),
  })

  const linkMut = useMutation({
    mutationFn: ({ owner, repo, body }: { owner: string; repo: string; body: LinkRepoRequest }) =>
      api.linkRepo(owner, repo, body),
    onSuccess: (res) => {
      const suffix = res.warnings.length > 0 ? ` (${res.warnings[0]})` : ''
      showToast('success', `${t.repos.linkSuccess}: ${res.repo_full_name}${suffix}`)
      setLinkOpen(false)
      setSelectedRepo('')
      setRecentlyLinked(res.repo_full_name)
      refreshRepoData(res.repo_full_name)
      void qc.invalidateQueries({ queryKey: ['repos-available'] })
      void qc.invalidateQueries({ queryKey: ['queues'] })
      void qc.invalidateQueries({ queryKey: ['overview'] })
      void qc.invalidateQueries({ queryKey: ['analytics'] })
      void qc.invalidateQueries({ queryKey: ['global-policy'] })
    },
    onError: (e: Error) => showToast('error', e.message),
  })

  const unlinkMut = useMutation({
    mutationFn: (fullName: string) => {
      const [owner, repo] = fullName.split('/')
      return api.unlinkRepo(owner, repo)
    },
    onSuccess: (_, fullName) => {
      showToast('success', t.repos.unlinkSuccess)
      setUnlinkTarget(null)
      if (recentlyLinked?.toLowerCase() === fullName.toLowerCase()) setRecentlyLinked(null)
      refreshRepoData(fullName)
      void qc.invalidateQueries({ queryKey: ['repos-available'] })
      void qc.invalidateQueries({ queryKey: ['queues'] })
      void qc.invalidateQueries({ queryKey: ['overview'] })
      void qc.invalidateQueries({ queryKey: ['global-policy'] })
    },
    onError: (e: Error) => showToast('error', e.message),
  })

  const repos = useMemo(() => data?.repos ?? [], [data?.repos])
  const searchMatched = useMemo(() => {
    const q = query.trim().toLowerCase()
    if (!q) return repos
    return repos.filter(
      (r) =>
        r.full_name.toLowerCase().includes(q) ||
        (r.pool_name || '').toLowerCase().includes(q),
    )
  }, [repos, query])

  const filterCounts = useMemo(() => {
    let managed = 0
    let unprotected = 0
    let batchPending = 0
    for (const r of searchMatched) {
      if (r.managed) managed += 1
      if (isRepoUnprotected(r)) unprotected += 1
      if (!r.batch_compatible) batchPending += 1
    }
    return {
      all: searchMatched.length,
      managed,
      unprotected,
      batch_pending: batchPending,
    }
  }, [searchMatched])

  const filtered = useMemo(() => {
    if (statusFilter === 'managed') return searchMatched.filter((r) => r.managed)
    if (statusFilter === 'unprotected') return searchMatched.filter(isRepoUnprotected)
    if (statusFilter === 'batch_pending') return searchMatched.filter((r) => !r.batch_compatible)
    return searchMatched
  }, [searchMatched, statusFilter])

  const totalPages = Math.max(1, Math.ceil(filtered.length / pageSize))
  const currentPage = Math.min(page, totalPages)
  const paginated = useMemo(() => {
    const start = (currentPage - 1) * pageSize
    return filtered.slice(start, start + pageSize)
  }, [filtered, currentPage, pageSize])

  const statusChips: { id: RepoStatusFilter; label: string }[] = [
    { id: 'all', label: t.repos.filterAll.replace('{count}', String(filterCounts.all)) },
    { id: 'managed', label: t.repos.filterManaged.replace('{count}', String(filterCounts.managed)) },
    { id: 'unprotected', label: t.repos.filterUnprotected.replace('{count}', String(filterCounts.unprotected)) },
    { id: 'batch_pending', label: t.repos.filterBatchPending.replace('{count}', String(filterCounts.batch_pending)) },
  ]

  const availableRepos = useMemo(() => {
    const list = availData?.repos ?? []
    const q = availSearch.trim().toLowerCase()
    if (!q) return list
    return list.filter(
      (r) =>
        r.full_name.toLowerCase().includes(q) ||
        (r.description || '').toLowerCase().includes(q),
    )
  }, [availData?.repos, availSearch])

  const managedCount = repos.filter((r) => r.managed).length
  const healthyCount = repos.filter(
    (r) => r.has_branch_protection && r.status_check_enabled && r.block_on_outdated_branch,
  ).length

  function selectAvailableRepo(r: AvailableRepo) {
    setSelectedRepo(r.full_name)
    setGrantBot(!r.bot_accessible)
  }

  function openOnboarding(fullName: string, trigger: HTMLButtonElement) {
    onboardingTrigger.current = trigger
    setOnboardingTarget(fullName)
  }

  function refreshRepoData(fullName: string) {
    void qc.invalidateQueries({ queryKey: ['repos'] })
    void qc.invalidateQueries({ queryKey: ['repo-onboarding', fullName.toLowerCase()] })
  }

  function handleLinkSubmit() {
    const trimmed = selectedRepo.trim()
    const parts = trimmed.split('/')
    if (parts.length !== 2 || !parts[0].trim() || !parts[1].trim()) {
      showToast('error', t.repos.onboarding.invalidRepo)
      return
    }
    const body: LinkRepoRequest = {
      grant_bot_collaborator: grantBot,
      bot_permission: botPermission,
      sync_labels: syncLabels,
      enable_batch_prerequisites: enableBatch,
      ...(enrollOverride !== 'inherit' ? { enrollment_mode: enrollOverride } : {}),
      ...(poolName !== '__default__' ? { pool_name: poolName } : {}),
      ...(dryRun ? { dry_run: true } : {}),
    }
    linkMut.mutate({ owner: parts[0].trim(), repo: parts[1].trim(), body })
  }

  const poolOptions = [
    { value: '__default__', label: t.repos.linkPoolDefault },
    ...(poolsData?.pools ?? []).map((p) => ({
      value: p.name,
      label: t.repos.poolOptionLabel.replace('{name}', p.name).replace('{max}', String(p.max_active)),
    })),
  ]

  return (
    <div className="space-y-6">
      <PageHeader
        title={t.repos.title}
        description={t.repos.subtitle}
        actions={
          <div className="flex flex-wrap items-center gap-2">
            {canLinkRepos && (
              <Button
                size="sm"
                onClick={() => {
                  setDryRun(true)
                  setLinkOpen(true)
                }}
              >
                <Link2 className="h-3.5 w-3.5" />
                <span>{t.repos.linkRepo}</span>
              </Button>
            )}
            <Button variant="outline" size="sm" onClick={(event) => openOnboarding('', event.currentTarget)}>
              <ClipboardCheck className="h-3.5 w-3.5" />
              {t.repos.onboarding.action}
            </Button>
            <Button
              variant="outline"
              size="sm"
              onClick={() => void refetch()}
              disabled={isFetching}
            >
              <RefreshCw className={cn('h-3.5 w-3.5', isFetching && 'animate-spin')} />
              <span>{t.status.refresh}</span>
            </Button>
          </div>
        }
      />

      {dataUpdatedAt > 0 && (
        <p className="text-xs text-[var(--app-fg-muted)]">
          {t.repos.snapshotLoaded}{' '}
          <time dateTime={new Date(dataUpdatedAt).toISOString()}>
            {formatDateTime(dataUpdatedAt, locale)}
          </time>
        </p>
      )}
      {isError && (
        <p className="text-sm text-[var(--app-warning)]" role="alert">
          {data ? t.repos.snapshotRefreshFailed : t.repos.snapshotLoadFailed}
        </p>
      )}

      {recentlyLinked && (
        <Card className="flex min-w-0 flex-wrap items-center justify-between gap-2 p-3.5">
          <p className="min-w-0 text-sm text-[var(--app-fg-muted)] [overflow-wrap:anywhere]">
            {t.repos.onboarding.afterLink.replace('{repo}', () => recentlyLinked)}
          </p>
          <Button size="sm" variant="outline" onClick={(event) => openOnboarding(recentlyLinked, event.currentTarget)}>
            <ClipboardCheck className="h-3.5 w-3.5" />
            {t.repos.onboarding.checkLinked}
          </Button>
        </Card>
      )}

      {/* Summary Cards (compact 3-col row on mobile) */}
      <div className="grid grid-cols-3 gap-2.5 sm:gap-4">
        <Card className="p-3 sm:p-4 flex items-center justify-between gap-2">
          <div className="min-w-0">
            <div className="text-[11px] sm:text-xs text-[var(--app-fg-muted)] truncate">{t.repos.summaryTotal}</div>
            <div className="text-xl sm:text-2xl font-bold tabular-nums mt-1 text-[var(--app-fg)]">{data ? repos.length : '—'}</div>
          </div>
          <span className="hidden sm:flex h-9 w-9 shrink-0 rounded-xl bg-[var(--app-primary-soft)] text-[var(--app-primary-text)] border border-[var(--app-primary-border)] items-center justify-center">
            <FolderGit2 className="h-4.5 w-4.5" />
          </span>
        </Card>
        <Card className="p-3 sm:p-4 flex items-center justify-between gap-2">
          <div className="min-w-0">
            <div className="text-[11px] sm:text-xs text-[var(--app-fg-muted)] truncate">{t.repos.summaryManaged}</div>
            <div className="text-xl sm:text-2xl font-bold tabular-nums mt-1 text-[var(--app-info)]">{data ? managedCount : '—'}</div>
          </div>
          <span className="hidden sm:flex h-9 w-9 shrink-0 rounded-xl bg-[var(--app-info-soft)] text-[var(--app-info)] border border-[var(--app-info-border)] items-center justify-center">
            <CheckCircle2 className="h-4.5 w-4.5" />
          </span>
        </Card>
        <Card className="p-3 sm:p-4 flex items-center justify-between gap-2">
          <div className="min-w-0">
            <div className="text-[11px] sm:text-xs text-[var(--app-fg-muted)] truncate">{t.repos.summaryHealthy}</div>
            <div className="text-xl sm:text-2xl font-bold tabular-nums mt-1 text-[var(--app-success)]">{data ? healthyCount : '—'}</div>
          </div>
          <span className="hidden sm:flex h-9 w-9 shrink-0 rounded-xl bg-[var(--app-success-soft)] text-[var(--app-success)] border border-[var(--app-success-border)] items-center justify-center">
            <ShieldCheck className="h-4.5 w-4.5" />
          </span>
        </Card>
      </div>

      {/* Filter Toolbar + Mobile Cards / Desktop Table */}
      <Card className="overflow-hidden">
        <div className="px-4 sm:px-5 py-3.5 sm:py-4 border-b border-[var(--app-border)] flex flex-col gap-3">
          <div className="flex items-center justify-between gap-2.5">
            <div className="relative flex-1 sm:flex-none sm:w-80 min-w-0">
              <Search className="h-4 w-4 text-[var(--app-fg-faint)] absolute left-3 top-2.5" />
              <Input
                value={query}
                onChange={(e) => {
                  setQuery(e.target.value)
                  setPage(1)
                }}
                placeholder={t.repos.searchPlaceholder}
                className="pl-9"
              />
            </div>
            {data && (
              <Badge variant="neutral" className="shrink-0">
                {filtered.length} / {repos.length}
              </Badge>
            )}
          </div>
          <div
            role="group"
            aria-label={t.repos.filterLabel}
            className="flex flex-wrap items-center gap-1.5"
          >
            {statusChips.map((chip) => {
              const active = statusFilter === chip.id
              return (
                <button
                  key={chip.id}
                  type="button"
                  aria-pressed={active}
                  onClick={() => {
                    setStatusFilter(chip.id)
                    setPage(1)
                  }}
                  className={cn(
                    'rounded-lg border px-2.5 py-1.5 text-xs font-medium transition-colors cursor-pointer whitespace-nowrap tabular-nums',
                    active
                      ? 'border-[var(--app-primary-border)] bg-[var(--app-primary-soft)] text-[var(--app-primary-text)]'
                      : 'border-[var(--app-border)] bg-[var(--app-surface)] text-[var(--app-fg-muted)] hover:text-[var(--app-fg)] hover:bg-[var(--app-surface-hover)]',
                  )}
                >
                  {chip.label}
                </button>
              )
            })}
          </div>
        </div>

        {isLoading ? (
          <div className="p-4 sm:p-5 space-y-3">
            <Skeleton className="h-12 w-full" />
            <Skeleton className="h-12 w-full" />
            <Skeleton className="h-12 w-full" />
          </div>
        ) : isError && !data ? null : filtered.length === 0 ? (
          <div className="p-5 sm:p-6">
            <EmptyState icon={FolderGit2} title={t.repos.empty} />
          </div>
        ) : (
          <>
            {/* Mobile & Tablet Compact Repo Cards (< lg) */}
            <div className="lg:hidden p-3.5 grid grid-cols-1 md:grid-cols-2 gap-3" data-testid="repos-mobile-cards">
              {paginated.map((r) => (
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
                      {r.managed && r.dry_run && <Badge variant="warning">{t.status.dryRun}</Badge>}
                      {r.managed && r.paused && (
                        <Badge variant="warning" dot>
                          {t.status.paused}
                        </Badge>
                      )}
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
                    <Button
                      size="sm"
                      variant="outline"
                      className="flex-1"
                      onClick={(event) => openOnboarding(r.full_name, event.currentTarget)}
                    >
                      <ClipboardCheck className="h-3.5 w-3.5" />
                      {t.repos.onboarding.action}
                    </Button>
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
                    {canLinkRepos && r.managed && (
                      <Button
                        size="sm"
                        variant="danger"
                        className="w-full"
                        onClick={() => setUnlinkTarget(r.full_name)}
                      >
                        <Unlink className="h-3.5 w-3.5" />
                        <span>{t.repos.unlinkRepo}</span>
                      </Button>
                    )}
                  </div>
                </article>
              ))}
            </div>

            {/* Desktop Table (>= lg, 6 dedicated columns) */}
            <div className="hidden lg:block overflow-x-auto">
              <table className="w-full text-left text-sm">
                <thead className="border-b border-[var(--app-border)] bg-[var(--app-surface-muted)]/60 text-xs text-[var(--app-fg-muted)]">
                  <tr>
                    <th className="px-5 py-3 font-semibold whitespace-nowrap">{t.repos.repo}</th>
                    <th className="px-4 py-3 font-semibold whitespace-nowrap">{t.repos.colEnrollmentStatus}</th>
                    <th className="px-4 py-3 font-semibold whitespace-nowrap">{t.repos.branch}</th>
                    <th className="px-4 py-3 font-semibold whitespace-nowrap">{t.repos.pool}</th>
                    <th className="px-4 py-3 font-semibold whitespace-nowrap">{t.repos.protection}</th>
                    <th className="px-5 py-3 font-semibold text-right whitespace-nowrap">{t.repos.actions}</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-[var(--app-border)]">
                  {paginated.map((r) => (
                    <tr key={r.full_name} className="hover:bg-[var(--app-surface-hover)] transition-colors">
                      <td className="px-5 py-3.5 whitespace-nowrap">
                        <a
                          href={r.html_url || '#'}
                          target="_blank"
                          rel="noreferrer"
                          className="font-mono font-semibold text-[var(--app-fg)] hover:text-[var(--app-primary-text)] hover:underline inline-flex items-center gap-1.5 whitespace-nowrap"
                        >
                          <span>{r.full_name}</span>
                          <ExternalLink className="h-3.5 w-3.5 text-[var(--app-fg-faint)] shrink-0" />
                        </a>
                      </td>
                      <td className="px-4 py-3.5">
                        <div className="flex flex-wrap items-center gap-1.5">
                          {!r.managed ? (
                            <Badge variant="neutral">{t.repos.unmanaged}</Badge>
                          ) : (
                            <>
                              {r.enrollment_mode && (
                                <Badge variant={r.enrollment_mode === 'auto_ready' ? 'info' : 'neutral'}>
                                  {r.enrollment_mode === 'auto_ready'
                                    ? t.dashboard.enrollmentAutoReady
                                    : t.dashboard.enrollmentLabel}
                                </Badge>
                              )}
                              {r.dry_run && <Badge variant="warning">{t.status.dryRun}</Badge>}
                              {r.paused && (
                                <Badge variant="warning" dot>
                                  {t.status.paused}
                                </Badge>
                              )}
                            </>
                          )}
                        </div>
                      </td>
                      <td className="px-4 py-3.5 font-mono text-xs text-[var(--app-fg-muted)] whitespace-nowrap">
                        {r.default_branch} · {r.default_merge_style || 'merge'}
                      </td>
                      <td className="px-4 py-3.5 whitespace-nowrap">
                        <Badge variant="neutral" className="font-mono">
                          {r.pool_name || '—'}
                        </Badge>
                      </td>
                      <td className="px-4 py-3.5">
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
                      <td className="px-5 py-3.5 text-right whitespace-nowrap">
                        <div className="inline-flex items-center justify-end gap-1.5">
                          <Button
                            size="sm"
                            variant="outline"
                            onClick={(event) => openOnboarding(r.full_name, event.currentTarget)}
                          >
                            <ClipboardCheck className="h-3.5 w-3.5" />
                            {t.repos.onboarding.action}
                          </Button>
                          <Button size="sm" variant="ghost" asChild>
                            <Link to={`/queues?tab=history&repo=${encodeURIComponent(r.full_name)}`}>
                              <History className="h-3.5 w-3.5" />
                              <span>{t.repos.viewHistory}</span>
                            </Link>
                          </Button>
                          <DropdownMenu>
                            <DropdownMenuTrigger asChild>
                              <Button
                                size="iconSm"
                                variant="ghost"
                                aria-label={`${t.status.moreActions}: ${r.full_name}`}
                              >
                                <MoreHorizontal className="h-4 w-4" />
                              </Button>
                            </DropdownMenuTrigger>
                            <DropdownMenuContent align="end" className="w-48">
                              <DropdownMenuItem
                                onSelect={() => navigate(`/events?repo=${encodeURIComponent(r.full_name)}`)}
                              >
                                <ScrollText className="h-3.5 w-3.5 text-[var(--app-fg-muted)]" />
                                <span>{t.repos.viewEvents}</span>
                              </DropdownMenuItem>
                              {canWriteRepos && (
                                <DropdownMenuItem
                                  disabled={syncMut.isPending}
                                  onSelect={() => syncMut.mutate(r.full_name)}
                                >
                                  <Tag className="h-3.5 w-3.5 text-[var(--app-fg-muted)]" />
                                  <span>{t.repos.syncLabels}</span>
                                </DropdownMenuItem>
                              )}
                              {canWriteRepos && !r.batch_compatible && (r.required_approvals ?? 0) === 0 && (
                                <DropdownMenuItem
                                  disabled={enableBatchMut.isPending}
                                  onSelect={() => enableBatchMut.mutate(r.full_name)}
                                >
                                  <Layers className="h-3.5 w-3.5 text-[var(--app-fg-muted)]" />
                                  <span>{t.repos.enableBatchPrereq}</span>
                                </DropdownMenuItem>
                              )}
                              {canLinkRepos && r.managed && (
                                <>
                                  <DropdownMenuSeparator />
                                  <DropdownMenuItem
                                    destructive
                                    onSelect={() => setUnlinkTarget(r.full_name)}
                                  >
                                    <Unlink className="h-3.5 w-3.5" />
                                    <span>{t.repos.unlinkRepo}</span>
                                  </DropdownMenuItem>
                                </>
                              )}
                            </DropdownMenuContent>
                          </DropdownMenu>
                        </div>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </>
        )}

        <AppPagination
          page={currentPage}
          pageSize={pageSize}
          total={filtered.length}
          onPageChange={setPage}
          onPageSizeChange={(nextSize) => {
            setPageSize(nextSize)
            setPage(1)
          }}
        />
      </Card>

      {/* Link Gitea Repository Dialog */}
      <Dialog open={linkOpen} onOpenChange={setLinkOpen}>
        <DialogContent className="w-[min(94vw,42rem)] max-h-[88dvh] overflow-y-auto">
          <DialogHeader>
            <DialogTitle>{t.repos.linkDialogTitle}</DialogTitle>
            <DialogDescription>{t.repos.linkDialogDesc}</DialogDescription>
          </DialogHeader>

          <div className="mt-4 space-y-4">
            {availData && !availData.oauth_token_available && (
              <div className="rounded-lg border border-[var(--app-info-border)] bg-[var(--app-info-soft)] px-3.5 py-2.5 text-xs text-[var(--app-fg)]">
                {t.repos.linkOauthNotice}
              </div>
            )}

            <div className="relative">
              <Search className="h-4 w-4 text-[var(--app-fg-faint)] absolute left-3 top-2.5" />
              <Input
                value={availSearch}
                onChange={(e) => setAvailSearch(e.target.value)}
                placeholder={t.repos.linkSearchPlaceholder}
                className="pl-9"
              />
            </div>

            <div className="max-h-52 overflow-y-auto rounded-xl border border-[var(--app-border)] divide-y divide-[var(--app-border)]">
              {availLoading ? (
                <div className="p-3 space-y-2">
                  <Skeleton className="h-9 w-full" />
                  <Skeleton className="h-9 w-full" />
                </div>
              ) : availableRepos.length === 0 ? (
                <div className="p-4 text-xs text-[var(--app-fg-muted)] text-center">{t.repos.empty}</div>
              ) : (
                availableRepos.map((r) => {
                  const active = selectedRepo.toLowerCase() === r.full_name.toLowerCase()
                  return (
                    <button
                      key={r.full_name}
                      type="button"
                      onClick={() => selectAvailableRepo(r)}
                      className={cn(
                        'w-full text-left px-3.5 py-2.5 flex items-center justify-between gap-2 transition-colors',
                        active
                          ? 'bg-[var(--app-primary-soft)]'
                          : 'hover:bg-[var(--app-surface-hover)]',
                      )}
                    >
                      <div className="min-w-0">
                        <div className="font-mono text-xs font-semibold text-[var(--app-fg)] truncate flex items-center gap-1.5">
                          <span>{r.full_name}</span>
                          {r.private && <Lock className="h-3 w-3 text-[var(--app-fg-faint)] shrink-0" />}
                        </div>
                        {r.description && (
                          <div className="text-[11px] text-[var(--app-fg-muted)] truncate mt-0.5">{r.description}</div>
                        )}
                      </div>
                      <div className="flex items-center gap-1.5 shrink-0">
                        {r.managed && <Badge variant="success">{t.repos.linkAlreadyManaged}</Badge>}
                        <Badge variant={r.bot_accessible ? 'info' : 'warning'}>
                          {r.bot_accessible ? t.repos.linkBotAccessible : t.repos.linkNeedsBotGrant}
                        </Badge>
                      </div>
                    </button>
                  )
                })
              )}
            </div>

            <div className="space-y-1.5">
              <Label>{t.repos.linkManualLabel}</Label>
              <Input
                value={selectedRepo}
                onChange={(e) => setSelectedRepo(e.target.value)}
                placeholder={t.repos.linkManualPlaceholder}
                className="font-mono text-xs"
              />
            </div>

            <div className="grid grid-cols-1 sm:grid-cols-2 gap-3 pt-1">
              <div className="space-y-1.5">
                <Label>{t.repos.linkEnrollmentOverride}</Label>
                <AppSelect
                  value={enrollOverride}
                  onValueChange={(v) => setEnrollOverride(v as 'inherit' | 'auto_ready' | 'label')}
                  options={[
                    { value: 'inherit', label: t.repos.linkEnrollmentInherit },
                    { value: 'auto_ready', label: t.dashboard.enrollmentAutoReady },
                    { value: 'label', label: t.dashboard.enrollmentLabel },
                  ]}
                />
              </div>
              <div className="space-y-1.5">
                <Label>{t.repos.linkPoolAttach}</Label>
                <AppSelect value={poolName} onValueChange={setPoolName} options={poolOptions} />
              </div>
            </div>

            <div className="rounded-xl border border-[var(--app-border)] bg-[var(--app-surface-muted)]/35 p-3.5 space-y-3">
              <div className="flex items-center justify-between gap-3">
                <label className="text-xs text-[var(--app-fg)] font-medium cursor-pointer flex items-center gap-2">
                  <Switch checked={grantBot} onCheckedChange={setGrantBot} />
                  <span>{t.repos.linkGrantBot}</span>
                </label>
                {grantBot && (
                  <AppSelect
                    value={botPermission}
                    onValueChange={(v) => setBotPermission(v as 'admin' | 'write')}
                    options={[
                      { value: 'admin', label: t.repos.botPermAdmin },
                      { value: 'write', label: t.repos.botPermWrite },
                    ]}
                    className="w-36 h-8 text-xs"
                  />
                )}
              </div>
              <label className="text-xs text-[var(--app-fg)] cursor-pointer flex items-center gap-2">
                <Switch checked={dryRun} onCheckedChange={setDryRun} />
                <span>{t.repos.linkDryRun}</span>
              </label>
              {!dryRun && <p className="text-xs text-[var(--app-warning)]">{t.repos.linkDryRunOff}</p>}
              <label className="text-xs text-[var(--app-fg)] cursor-pointer flex items-center gap-2">
                <Switch checked={syncLabels} onCheckedChange={setSyncLabels} />
                <span>{t.repos.linkSyncLabels}</span>
              </label>
              <label className="text-xs text-[var(--app-fg)] cursor-pointer flex items-center gap-2">
                <Switch checked={enableBatch} onCheckedChange={setEnableBatch} />
                <span>{t.repos.linkEnableBatch}</span>
              </label>
            </div>
          </div>

          <DialogFooter className="mt-5">
            <Button variant="outline" onClick={() => setLinkOpen(false)}>
              {t.status.cancel}
            </Button>
            <Button onClick={handleLinkSubmit} disabled={!selectedRepo.trim() || linkMut.isPending}>
              <Link2 className="h-4 w-4" />
              <span>{t.repos.linkSubmit}</span>
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      {onboardingTarget !== null && (
        <RepoOnboardingDialog
          initialRepo={onboardingTarget}
          onClose={() => setOnboardingTarget(null)}
          onRestoreFocus={() => onboardingTrigger.current?.focus()}
        />
      )}

      <ConfirmDialog
        open={Boolean(unlinkTarget)}
        onOpenChange={(open) => !open && setUnlinkTarget(null)}
        title={t.repos.unlinkConfirmTitle}
        description={unlinkTarget ? `${unlinkTarget} — ${t.repos.unlinkConfirmDesc}` : t.repos.unlinkConfirmDesc}
        confirmLabel={t.repos.unlinkRepo}
        cancelLabel={t.status.cancel}
        danger
        loading={unlinkMut.isPending}
        onConfirm={() => unlinkTarget && unlinkMut.mutate(unlinkTarget)}
      />
    </div>
  )
}
