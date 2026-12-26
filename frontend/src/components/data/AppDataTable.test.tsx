import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import { useUIStore } from '@/stores/uiStore'
import { AppDataTable } from './AppDataTable'
import type { DataTableColumn } from './useTableColumnSettings'

interface Item {
  id: number
  name: string
}

const ITEMS: Item[] = Array.from({ length: 15 }, (_, idx) => ({
  id: idx + 1,
  name: `repo-${idx + 1}`,
}))

const COLUMNS: DataTableColumn<Item>[] = [{ key: 'name', label: 'Name', render: (r) => r.name }]

describe('AppDataTable', () => {
  beforeEach(() => {
    useUIStore.getState().setLocale('en')
  })

  afterEach(() => {
    cleanup()
  })

  it('slices rows in client pagination mode and renders responsive mobile card container', () => {
    const onPageChange = vi.fn()
    render(
      <AppDataTable
        columns={COLUMNS}
        rows={ITEMS}
        rowKey={(r) => r.id}
        mobileCardsTestId="demo-mobile-cards"
        renderMobileCard={(r) => <span>card-{r.name}</span>}
        pagination={{
          mode: 'client',
          page: 2,
          pageSize: 10,
          onPageChange,
        }}
      />,
    )

    expect(screen.getByTestId('demo-mobile-cards')).toBeInTheDocument()
    expect(screen.getByText('repo-11')).toBeInTheDocument()
    expect(screen.queryByText('repo-1')).not.toBeInTheDocument()
    expect(screen.getByTestId('pagination-summary')).toHaveTextContent('15')

    fireEvent.click(screen.getByRole('button', { name: 'Page 1' }))
    expect(onPageChange).toHaveBeenCalledWith(1)
  })

  it('renders error state with retry action', () => {
    const onRetry = vi.fn()
    render(
      <AppDataTable
        columns={COLUMNS}
        rows={[]}
        rowKey={(r) => r.id}
        mobileCardsTestId="err-mobile-cards"
        renderMobileCard={() => null}
        error="Network timeout"
        onRetry={onRetry}
      />,
    )

    expect(screen.getByRole('alert')).toHaveTextContent('Network timeout')
    fireEvent.click(screen.getByRole('button', { name: 'Retry' }))
    expect(onRetry).toHaveBeenCalledTimes(1)
  })
})
