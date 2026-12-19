import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import { useUIStore } from '@/stores/uiStore'
import { AppListFilterToolbar } from './AppListFilterToolbar'

describe('AppListFilterToolbar', () => {
  beforeEach(() => {
    useUIStore.getState().setLocale('en')
  })

  afterEach(() => {
    cleanup()
  })

  it('handles search input, quick filter selection, and removable applied filter chips', () => {
    const onSearch = vi.fn()
    const onQuick = vi.fn()
    const onRemovePool = vi.fn()
    const onResetAll = vi.fn()

    render(
      <AppListFilterToolbar
        searchValue="acme"
        onSearchChange={onSearch}
        searchPlaceholder="Search repos..."
        quickFilters={[
          { id: 'all', label: 'All (3)' },
          { id: 'managed', label: 'Managed (2)' },
        ]}
        activeQuickFilter="all"
        onQuickFilterChange={onQuick}
        quickFilterAriaLabel="Status filters"
        countBadge="2 / 3"
        appliedFilters={[
          { key: 'pool', label: 'Pool', value: 'default', onRemove: onRemovePool },
        ]}
        onResetAll={onResetAll}
      />,
    )

    fireEvent.change(screen.getByPlaceholderText('Search repos...'), { target: { value: 'web' } })
    expect(onSearch).toHaveBeenCalledWith('web')

    fireEvent.click(screen.getByRole('button', { name: 'Managed (2)' }))
    expect(onQuick).toHaveBeenCalledWith('managed')

    fireEvent.click(screen.getByRole('button', { name: 'Reset filters: Pool' }))
    expect(onRemovePool).toHaveBeenCalledTimes(1)

    expect(screen.getByText('2 / 3')).toBeInTheDocument()
  })
})
