import { useMemo, useRef, useState } from 'react'
import { Link, useNavigate } from 'react-router-dom'
import { keepPreviousData, useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import {
  CheckCircle2,
  ClipboardCheck,
  ExternalLink,
  FolderGit2,
  History,
  Layers,
  Link2,
  MoreHorizontal,
  RefreshCw,
  ScrollText,
  ShieldAlert,
  ShieldCheck,
  Tag,
  Unlink,
} from 'lucide-react'
import { api, type RepoDiagnostic } from '@/api/client'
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
import { Card } from '@/components/ui/card'
import { AppSelect, ConfirmDialog, EmptyState, PageHeader, Tooltip, TooltipProvider } from '@/components/ui/controls'
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuSeparator, DropdownMenuTrigger } from '@/components/ui/dropdown-menu'
import { useAuthCapabilities } from '@/lib/useAuthCapabilities'
import { cn, formatDateTime } from '@/lib/utils'
import { getMessages } from '@/locales'
import { useUIStore } from '@/stores/uiStore'
import { LinkRepoDialog } from './LinkRepoDialog'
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
  const [poolFilter, setPoolFilter] = useState('')
  const [page, setPage] = useState(1)
  const [pageSize, setPageSize] = useState(20)
  const [linkOpen, setLinkOpen] = useState(false)
  const [unlinkTarget, setUnlinkTarget] = useState<string | null>(null)
  const [onboardingTarget, setOnboardingTarget] = useState<string | null>(null)
  const [recentlyLinked, setRecentlyLinked] = useState<string | null>(null)
  const onboardingTrigger = useRef<HTMLButtonElement | null>(null)

  const { data, dataUpdatedAt, isLoading, isFetching, isPlaceholderData, isError, refetch } = useQuery({
    queryKey: ['repos'],
    queryFn: api.listRepos,
    placeholderData: keepPreviousData,
    refetchOnWindowFocus: false,
    refetchOnReconnect: false,
    retry: false,
  })

  function refreshRepoData(fullName: string) {
    void qc.invalidateQueries({ queryKey: ['repos'] })
    void qc.invalidateQueries({ queryKey: ['repo-onboarding', fullName.toLowerCase()] })
  }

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
      void qc.invalidateQueries({ queryKey: ['policy-global'] })
    },
    onError: (e: Error) => showToast('error', e.message),
  })

  const repos = useMemo(() => data?.repos ?? [], [data?.repos])

  const poolFilterOptions = useMemo(() => {
    const names = Array.from(new Set(repos.map((r) => r.pool_name).filter((n): n is string => Boolean(n)))).sort()
    return [
      { value: '', label: t.repos.filterPoolAll },
      ...names.map((name) => ({ value: name, label: name })),
    ]
  }, [repos, t.repos.filterPoolAll])

  const searchAndPoolMatched = useMemo(() => {
    const q = query.trim().toLowerCase()
    return repos.filter((r) => {
      if (poolFilter && (r.pool_name || '') !== poolFilter) return false
      if (!q) return true
      return r.full_name.toLowerCase().includes(q) || (r.pool_name || '').toLowerCase().includes(q)
    })
  }, [repos, query, poolFilter])

  const filterCounts = useMemo(() => {
    let managed = 0
    let unprotected = 0
    let batchPending = 0
    for (const r of searchAndPoolMatched) {
      if (r.managed) managed += 1
      if (isRepoUnprotected(r)) unprotected += 1
      if (!r.batch_compatible) batchPending += 1
    }
    return {
      all: searchAndPoolMatched.length,
      managed,
      unprotected,
      batch_pending: batchPending,
    }
  }, [searchAndPoolMatched])

  const filtered = useMemo(() => {
    if (statusFilter === 'managed') return searchAndPoolMatched.filter((r) => r.managed)
    if (statusFilter === 'unprotected') return searchAndPoolMatched.filter(isRepoUnprotected)
    if (statusFilter === 'batch_pending') return searchAndPoolMatched.filter((r) => !r.batch_compatible)
    return searchAndPoolMatched
  }, [searchAndPoolMatched, statusFilter])

  const statusChips = useMemo(
    () => [
      { id: 'all', label: t.repos.filterAll.replace('{count}', String(filterCounts.all)) },
      { id: 'managed', label: t.repos.filterManaged.replace('{count}', String(filterCounts.managed)) },
      { id: 'unprotected', label: t.repos.filterUnprotected.replace('{count}', String(filterCounts.unprotected)) },
      { id: 'batch_pending', label: t.repos.filterBatchPending.replace('{count}', String(filterCounts.batch_pending)) },
    ],
    [filterCounts, t.repos],
  )

  const managedCount = repos.filter((r) => r.managed).length
  const healthyCount = repos.filter(
    (r) => r.has_branch_protection && r.status_check_enabled && r.block_on_outdated_branch,
  ).length

  function openOnboarding(fullName: string, trigger: HTMLButtonElement) {
    onboardingTrigger.current = trigger
    setOnboardingTarget(fullName)
  }

  const appliedFilters = useMemo<AppliedFilterChip[]>(() => {
    const chips: AppliedFilterChip[] = []
    if (query.trim()) {
      chips.push({
        key: 'query',
        label: t.repos.repo,
        value: query.trim(),
        onRemove: () => {
          setQuery('')
          setPage(1)
        },
      })
    }
    if (poolFilter) {
      chips.push({
        key: 'pool',
        label: t.repos.pool,
        value: poolFilter,
        onRemove: () => {
          setPoolFilter('')
          setPage(1)
        },
      })
    }
    if (statusFilter !== 'all') {
      const match = statusChips.find((c) => c.id === statusFilter)
      chips.push({
        key: 'status',
        label: t.repos.colEnrollmentStatus,
        value: match ? match.label : statusFilter,
        onRemove: () => {
          setStatusFilter('all')
          setPage(1)
        },
      })
    }
    return chips
  }, [poolFilter, query, statusChips, statusFilter, t.repos.colEnrollmentStatus, t.repos.pool, t.repos.repo])

  const columns = useMemo<DataTableColumn<RepoDiagnostic>[]>(
    () => [
      {
        key: 'repo',
        label: t.repos.repo,
        pinned: true,
        cellClassName: 'whitespace-nowrap',
        render: (r) => (
          <a
            href={r.html_url || '#'}
            target="_blank"
            rel="noreferrer"
            className="font-mono font-semibold text-[var(--app-fg)] hover:text-[var(--app-primary-text)] hover:underline inline-flex items-center gap-1.5 whitespace-nowrap"
          >
            <span>{r.full_name}</span>
            <ExternalLink className="h-3.5 w-3.5 text-[var(--app-fg-faint)] shrink-0" />
          </a>
        ),
      },
      {
        key: 'enrollment',
        label: t.repos.colEnrollmentStatus,
        render: (r) => (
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
        ),
      },
      {
        key: 'branch',
        label: t.repos.branch,
        cellClassName: 'font-mono text-xs text-[var(--app-fg-muted)] whitespace-nowrap',
        render: (r) => `${r.default_branch} · ${r.default_merge_style || 'merge'}`,
      },
      {
        key: 'pool',
        label: t.repos.pool,
        cellClassName: 'whitespace-nowrap',
        render: (r) => (
          <Badge variant="neutral" className="font-mono">
            {r.pool_name || '—'}
          </Badge>
        ),
      },
      {
        key: 'protection',
        label: t.repos.protection,
        render: (r) => (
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
            <Badge variant={r.batch_compatible ? 'success' : 'neutral'}>
              <Layers className="h-3 w-3" />
              {r.batch_compatible ? t.repos.batchReady : t.repos.batchNotReady}
            </Badge>
          </div>
        ),
      },
      {
        key: 'approvals',
        label: t.repos.colApprovals,
        defaultHidden: true,
        align: 'right',
        cellClassName: 'tabular-nums text-xs text-[var(--app-fg-muted)] whitespace-nowrap',
        render: (r) => String(r.required_approvals ?? 0),
      },
      {
        key: 'batch_note',
        label: t.repos.colBatchNote,
        defaultHidden: true,
        cellClassName: 'text-xs text-[var(--app-fg-muted)] max-w-[16rem]',
        render: (r) => r.batch_incompatibility_reason || '—',
      },
      {
        key: 'actions',
        label: t.repos.actions,
        pinned: true,
        align: 'right',
        cellClassName: 'whitespace-nowrap',
        render: (r) => (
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
                    <DropdownMenuItem destructive onSelect={() => setUnlinkTarget(r.full_name)}>
                      <Unlink className="h-3.5 w-3.5" />
                      <span>{t.repos.unlinkRepo}</span>
                    </DropdownMenuItem>
                  </>
                )}
              </DropdownMenuContent>
            </DropdownMenu>
          </div>
        ),
      },
    ],
    [
      canLinkRepos,
      canWriteRepos,
      enableBatchMut,
      navigate,
      syncMut,
      t,
    ],
  )

  const columnSettings = useTableColumnSettings('repos', columns)

  return (
    <div className="space-y-6">
      <PageHeader
        title={t.repos.title}
        description={t.repos.subtitle}
        actions={
          <div className="flex flex-wrap items-center gap-2">
            {canLinkRepos && (
              <Button size="sm" onClick={() => setLinkOpen(true)}>
                <Link2 className="h-3.5 w-3.5" />
                <span>{t.repos.linkRepo}</span>
              </Button>
            )}
            <Button variant="outline" size="sm" onClick={(event) => openOnboarding('', event.currentTarget)}>
              <ClipboardCheck className="h-3.5 w-3.5" />
              {t.repos.onboarding.action}
            </Button>
            <TooltipProvider>
              <Tooltip content={t.repos.syncForgeTooltip} side="bottom">
                <Button variant="outline" size="sm" onClick={() => void refetch()} disabled={isFetching}>
                  <RefreshCw className={cn('h-3.5 w-3.5', isFetching && 'animate-spin')} />
                  <span>{t.repos.syncForge}</span>
                </Button>
              </Tooltip>
            </TooltipProvider>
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

      <div className="grid grid-cols-3 gap-2.5 sm:gap-4">
        <Card className="p-3 sm:p-4 flex items-center justify-between gap-2">
          <div className="min-w-0">
            <div className="text-[11px] sm:text-xs text-[var(--app-fg-muted)] truncate">{t.repos.summaryTotal}</div>
            <div className="text-xl sm:text-2xl font-bold tabular-nums mt-1 text-[var(--app-fg)]">
              {data ? repos.length : '—'}
            </div>
          </div>
          <span className="hidden sm:flex h-9 w-9 shrink-0 rounded-xl bg-[var(--app-primary-soft)] text-[var(--app-primary-text)] border border-[var(--app-primary-border)] items-center justify-center">
            <FolderGit2 className="h-4.5 w-4.5" />
          </span>
        </Card>
        <Card className="p-3 sm:p-4 flex items-center justify-between gap-2">
          <div className="min-w-0">
            <div className="text-[11px] sm:text-xs text-[var(--app-fg-muted)] truncate">{t.repos.summaryManaged}</div>
            <div className="text-xl sm:text-2xl font-bold tabular-nums mt-1 text-[var(--app-info)]">
              {data ? managedCount : '—'}
            </div>
          </div>
          <span className="hidden sm:flex h-9 w-9 shrink-0 rounded-xl bg-[var(--app-info-soft)] text-[var(--app-info)] border border-[var(--app-info-border)] items-center justify-center">
            <CheckCircle2 className="h-4.5 w-4.5" />
          </span>
        </Card>
        <Card className="p-3 sm:p-4 flex items-center justify-between gap-2">
          <div className="min-w-0">
            <div className="text-[11px] sm:text-xs text-[var(--app-fg-muted)] truncate">{t.repos.summaryHealthy}</div>
            <div className="text-xl sm:text-2xl font-bold tabular-nums mt-1 text-[var(--app-success)]">
              {data ? healthyCount : '—'}
            </div>
          </div>
          <span className="hidden sm:flex h-9 w-9 shrink-0 rounded-xl bg-[var(--app-success-soft)] text-[var(--app-success)] border border-[var(--app-success-border)] items-center justify-center">
            <ShieldCheck className="h-4.5 w-4.5" />
          </span>
        </Card>
      </div>

      <AppListPanel
        toolbar={
          <AppListFilterToolbar
            searchValue={query}
            onSearchChange={(val) => {
              setQuery(val)
              setPage(1)
            }}
            searchPlaceholder={t.repos.searchPlaceholder}
            filters={
              poolFilterOptions.length > 1 ? (
                <AppSelect
                  value={poolFilter}
                  onValueChange={(v) => {
                    setPoolFilter(v)
                    setPage(1)
                  }}
                  options={poolFilterOptions}
                  ariaLabel={t.repos.pool}
                  className="w-full sm:w-44"
                />
              ) : undefined
            }
            quickFilters={statusChips}
            activeQuickFilter={statusFilter}
            onQuickFilterChange={(id) => {
              setStatusFilter(id as RepoStatusFilter)
              setPage(1)
            }}
            quickFilterAriaLabel={t.repos.filterLabel}
            countBadge={data ? `${filtered.length} / ${repos.length}` : undefined}
            trailing={<AppTableColumnSettings controller={columnSettings} />}
            appliedFilters={appliedFilters}
            onResetAll={() => {
              setQuery('')
              setPoolFilter('')
              setStatusFilter('all')
              setPage(1)
            }}
          />
        }
      >
        {isError && !data ? null : (
          <div className={cn('transition-opacity duration-[var(--app-motion-ui)]', isPlaceholderData && 'opacity-60')}>
          <AppDataTable
            columns={columns}
            columnSettings={columnSettings}
            rows={filtered}
            rowKey={(r) => r.full_name}
            loading={isLoading}
            empty={<EmptyState icon={FolderGit2} title={t.repos.empty} />}
            mobileCardsTestId="repos-mobile-cards"
            renderMobileCard={(r) => (
              <article className="rounded-xl border border-[var(--app-border)] bg-[var(--app-surface-muted)]/35 p-3.5 space-y-3">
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
                  <Badge variant={r.batch_compatible ? 'success' : 'neutral'}>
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
            )}
            pagination={{
              mode: 'client',
              page,
              pageSize,
              onPageChange: setPage,
              onPageSizeChange: (nextSize) => {
                setPageSize(nextSize)
                setPage(1)
              },
            }}
          />
          </div>
        )}
      </AppListPanel>

      {canLinkRepos && (
        <LinkRepoDialog
          open={linkOpen}
          onOpenChange={setLinkOpen}
          onLinked={(fullName) => {
            setRecentlyLinked(fullName)
            refreshRepoData(fullName)
          }}
        />
      )}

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
