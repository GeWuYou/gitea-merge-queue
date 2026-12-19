import type { ReactNode } from 'react'
import { Search, X } from 'lucide-react'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/controls'
import { cn } from '@/lib/utils'
import { getMessages } from '@/locales'
import { useUIStore } from '@/stores/uiStore'
import { AppAppliedFilters, type AppliedFilterChip } from './AppAppliedFilters'

export interface QuickFilterOption {
  id: string
  label: string
}

export interface AppListFilterToolbarProps {
  searchValue?: string
  onSearchChange?: (value: string) => void
  searchPlaceholder?: string
  searchAriaLabel?: string
  /** Inline filter controls (e.g. AppSelect, numeric filter input). */
  filters?: ReactNode
  /** Segmented quick-filter chips (e.g. status buckets with counts). */
  quickFilters?: readonly QuickFilterOption[]
  activeQuickFilter?: string
  onQuickFilterChange?: (id: string) => void
  quickFilterAriaLabel?: string
  /** Optional filtered / total count badge. */
  countBadge?: string
  /** Optional column settings popover or trailing actions. */
  trailing?: ReactNode
  /** Active applied filter chips shown below the primary bar. */
  appliedFilters?: readonly AppliedFilterChip[]
  onResetAll?: () => void
  className?: string
}

export function AppListFilterToolbar({
  searchValue,
  onSearchChange,
  searchPlaceholder,
  searchAriaLabel,
  filters,
  quickFilters,
  activeQuickFilter,
  onQuickFilterChange,
  quickFilterAriaLabel,
  countBadge,
  trailing,
  appliedFilters = [],
  onResetAll,
  className,
}: AppListFilterToolbarProps) {
  const locale = useUIStore((s) => s.locale)
  const t = getMessages(locale).dataTable

  const hasSearch = typeof onSearchChange === 'function'

  return (
    <div
      className={cn(
        'px-4 sm:px-5 py-3.5 sm:py-4 border-b border-[var(--app-border)] flex flex-col gap-3',
        className,
      )}
    >
      <div className="flex flex-col lg:flex-row lg:items-center gap-2.5 sm:gap-3 min-w-0">
        <div className="flex flex-col sm:flex-row sm:items-center gap-2.5 sm:gap-3 flex-1 min-w-0">
          {hasSearch && (
            <div className="relative w-full sm:w-72 lg:w-80 min-w-0">
              <Search className="h-4 w-4 text-[var(--app-fg-faint)] absolute left-3 top-2.5 pointer-events-none" />
              <Input
                value={searchValue ?? ''}
                onChange={(e) => onSearchChange(e.target.value)}
                placeholder={searchPlaceholder ?? t.searchPlaceholder}
                aria-label={searchAriaLabel ?? searchPlaceholder ?? t.searchPlaceholder}
                className={cn('pl-9', searchValue && 'pr-8')}
              />
              {searchValue && (
                <button
                  type="button"
                  onClick={() => onSearchChange('')}
                  aria-label={t.resetFilters}
                  className="absolute right-2.5 top-2.5 inline-flex h-4 w-4 items-center justify-center rounded text-[var(--app-fg-faint)] hover:text-[var(--app-fg)] cursor-pointer"
                >
                  <X className="h-3.5 w-3.5" />
                </button>
              )}
            </div>
          )}
          {filters && (
            <div className="flex flex-col sm:flex-row sm:flex-wrap sm:items-center gap-2.5 min-w-0">
              {filters}
            </div>
          )}
        </div>

        {(countBadge || trailing || (appliedFilters.length > 0 && onResetAll)) && (
          <div className="flex items-center justify-between lg:justify-end gap-2 shrink-0">
            {countBadge && (
              <Badge variant="neutral" className="shrink-0 tabular-nums">
                {countBadge}
              </Badge>
            )}
            <div className="flex items-center gap-2">
              {appliedFilters.length > 0 && onResetAll && (
                <Button
                  type="button"
                  variant="ghost"
                  size="sm"
                  className="lg:hidden"
                  onClick={onResetAll}
                >
                  <X className="h-3.5 w-3.5" />
                  <span>{t.resetFilters}</span>
                </Button>
              )}
              {trailing}
            </div>
          </div>
        )}
      </div>

      {quickFilters && quickFilters.length > 0 && onQuickFilterChange && (
        <div
          role="group"
          aria-label={quickFilterAriaLabel}
          className="flex flex-wrap items-center gap-1.5"
        >
          {quickFilters.map((chip) => {
            const active = activeQuickFilter === chip.id
            return (
              <button
                key={chip.id}
                type="button"
                aria-pressed={active}
                onClick={() => onQuickFilterChange(chip.id)}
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
      )}

      <AppAppliedFilters filters={appliedFilters} onResetAll={onResetAll} />
    </div>
  )
}
