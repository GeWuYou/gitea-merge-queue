import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import { AppPagination, buildPaginationTokens } from './AppPagination'
import { useUIStore } from '@/stores/uiStore'

describe('AppPagination', () => {
  beforeEach(() => {
    useUIStore.getState().setLocale('en')
  })

  afterEach(() => {
    cleanup()
  })

  it('computes smart ellipsis page tokens accurately', () => {
    expect(buildPaginationTokens(1, 5)).toEqual([1, 2, 3, 4, 5])
    expect(buildPaginationTokens(1, 10)).toEqual([1, 2, 'ellipsis-right', 10])
    expect(buildPaginationTokens(5, 10)).toEqual([1, 'ellipsis-left', 4, 5, 6, 'ellipsis-right', 10])
    expect(buildPaginationTokens(9, 10)).toEqual([1, 'ellipsis-left', 8, 9, 10])
  })

  it('returns null when total is 0 unless showEmpty is true', () => {
    const { container, rerender } = render(<AppPagination page={1} pageSize={20} total={0} onPageChange={vi.fn()} />)
    expect(container.firstChild).toBeNull()

    rerender(<AppPagination page={1} pageSize={20} total={0} showEmpty onPageChange={vi.fn()} />)
    expect(screen.getByTestId('pagination-summary')).toHaveTextContent('0 total')
    expect(screen.queryByRole('status')).toBeNull()
  })

  it('supports page clicks, prev/next buttons, and clamped quick jump on Enter', () => {
    const onPageChange = vi.fn()
    render(<AppPagination page={5} pageSize={10} total={120} onPageChange={onPageChange} onPageSizeChange={vi.fn()} />)

    expect(screen.getByTestId('pagination-summary')).toHaveTextContent('120 total')
    expect(screen.getByRole('button', { name: 'Page 5' })).toHaveAttribute('aria-current', 'page')

    // Click page 6
    fireEvent.click(screen.getByRole('button', { name: 'Page 6' }))
    expect(onPageChange).toHaveBeenCalledWith(6)

    // Quick jump clamps > totalPages (12) down to 12
    const jumpInput = screen.getByRole('textbox', { name: 'Jump to page number' })
    fireEvent.change(jumpInput, { target: { value: '99' } })
    fireEvent.keyDown(jumpInput, { key: 'Enter' })
    expect(onPageChange).toHaveBeenCalledWith(12)

    // Quick jump clamps 0 up to 1
    fireEvent.change(jumpInput, { target: { value: '0' } })
    fireEvent.keyDown(jumpInput, { key: 'Enter' })
    expect(onPageChange).toHaveBeenCalledWith(1)
  })
})
