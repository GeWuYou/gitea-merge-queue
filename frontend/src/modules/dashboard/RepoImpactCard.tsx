import { useMemo } from 'react'
import { FolderGit2, X } from 'lucide-react'
import type { RepoAnalytics, RepoHealthScore } from '@/api/client'
import { AppDataTable, AppTableColumnSettings, useTableColumnSettings, type DataTableColumn } from '@/components/data'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { DomainCard } from '@/components/ui/card'
import { EmptyState } from '@/components/ui/controls'
import { cn, formatDuration, formatNumber, formatPercent } from '@/lib/utils'
import { getMessages } from '@/locales'
import { useUIStore } from '@/stores/uiStore'

function healthBadgeVariant(grade: RepoHealthScore['grade']): 'success' | 'warning' | 'danger' {
  if (grade === 'A' || grade === 'B') return 'success'
  if (grade === 'C') return 'warning'
  return 'danger'
}

function formatHealthTooltip(health: RepoHealthScore, perfectLabel: string): string {
  const deductions = health.factors.filter((f) => f.delta < 0).slice(0, 3)
  if (deductions.length === 0) return perfectLabel
  return deductions.map((f) => `${f.summary} (${f.delta})`).join(' · ')
}

interface RepoImpactCardProps {
  repos: RepoAnalytics[]
  selectedRepo: string
  onSelectRepo: (repo: string) => void
  isLoading: boolean
}

export function RepoImpactCard({ repos, selectedRepo, onSelectRepo, isLoading }: RepoImpactCardProps) {
  const locale = useUIStore((s) => s.locale)
  const t = getMessages(locale)

  const columns = useMemo<DataTableColumn<RepoAnalytics>[]>(
    () => [
      {
        key: 'repo',
        label: t.dashboard.repoColRepo,
        pinned: true,
        render: (r) => (
          <div className="space-y-1 min-w-0">
            <div className="font-mono text-xs font-semibold text-[var(--app-fg)] whitespace-nowrap">
              {r.repo_full_name}
            </div>
            <div className="flex items-center flex-wrap gap-1.5">
              {r.pool_name && (
                <Badge variant="neutral" className="text-[10px] px-1.5 py-0 font-mono">
                  {r.pool_name}
                </Badge>
              )}
              <Badge
                variant={r.enrollment_mode === 'auto_ready' ? 'info' : 'neutral'}
                className="text-[10px] px-1.5 py-0"
              >
                {r.enrollment_mode === 'auto_ready' ? t.dashboard.enrollmentAutoReady : t.dashboard.enrollmentLabel}
              </Badge>
              {r.paused && (
                <Badge variant="warning" className="text-[10px] px-1.5 py-0">
                  {t.status.paused}
                </Badge>
              )}
            </div>
          </div>
        ),
      },
      {
        key: 'health',
        label: t.dashboard.repoColHealth,
        align: 'center',
        cellClassName: 'whitespace-nowrap',
        render: (r) => {
          if (!r.health_score) {
            return <span className="text-xs text-[var(--app-fg-faint)]">—</span>
          }
          const tip = formatHealthTooltip(r.health_score, t.dashboard.repoHealthPerfect)
          return (
            <Badge
              variant={healthBadgeVariant(r.health_score.grade)}
              className="font-mono tabular-nums text-[11px]"
              title={tip}
              data-testid="repo-health-badge"
            >
              {r.health_score.grade} · {r.health_score.score}
            </Badge>
          )
        },
      },
      {
        key: 'merged',
        label: t.dashboard.repoColMerged,
        align: 'right',
        cellClassName: 'font-semibold tabular-nums whitespace-nowrap text-[var(--app-success)]',
        render: (r) => formatNumber(r.merged_by_queue, locale),
      },
      {
        key: 'updates',
        label: t.dashboard.repoColUpdates,
        align: 'right',
        cellClassName: 'tabular-nums whitespace-nowrap text-[var(--app-chart-updates)]',
        render: (r) => formatNumber(r.branch_updates, locale),
      },
      {
        key: 'ejected',
        label: t.dashboard.repoColEjected,
        align: 'right',
        cellClassName: 'tabular-nums whitespace-nowrap',
        render: (r) => (
          <span className={cn(r.ejected > 0 ? 'text-[var(--app-danger)] font-medium' : 'text-[var(--app-fg-muted)]')}>
            {formatNumber(r.ejected, locale)}
          </span>
        ),
      },
      {
        key: 'saved_ci',
        label: t.dashboard.repoColSavedCI,
        align: 'right',
        cellClassName: 'tabular-nums whitespace-nowrap text-[var(--app-warning)]',
        render: (r) => formatNumber(r.cancelled_main_ci, locale),
      },
      {
        key: 'pass_rate',
        label: t.dashboard.repoColPassRate,
        cellClassName: 'min-w-[116px] whitespace-nowrap',
        render: (r) => {
          const passPct = r.success_rate ?? null
          if (passPct === null) {
            return <span className="text-xs text-[var(--app-fg-faint)]">—</span>
          }
          return (
            <div className="flex items-center gap-2">
              <div className="h-1.5 flex-1 rounded-full bg-[var(--app-border)] overflow-hidden">
                <div
                  className={cn(
                    'h-full rounded-full',
                    passPct >= 80
                      ? 'bg-[var(--app-success)]'
                      : passPct >= 50
                        ? 'bg-[var(--app-warning)]'
                        : 'bg-[var(--app-danger)]',
                  )}
                  style={{ width: `${Math.max(6, Math.min(100, passPct))}%` }}
                />
              </div>
              <span className="text-xs tabular-nums text-[var(--app-fg-muted)] w-10 text-right">
                {formatPercent(passPct)}
              </span>
            </div>
          )
        },
      },
      {
        key: 'avg_lead',
        label: t.dashboard.repoColAvgLead,
        align: 'right',
        cellClassName: 'text-xs tabular-nums whitespace-nowrap text-[var(--app-fg-muted)]',
        render: (r) => formatDuration(r.avg_lead_time_sec),
      },
    ],
    [locale, t.dashboard, t.status.paused],
  )

  const columnSettings = useTableColumnSettings('dashboard-repo-impact', columns)

  return (
    <DomainCard
      title={t.dashboard.repoImpactTitle}
      description={t.dashboard.repoImpactDesc}
      icon={FolderGit2}
      actions={
        <div className="flex items-center gap-2">
          {selectedRepo && (
            <Button variant="outline" size="sm" onClick={() => onSelectRepo('')}>
              <X className="h-3.5 w-3.5" />
              <span>{t.dashboard.clearRepoFilter}</span>
            </Button>
          )}
          {repos.length > 0 && <AppTableColumnSettings controller={columnSettings} hideBelow="md" />}
        </div>
      }
      contentClassName="px-0 pb-2"
    >
      <AppDataTable
        columns={columns}
        columnSettings={columnSettings}
        rows={repos}
        rowKey={(r) => r.repo_full_name}
        loading={isLoading && repos.length === 0}
        empty={<EmptyState icon={FolderGit2} title={t.dashboard.repoImpactEmpty} />}
        responsiveBreakpoint="md"
        mobileCardsTestId="repo-impact-mobile-cards"
        mobileGridClassName="px-4 pb-3 space-y-2.5"
        onRowClick={(r) => {
          const isSelected = selectedRepo.toLowerCase() === r.repo_full_name.toLowerCase()
          onSelectRepo(isSelected ? '' : r.repo_full_name)
        }}
        isRowSelected={(r) => selectedRepo.toLowerCase() === r.repo_full_name.toLowerCase()}
        renderMobileCard={(r) => {
          const isSelected = selectedRepo.toLowerCase() === r.repo_full_name.toLowerCase()
          const passPct = r.success_rate ?? null
          return (
            <button
              type="button"
              aria-pressed={isSelected}
              onClick={() => onSelectRepo(isSelected ? '' : r.repo_full_name)}
              className={cn(
                'w-full text-left rounded-xl border p-3.5 space-y-2.5 transition-colors cursor-pointer focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--app-ring)]',
                isSelected
                  ? 'border-[var(--app-primary)] bg-[var(--app-primary-soft)]/60'
                  : 'border-[var(--app-border)] bg-[var(--app-surface-muted)]/35 hover:bg-[var(--app-surface-hover)]',
              )}
            >
              <div className="flex items-start justify-between gap-2">
                <div className="min-w-0 space-y-1">
                  <span className="font-mono text-xs font-semibold text-[var(--app-fg)] break-all block">
                    {r.repo_full_name}
                  </span>
                  {r.pool_name && (
                    <Badge variant="neutral" className="text-[10px] px-1.5 py-0 font-mono">
                      {r.pool_name}
                    </Badge>
                  )}
                </div>
                <div className="flex items-center flex-wrap justify-end gap-1 shrink-0">
                  {r.health_score && (
                    <Badge
                      variant={healthBadgeVariant(r.health_score.grade)}
                      className="font-mono tabular-nums text-[10px] px-1.5 py-0"
                      title={formatHealthTooltip(r.health_score, t.dashboard.repoHealthPerfect)}
                    >
                      {r.health_score.grade} · {r.health_score.score}
                    </Badge>
                  )}
                  <Badge
                    variant={r.enrollment_mode === 'auto_ready' ? 'info' : 'neutral'}
                    className="text-[10px] px-1.5 py-0"
                  >
                    {r.enrollment_mode === 'auto_ready' ? t.dashboard.enrollmentAutoReady : t.dashboard.enrollmentLabel}
                  </Badge>
                  {r.paused && (
                    <Badge variant="warning" className="text-[10px] px-1.5 py-0">
                      {t.status.paused}
                    </Badge>
                  )}
                </div>
              </div>

              <div className="grid grid-cols-4 gap-1.5 rounded-lg border border-[var(--app-border)] bg-[var(--app-surface)] p-2 text-center">
                <div>
                  <div className="text-[10px] text-[var(--app-fg-faint)] truncate">{t.dashboard.repoColMerged}</div>
                  <div className="text-sm font-bold tabular-nums text-[var(--app-success)]">
                    {formatNumber(r.merged_by_queue, locale)}
                  </div>
                </div>
                <div>
                  <div className="text-[10px] text-[var(--app-fg-faint)] truncate">{t.dashboard.repoColUpdates}</div>
                  <div className="text-sm font-semibold tabular-nums text-[var(--app-chart-updates)]">
                    {formatNumber(r.branch_updates, locale)}
                  </div>
                </div>
                <div>
                  <div className="text-[10px] text-[var(--app-fg-faint)] truncate">{t.dashboard.repoColEjected}</div>
                  <div
                    className={cn(
                      'text-sm font-semibold tabular-nums',
                      r.ejected > 0 ? 'text-[var(--app-danger)]' : 'text-[var(--app-fg-muted)]',
                    )}
                  >
                    {formatNumber(r.ejected, locale)}
                  </div>
                </div>
                <div>
                  <div className="text-[10px] text-[var(--app-fg-faint)] truncate">{t.dashboard.repoColSavedCI}</div>
                  <div className="text-sm font-semibold tabular-nums text-[var(--app-warning)]">
                    {formatNumber(r.cancelled_main_ci, locale)}
                  </div>
                </div>
              </div>

              <div className="flex items-center justify-between gap-3 text-xs">
                <div className="flex items-center gap-2 flex-1 min-w-0">
                  <span className="text-[11px] text-[var(--app-fg-faint)] shrink-0">{t.dashboard.repoColPassRate}</span>
                  {passPct === null ? (
                    <span className="text-[var(--app-fg-faint)]">—</span>
                  ) : (
                    <>
                      <div className="h-1.5 flex-1 rounded-full bg-[var(--app-border)] overflow-hidden">
                        <div
                          className={cn(
                            'h-full rounded-full',
                            passPct >= 80
                              ? 'bg-[var(--app-success)]'
                              : passPct >= 50
                                ? 'bg-[var(--app-warning)]'
                                : 'bg-[var(--app-danger)]',
                          )}
                          style={{ width: `${Math.max(6, Math.min(100, passPct))}%` }}
                        />
                      </div>
                      <span className="tabular-nums font-medium text-[var(--app-fg-muted)] shrink-0">
                        {formatPercent(passPct)}
                      </span>
                    </>
                  )}
                </div>
                <span className="text-[11px] tabular-nums text-[var(--app-fg-muted)] shrink-0">
                  {t.dashboard.repoColAvgLead}:{' '}
                  <strong className="text-[var(--app-fg)]">{formatDuration(r.avg_lead_time_sec)}</strong>
                </span>
              </div>
            </button>
          )
        }}
      />
    </DomainCard>
  )
}
