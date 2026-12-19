import { afterEach, beforeEach, describe, expect, it } from 'vitest'
import { act, renderHook } from '@testing-library/react'
import { useTableColumnSettings, type DataTableColumn } from './useTableColumnSettings'

interface DemoRow {
  id: string
  name: string
  pool: string
  approvals: number
  note: string
}

const COLUMNS: DataTableColumn<DemoRow>[] = [
  { key: 'name', label: 'Name', render: (r) => r.name },
  { key: 'pool', label: 'Pool', render: (r) => r.pool },
  { key: 'approvals', label: 'Approvals', defaultHidden: true, render: (r) => r.approvals },
  { key: 'note', label: 'Note', render: (r) => r.note },
  { key: 'actions', label: 'Actions', render: () => null },
]

describe('useTableColumnSettings', () => {
  beforeEach(() => {
    window.localStorage.clear()
  })

  afterEach(() => {
    window.localStorage.clear()
  })

  it('pins first and actions columns, honors defaultHidden, and persists visibility & order', () => {
    const { result, unmount } = renderHook(() => useTableColumnSettings('demo-table', COLUMNS))

    expect(result.current.visibleColumns.map((c) => c.key)).toEqual(['name', 'pool', 'note', 'actions'])
    expect(result.current.changed).toBe(false)

    // Pinned columns cannot be hidden or moved
    const nameItem = result.current.settingsItems.find((i) => i.key === 'name')
    const actionsItem = result.current.settingsItems.find((i) => i.key === 'actions')
    expect(nameItem?.pinned).toBe(true)
    expect(actionsItem?.pinned).toBe(true)

    act(() => {
      result.current.setVisible('name', false)
      result.current.setVisible('actions', false)
      result.current.move('name', 1)
    })
    expect(result.current.visibleColumns.map((c) => c.key)).toEqual(['name', 'pool', 'note', 'actions'])
    expect(result.current.changed).toBe(false)

    // Show hidden column and reorder movable columns
    act(() => {
      result.current.setVisible('approvals', true)
      result.current.move('note', -1)
    })
    expect(result.current.visibleColumns.map((c) => c.key)).toEqual([
      'name',
      'pool',
      'note',
      'approvals',
      'actions',
    ])
    expect(result.current.changed).toBe(true)

    unmount()

    // Reloading restores persisted visibility & order
    const reloaded = renderHook(() => useTableColumnSettings('demo-table', COLUMNS))
    expect(reloaded.result.current.visibleColumns.map((c) => c.key)).toEqual([
      'name',
      'pool',
      'note',
      'approvals',
      'actions',
    ])
    expect(reloaded.result.current.changed).toBe(true)

    // Reset restores defaults and clears localStorage
    act(() => {
      reloaded.result.current.reset()
    })
    expect(reloaded.result.current.visibleColumns.map((c) => c.key)).toEqual([
      'name',
      'pool',
      'note',
      'actions',
    ])
    expect(reloaded.result.current.changed).toBe(false)
    reloaded.unmount()
  })
})
