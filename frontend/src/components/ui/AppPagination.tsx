import { useEffect, useState, type KeyboardEvent } from 'react'
import { ChevronLeft, ChevronRight } from 'lucide-react'
import { Button } from './button'
import { AppSelect, Input } from './controls'
import { cn, formatNumber } from '@/lib/utils'
import { getMessages } from '@/locales'
import { useUIStore } from '@/stores/uiStore'

export interface AppPaginationProps {
  page: number
  pageSize: number
  total: number
  onPageChange: (page: number) => void
  /** Called when page size changes; callers own resetting page to 1 atomically. */
  onPageSizeChange?: (pageSize: number) => void
  pageSizes?: readonly number[]
  disabled?: boolean
  showEmpty?: boolean
  className?: string
}

type PageToken = number | 'ellipsis-left' | 'ellipsis-right'

export function buildPaginationTokens(currentPage: number, totalPages: number): PageToken[] {
  if (totalPages <= 7) {
    return Array.from({ length: totalPages }, (_, i) => i + 1)
  }

  const tokens: PageToken[] = [1]
  const start = Math.max(2, currentPage - 1)
  const end = Math.min(totalPages - 1, currentPage + 1)

  if (start > 2) {
    tokens.push(start === 3 ? 2 : 'ellipsis-left')
  }
  for (let p = start; p <= end; p += 1) {
    tokens.push(p)
  }
  if (end < totalPages - 1) {
    tokens.push(end === totalPages - 2 ? totalPages - 1 : 'ellipsis-right')
  }
  tokens.push(totalPages)

  return tokens
}

export function AppPagination({
  page,
  pageSize,
  total,
  onPageChange,
  onPageSizeChange,
  pageSizes = [10, 20, 50],
  disabled = false,
  showEmpty = false,
  className,
}: AppPaginationProps) {
  const locale = useUIStore((s) => s.locale)
  const t = getMessages(locale)
  const [jumpValue, setJumpValue] = useState('')

  const safePageSize = Math.max(1, pageSize)
  const totalPages = Math.max(1, Math.ceil(total / safePageSize))
  const currentPage = Math.min(Math.max(1, page), totalPages)
  const tokens = buildPaginationTokens(currentPage, totalPages)

  useEffect(() => {
    setJumpValue('')
  }, [currentPage])

  if (!showEmpty && total === 0) return null

  const pageSizeOptions = pageSizes.map((size) => ({
    value: String(size),
    label: t.pagination.perPage.replace('{size}', String(size)),
  }))

  function handlePageSizeChange(raw: string) {
    const nextSize = Number.parseInt(raw, 10)
    if (!Number.isFinite(nextSize) || nextSize <= 0 || nextSize === safePageSize) return
    onPageSizeChange?.(nextSize)
  }

  function handleJumpKeyDown(e: KeyboardEvent<HTMLInputElement>) {
    if (e.key !== 'Enter') return
    e.preventDefault()
    const parsed = Number.parseInt(jumpValue.trim(), 10)
    if (!Number.isFinite(parsed)) {
      setJumpValue('')
      return
    }
    const clamped = Math.min(Math.max(1, parsed), totalPages)
    setJumpValue('')
    if (clamped !== currentPage) {
      onPageChange(clamped)
    }
  }

  return (
    <nav
      aria-label={t.pagination.navLabel}
      className={cn(
        'px-4 sm:px-5 py-3 border-t border-[var(--app-border)] flex flex-wrap items-center justify-between gap-2.5 text-xs text-[var(--app-fg-muted)] min-w-0',
        className,
      )}
    >
      <div
        data-testid="pagination-summary"
        className="tabular-nums font-medium text-[var(--app-fg-muted)] whitespace-nowrap"
      >
        {t.pagination.total.replace('{total}', formatNumber(total, locale))}
      </div>

      {onPageSizeChange && pageSizes.length > 0 && (
        <div className="sm:ml-auto shrink-0">
          <AppSelect
            layout="inline"
            value={String(safePageSize)}
            onValueChange={handlePageSizeChange}
            options={pageSizeOptions}
            disabled={disabled}
            ariaLabel={t.pagination.pageSizeLabel}
            className="h-9 text-xs"
          />
        </div>
      )}

      {/* Row 2 on Mobile (< sm): prev + current / total + next */}
      <div className="flex sm:hidden w-full items-center justify-between gap-2 pt-0.5">
        <Button
          type="button"
          variant="outline"
          size="icon"
          className="h-10 w-10"
          disabled={disabled || currentPage <= 1}
          aria-label={t.pagination.prev}
          onClick={() => onPageChange(Math.max(1, currentPage - 1))}
        >
          <ChevronLeft className="h-4 w-4" />
        </Button>
        <span className="px-2 text-xs font-medium tabular-nums text-[var(--app-fg)] whitespace-nowrap">
          {currentPage} / {totalPages}
        </span>
        <Button
          type="button"
          variant="outline"
          size="icon"
          className="h-10 w-10"
          disabled={disabled || currentPage >= totalPages}
          aria-label={t.pagination.next}
          onClick={() => onPageChange(Math.min(totalPages, currentPage + 1))}
        >
          <ChevronRight className="h-4 w-4" />
        </Button>
      </div>

      {/* Desktop Controls (>= sm): page buttons + optional quick jump */}
      <div
        className={cn(
          'hidden sm:inline-flex items-center gap-2',
          !(onPageSizeChange && pageSizes.length > 0) && 'sm:ml-auto',
        )}
      >
        <div className="inline-flex items-center gap-1">
          <Button
            type="button"
            variant="outline"
            size="icon"
            className="h-9 w-9"
            disabled={disabled || currentPage <= 1}
            aria-label={t.pagination.prev}
            onClick={() => onPageChange(Math.max(1, currentPage - 1))}
          >
            <ChevronLeft className="h-4 w-4" />
          </Button>

          {tokens.map((token) =>
            typeof token === 'number' ? (
              <Button
                key={token}
                type="button"
                variant={token === currentPage ? 'default' : 'outline'}
                size="sm"
                className="h-9 min-w-9 px-2.5 tabular-nums"
                disabled={disabled}
                aria-current={token === currentPage ? 'page' : undefined}
                aria-label={t.pagination.pageLabel.replace('{page}', String(token))}
                onClick={() => {
                  if (token !== currentPage) onPageChange(token)
                }}
              >
                {token}
              </Button>
            ) : (
              <span
                key={token}
                aria-hidden="true"
                className="inline-flex h-9 w-7 items-center justify-center text-[var(--app-fg-faint)] select-none"
              >
                …
              </span>
            ),
          )}

          <Button
            type="button"
            variant="outline"
            size="icon"
            className="h-9 w-9"
            disabled={disabled || currentPage >= totalPages}
            aria-label={t.pagination.next}
            onClick={() => onPageChange(Math.min(totalPages, currentPage + 1))}
          >
            <ChevronRight className="h-4 w-4" />
          </Button>
        </div>

        {totalPages > 1 && (
          <div className="hidden md:inline-flex items-center gap-1.5">
            <span className="whitespace-nowrap">{t.pagination.jumpTo}</span>
            <Input
              type="text"
              inputMode="numeric"
              value={jumpValue}
              onChange={(e) => setJumpValue(e.target.value.replace(/[^0-9]/g, ''))}
              onBlur={() => setJumpValue('')}
              onKeyDown={handleJumpKeyDown}
              placeholder={String(currentPage)}
              disabled={disabled}
              aria-label={t.pagination.jumpInputLabel}
              className="h-9 w-14 px-2 text-center text-xs tabular-nums"
            />
          </div>
        )}
      </div>
    </nav>
  )
}
