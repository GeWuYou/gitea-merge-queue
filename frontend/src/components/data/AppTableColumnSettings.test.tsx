import { afterEach, beforeEach, describe, expect, it } from 'vitest'
import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import { TooltipProvider } from '@/components/ui/controls'
import { useUIStore } from '@/stores/uiStore'
import { AppTableColumnSettings } from './AppTableColumnSettings'
import { useTableColumnSettings, type DataTableColumn } from './useTableColumnSettings'

interface Row {
  id: string
  repo: string
  pool: string
  note: string
}

const COLS: DataTableColumn<Row>[] = [
  { key: 'repo', label: 'Repository', render: (r) => r.repo },
  { key: 'pool', label: 'Pool', render: (r) => r.pool },
  { key: 'note', label: 'Note', defaultHidden: true, render: (r) => r.note },
  { key: 'actions', label: 'Actions', render: () => null },
]

function Harness() {
  const controller = useTableColumnSettings('test-popover', COLS)
  return (
    <TooltipProvider>
      <div data-testid="visible-keys">{controller.visibleColumns.map((c) => c.key).join(',')}</div>
      <AppTableColumnSettings controller={controller} />
    </TooltipProvider>
  )
}

describe('AppTableColumnSettings', () => {
  beforeEach(() => {
    window.localStorage.clear()
    useUIStore.getState().setLocale('en')
  })

  afterEach(() => {
    cleanup()
    window.localStorage.clear()
  })

  it('toggles visibility, reorders columns, and resets via popover controls', () => {
    render(<Harness />)
    expect(screen.getByTestId('visible-keys').textContent).toBe('repo,pool,actions')

    fireEvent.click(screen.getByRole('button', { name: 'Columns' }))
    const noteCheckbox = screen.getByRole('checkbox', { name: 'Note' })
    expect(noteCheckbox).toHaveAttribute('aria-checked', 'false')

    fireEvent.click(noteCheckbox)
    expect(screen.getByTestId('visible-keys').textContent).toBe('repo,pool,note,actions')

    fireEvent.click(screen.getByRole('button', { name: 'Move Note up' }))
    expect(screen.getByTestId('visible-keys').textContent).toBe('repo,note,pool,actions')

    fireEvent.click(screen.getByRole('button', { name: 'Reset' }))
    expect(screen.getByTestId('visible-keys').textContent).toBe('repo,pool,actions')
  })
})
