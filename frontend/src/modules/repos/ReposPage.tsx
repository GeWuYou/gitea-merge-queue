import { useCallback, useMemo, useRef, useState } from 'react'
import { useNavigate } from 'react-router-dom'
import { keepPreviousData, useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { ClipboardCheck, FolderGit2, Link2, RefreshCw } from 'lucide-react'
import { api, type RepoDiagnostic } from '@/api/client'
import {
  AppDataTable,
  AppListFilterToolbar,
  AppListPanel,
  AppTableColumnSettings,
  useTableColumnSettings,
  type AppliedFilterChip,
} from '@/components/data'
import { Button } from '@/components/ui/button'
import { Card } from '@/components/ui/card'
import { AppSelect, ConfirmDialog, EmptyState, PageHeader, Tooltip, TooltipProvider } from '@/components/ui/controls'
import { useAuthCapabilities } from '@/lib/useAuthCapabilities'
import { cn, formatDateTime } from '@/lib/utils'
import { resolveApiErrorMessage } from '@/api/clientError'
import { getMessages } from '@/locales'
import { useUIStore } from '@/stores/uiStore'
import { LinkRepoDialog } from './LinkRepoDialog'
import { createRepoColumns } from './repoColumns'
import { RepoMobileCard, RepoSummaryCards } from './RepoDiagnosticsWidgets'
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
    onError: (e: Error) => showToast('error', resolveApiErrorMessage(e, t.apiErrors)),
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
    onError: (e: Error) => showToast('error', resolveApiErrorMessage(e, t.apiErrors)),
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
    onError: (e: Error) => showToast('error', resolveApiErrorMessage(e, t.apiErrors)),
  })

  const repos = useMemo(() => data?.repos ?? [], [data?.repos])

  const poolFilterOptions = useMemo(() => {
    const names = Array.from(new Set(repos.map((r) => r.pool_name).filter((n): n is string => Boolean(n)))).sort()
    return [{ value: '', label: t.repos.filterPoolAll }, ...names.map((name) => ({ value: name, label: name }))]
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
    return { all: searchAndPoolMatched.length, managed, unprotected, batch_pending: batchPending }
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
  const healthyCount = repos.filter((r) => !isRepoUnprotected(r)).length

  const openOnboarding = useCallback((fullName: string, trigger: HTMLButtonElement) => {
    onboardingTrigger.current = trigger
    setOnboardingTarget(fullName)
  }, [])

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

  const columns = useMemo(
    () =>
      createRepoColumns({
        locale,
        canWriteRepos,
        canLinkRepos,
        syncPending: syncMut.isPending,
        enableBatchPending: enableBatchMut.isPending,
        onOpenOnboarding: openOnboarding,
        onNavigateEvents: (fullName) => navigate(`/events?repo=${encodeURIComponent(fullName)}`),
        onSyncLabels: (fullName) => syncMut.mutate(fullName),
        onEnableBatch: (fullName) => enableBatchMut.mutate(fullName),
        onUnlink: setUnlinkTarget,
      }),
    [canLinkRepos, canWriteRepos, enableBatchMut, locale, navigate, openOnboarding, syncMut],
  )

  const columnSettings = useTableColumnSettings('repos', columns)

  return (
    <div className="space-y-4 sm:space-y-6">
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
          <time dateTime={new Date(dataUpdatedAt).toISOString()}>{formatDateTime(dataUpdatedAt, locale)}</time>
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

      <RepoSummaryCards
        hasData={Boolean(data)}
        totalCount={repos.length}
        managedCount={managedCount}
        healthyCount={healthyCount}
        locale={locale}
      />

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
                  layout="compact"
                  value={poolFilter}
                  onValueChange={(v) => {
                    setPoolFilter(v)
                    setPage(1)
                  }}
                  options={poolFilterOptions}
                  ariaLabel={t.repos.pool}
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
            trailing={<AppTableColumnSettings controller={columnSettings} hideBelow="lg" />}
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
                <RepoMobileCard
                  repo={r}
                  locale={locale}
                  canWriteRepos={canWriteRepos}
                  canLinkRepos={canLinkRepos}
                  syncPending={syncMut.isPending}
                  enableBatchPending={enableBatchMut.isPending}
                  onOpenOnboarding={openOnboarding}
                  onNavigateEvents={(fullName) => navigate(`/events?repo=${encodeURIComponent(fullName)}`)}
                  onSyncLabels={(fullName) => syncMut.mutate(fullName)}
                  onEnableBatch={(fullName) => enableBatchMut.mutate(fullName)}
                  onUnlink={setUnlinkTarget}
                />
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
