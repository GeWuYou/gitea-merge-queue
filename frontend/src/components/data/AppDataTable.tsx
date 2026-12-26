import { useMemo, type ReactNode } from 'react'
import { AlertTriangle, RotateCw } from 'lucide-react'
import { AppPagination } from '@/components/ui/AppPagination'
import { Button } from '@/components/ui/button'
import { AppScrollArea, Skeleton } from '@/components/ui/controls'
import { cn } from '@/lib/utils'
import { getMessages } from '@/locales'
import { useUIStore } from '@/stores/uiStore'
import type { DataTableColumn, TableColumnSettingsController } from './useTableColumnSettings'

interface AppDataTablePagination {
  mode: 'client' | 'server'
  page: number
  pageSize: number
  /** Required when mode === 'server'; ignored in client mode (derived from rows.length). */
  total?: number
  pageSizes?: readonly number[]
  disabled?: boolean
  showEmpty?: boolean
  onPageChange: (page: number) => void
  onPageSizeChange?: (pageSize: number) => void
}

export interface AppDataTableProps<T> {
  columns: readonly DataTableColumn<T>[]
  /** Optional column settings controller; when passed, overrides raw columns with visibleColumns. */
  columnSettings?: TableColumnSettingsController<T>
  rows: readonly T[]
  rowKey: (row: T) => string | number
  renderMobileCard: (row: T) => ReactNode
  mobileCardsTestId: string
  /** Viewport breakpoint switching from mobile cards to desktop table. Defaults to 'lg'. */
  responsiveBreakpoint?: 'md' | 'lg'
  mobileGridClassName?: string
  loading?: boolean
  loadingRows?: number
  error?: string | ReactNode
  onRetry?: () => void
  empty?: ReactNode
  onRowClick?: (row: T) => void
  isRowSelected?: (row: T) => boolean
  pagination?: AppDataTablePagination
  tableClassName?: string
}

export function AppDataTable<T>({
  columns,
  columnSettings,
  rows,
  rowKey,
  renderMobileCard,
  mobileCardsTestId,
  responsiveBreakpoint = 'lg',
  mobileGridClassName,
  loading = false,
  loadingRows = 3,
  error,
  onRetry,
  empty,
  onRowClick,
  isRowSelected,
  pagination,
  tableClassName,
}: AppDataTableProps<T>) {
  const locale = useUIStore((s) => s.locale)
  const t = getMessages(locale).dataTable

  const activeColumns = columnSettings ? columnSettings.visibleColumns : columns

  const totalCount = useMemo(() => {
    if (!pagination) return rows.length
    if (pagination.mode === 'server') return pagination.total ?? rows.length
    return rows.length
  }, [pagination, rows.length])

  const effectivePage = useMemo(() => {
    if (!pagination) return 1
    const safeSize = Math.max(1, pagination.pageSize)
    const totalPages = Math.max(1, Math.ceil(totalCount / safeSize))
    return Math.min(Math.max(1, pagination.page), totalPages)
  }, [pagination, totalCount])

  const displayedRows = useMemo(() => {
    if (!pagination || pagination.mode === 'server') return rows
    const start = (effectivePage - 1) * pagination.pageSize
    return rows.slice(start, start + pagination.pageSize)
  }, [effectivePage, pagination, rows])

  const mobileVisibilityClass = responsiveBreakpoint === 'md' ? 'md:hidden' : 'lg:hidden'
  const desktopVisibilityClass = responsiveBreakpoint === 'md' ? 'hidden md:block' : 'hidden lg:block'

  const alignClass = (align?: 'left' | 'right' | 'center') =>
    align === 'right' ? 'text-right' : align === 'center' ? 'text-center' : 'text-left'

  return (
    <>
      {loading ? (
        <div className="p-4 sm:p-5 space-y-3 min-h-[var(--app-list-status-min-h)]">
          {Array.from({ length: loadingRows }).map((_, idx) => (
            <Skeleton key={idx} className="h-11 w-full" />
          ))}
        </div>
      ) : error ? (
        <div
          role="alert"
          className="p-6 min-h-[var(--app-list-status-min-h)] flex flex-col items-center justify-center text-center gap-3"
        >
          <span className="inline-flex h-10 w-10 items-center justify-center rounded-xl border border-[var(--app-danger-border)] bg-[var(--app-danger-soft)] text-[var(--app-danger)]">
            <AlertTriangle className="h-5 w-5" />
          </span>
          <div className="text-sm text-[var(--app-fg)]">
            {typeof error === 'string' ? error || t.errorTitle : error}
          </div>
          {onRetry && (
            <Button type="button" variant="outline" size="sm" onClick={onRetry}>
              <RotateCw className="h-3.5 w-3.5" />
              <span>{t.retry}</span>
            </Button>
          )}
        </div>
      ) : displayedRows.length === 0 ? (
        <div className="p-5 sm:p-6 min-h-[var(--app-list-status-min-h)] flex items-center justify-center">
          <div className="w-full">{empty}</div>
        </div>
      ) : (
        <>
          <div
            className={cn(mobileVisibilityClass, mobileGridClassName ?? 'p-3.5 grid grid-cols-1 md:grid-cols-2 gap-3')}
            data-testid={mobileCardsTestId}
          >
            {displayedRows.map((row) => (
              <div key={rowKey(row)}>{renderMobileCard(row)}</div>
            ))}
          </div>

          <AppScrollArea
            orientation="horizontal"
            viewportTabIndex={0}
            className={cn(desktopVisibilityClass, 'w-full')}
            viewportClassName="focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--app-ring)]"
          >
            <table className={cn('w-full text-left text-sm', tableClassName)}>
              <thead className="border-b border-[var(--app-border)] bg-[var(--app-surface-muted)]/60 text-xs text-[var(--app-fg-muted)]">
                <tr>
                  {activeColumns.map((col, idx) => (
                    <th
                      key={col.key}
                      className={cn(
                        'py-3 font-semibold whitespace-nowrap',
                        idx === 0 ? 'pl-5 pr-4' : idx === activeColumns.length - 1 ? 'pl-4 pr-5' : 'px-4',
                        alignClass(col.align),
                        col.headerClassName,
                      )}
                    >
                      {col.label}
                    </th>
                  ))}
                </tr>
              </thead>
              <tbody className="divide-y divide-[var(--app-border)]">
                {displayedRows.map((row) => {
                  const selected = isRowSelected ? isRowSelected(row) : false
                  return (
                    <tr
                      key={rowKey(row)}
                      role="row"
                      tabIndex={onRowClick ? 0 : undefined}
                      onClick={onRowClick ? () => onRowClick(row) : undefined}
                      onKeyDown={
                        onRowClick
                          ? (e) => {
                              if (e.target === e.currentTarget && (e.key === 'Enter' || e.key === ' ')) {
                                e.preventDefault()
                                onRowClick(row)
                              }
                            }
                          : undefined
                      }
                      className={cn(
                        'transition-colors',
                        onRowClick &&
                          'cursor-pointer focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-[var(--app-ring)]',
                        selected ? 'bg-[var(--app-primary-soft)]/70' : 'hover:bg-[var(--app-surface-hover)]',
                      )}
                    >
                      {activeColumns.map((col, idx) => (
                        <td
                          key={col.key}
                          className={cn(
                            'py-3.5',
                            idx === 0 ? 'pl-5 pr-4' : idx === activeColumns.length - 1 ? 'pl-4 pr-5' : 'px-4',
                            alignClass(col.align),
                            col.cellClassName,
                          )}
                        >
                          {col.render(row)}
                        </td>
                      ))}
                    </tr>
                  )
                })}
              </tbody>
            </table>
          </AppScrollArea>
        </>
      )}

      {pagination && !loading && !error && (
        <AppPagination
          page={effectivePage}
          pageSize={pagination.pageSize}
          total={totalCount}
          pageSizes={pagination.pageSizes}
          disabled={pagination.disabled}
          showEmpty={pagination.showEmpty}
          onPageChange={pagination.onPageChange}
          onPageSizeChange={pagination.onPageSizeChange}
        />
      )}
    </>
  )
}
