import { FolderGit2, X } from 'lucide-react'
import type { RepoAnalytics } from '@/api/client'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { DomainCard } from '@/components/ui/card'
import { EmptyState, Skeleton } from '@/components/ui/controls'
import { cn, formatDuration, formatNumber, formatPercent } from '@/lib/utils'
import { getMessages } from '@/locales'
import { useUIStore } from '@/stores/uiStore'

interface RepoImpactCardProps {
  repos: RepoAnalytics[]
  selectedRepo: string
  onSelectRepo: (repo: string) => void
  isLoading: boolean
}

export function RepoImpactCard({
  repos,
  selectedRepo,
  onSelectRepo,
  isLoading,
}: RepoImpactCardProps) {
  const locale = useUIStore((s) => s.locale)
  const t = getMessages(locale)

  return (
    <DomainCard
      title={t.dashboard.repoImpactTitle}
      description={t.dashboard.repoImpactDesc}
      icon={FolderGit2}
      actions={
        selectedRepo ? (
          <Button variant="outline" size="sm" onClick={() => onSelectRepo('')}>
            <X className="h-3.5 w-3.5" />
            <span>{t.dashboard.clearRepoFilter}</span>
          </Button>
        ) : undefined
      }
      contentClassName="px-0 pb-2"
    >
      {isLoading && repos.length === 0 ? (
        <div className="px-5 pb-4 space-y-2.5">
          <Skeleton className="h-10 w-full" />
          <Skeleton className="h-10 w-full" />
          <Skeleton className="h-10 w-full" />
        </div>
      ) : repos.length === 0 ? (
        <div className="px-4 sm:px-5 pb-4">
          <EmptyState icon={FolderGit2} title={t.dashboard.repoImpactEmpty} />
        </div>
      ) : (
        <>
          {/* Mobile Compact Card List (< md, Aruhaia AppDataTable pattern) */}
          <div className="md:hidden px-4 pb-3 space-y-2.5" data-testid="repo-impact-mobile-cards">
            {repos.map((r) => {
              const isSelected = selectedRepo.toLowerCase() === r.repo_full_name.toLowerCase()
              const passPct = r.success_rate ?? null
              return (
                <button
                  key={r.repo_full_name}
                  type="button"
                  onClick={() => onSelectRepo(isSelected ? '' : r.repo_full_name)}
                  className={cn(
                    'w-full text-left rounded-xl border p-3.5 space-y-2.5 transition-colors cursor-pointer',
                    isSelected
                      ? 'border-[var(--app-primary)] bg-[var(--app-primary-soft)]/60'
                      : 'border-[var(--app-border)] bg-[var(--app-surface-muted)]/35 hover:bg-[var(--app-surface-hover)]',
                  )}
                >
                  <div className="flex items-start justify-between gap-2">
                    <span className="font-mono text-xs font-semibold text-[var(--app-fg)] break-all">
                      {r.repo_full_name}
                    </span>
                    <div className="flex items-center flex-wrap justify-end gap-1 shrink-0">
                      <Badge
                        variant={r.enrollment_mode === 'auto_ready' ? 'info' : 'neutral'}
                        className="text-[10px] px-1.5 py-0"
                      >
                        {r.enrollment_mode === 'auto_ready'
                          ? t.dashboard.enrollmentAutoReady
                          : t.dashboard.enrollmentLabel}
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
                      <div className="text-sm font-semibold tabular-nums text-[var(--app-primary-text)]">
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
                      <span className="text-[11px] text-[var(--app-fg-faint)] shrink-0">
                        {t.dashboard.repoColPassRate}
                      </span>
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
            })}
          </div>

          {/* Desktop Data Table (>= md) */}
          <div className="hidden md:block overflow-x-auto">
            <table className="w-full text-left text-sm">
            <thead className="border-y border-[var(--app-border)] bg-[var(--app-surface-muted)]/60 text-xs text-[var(--app-fg-muted)]">
              <tr>
                <th className="px-5 py-2.5 font-semibold whitespace-nowrap">{t.dashboard.repoColRepo}</th>
                <th className="px-3 py-2.5 font-semibold text-right whitespace-nowrap">{t.dashboard.repoColMerged}</th>
                <th className="px-3 py-2.5 font-semibold text-right whitespace-nowrap">{t.dashboard.repoColUpdates}</th>
                <th className="px-3 py-2.5 font-semibold text-right whitespace-nowrap">{t.dashboard.repoColEjected}</th>
                <th className="px-3 py-2.5 font-semibold text-right whitespace-nowrap">{t.dashboard.repoColSavedCI}</th>
                <th className="px-3 py-2.5 font-semibold whitespace-nowrap">{t.dashboard.repoColPassRate}</th>
                <th className="px-5 py-2.5 font-semibold text-right whitespace-nowrap">{t.dashboard.repoColAvgLead}</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-[var(--app-border)]">
              {repos.map((r) => {
                const isSelected = selectedRepo.toLowerCase() === r.repo_full_name.toLowerCase()
                const passPct = r.success_rate ?? null
                return (
                  <tr
                    key={r.repo_full_name}
                    onClick={() => onSelectRepo(isSelected ? '' : r.repo_full_name)}
                    className={cn(
                      'cursor-pointer transition-colors',
                      isSelected
                        ? 'bg-[var(--app-primary-soft)]/70'
                        : 'hover:bg-[var(--app-surface-hover)]',
                    )}
                  >
                    <td className="px-5 py-3">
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
                            {r.enrollment_mode === 'auto_ready'
                              ? t.dashboard.enrollmentAutoReady
                              : t.dashboard.enrollmentLabel}
                          </Badge>
                          {r.paused && (
                            <Badge variant="warning" className="text-[10px] px-1.5 py-0">
                              {t.status.paused}
                            </Badge>
                          )}
                        </div>
                      </div>
                    </td>
                    <td className="px-3 py-3 text-right font-semibold tabular-nums whitespace-nowrap text-[var(--app-success)]">
                      {formatNumber(r.merged_by_queue, locale)}
                    </td>
                    <td className="px-3 py-3 text-right tabular-nums whitespace-nowrap text-[var(--app-primary-text)]">
                      {formatNumber(r.branch_updates, locale)}
                    </td>
                    <td
                      className={cn(
                        'px-3 py-3 text-right tabular-nums whitespace-nowrap',
                        r.ejected > 0 ? 'text-[var(--app-danger)] font-medium' : 'text-[var(--app-fg-muted)]',
                      )}
                    >
                      {formatNumber(r.ejected, locale)}
                    </td>
                    <td className="px-3 py-3 text-right tabular-nums whitespace-nowrap text-[var(--app-warning)]">
                      {formatNumber(r.cancelled_main_ci, locale)}
                    </td>
                    <td className="px-3 py-3 min-w-[116px] whitespace-nowrap">
                      {passPct === null ? (
                        <span className="text-xs text-[var(--app-fg-faint)]">—</span>
                      ) : (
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
                      )}
                    </td>
                    <td className="px-5 py-3 text-right text-xs tabular-nums whitespace-nowrap text-[var(--app-fg-muted)]">
                      {formatDuration(r.avg_lead_time_sec)}
                    </td>
                  </tr>
                )
              })}
            </tbody>
          </table>
          </div>
        </>
      )}
    </DomainCard>
  )
}
