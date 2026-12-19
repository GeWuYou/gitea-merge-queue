import { useCallback, useEffect, useMemo, useState, type ReactNode } from 'react'

export interface DataTableColumn<T> {
  key: string
  label: string
  /** Pinned or required columns cannot be hidden or reordered. */
  required?: boolean
  pinned?: boolean
  /** Hidden by default until toggled on in column settings. */
  defaultHidden?: boolean
  align?: 'left' | 'right' | 'center'
  headerClassName?: string
  cellClassName?: string
  render: (row: T) => ReactNode
}

export interface TableColumnSettingItem {
  key: string
  label: string
  visible: boolean
  pinned: boolean
  canMoveUp: boolean
  canMoveDown: boolean
}

export interface TableColumnSettingsController<T> {
  tableId: string
  settingsItems: TableColumnSettingItem[]
  visibleColumns: DataTableColumn<T>[]
  setVisible: (key: string, visible: boolean) => void
  move: (key: string, delta: -1 | 1) => void
  reset: () => void
  changed: boolean
}

interface StoredColumnState {
  visibleKeys: string[]
  order: string[]
}

const STORAGE_PREFIX = 'mergerail.table-columns.v1.'

function isPinnedColumn<T>(col: DataTableColumn<T>, index: number): boolean {
  return index === 0 || col.key === 'actions' || Boolean(col.required || col.pinned)
}

function buildDefaultState<T>(columns: readonly DataTableColumn<T>[]): StoredColumnState {
  const order = columns.map((c) => c.key)
  const visibleKeys = columns
    .filter((c, i) => isPinnedColumn(c, i) || !c.defaultHidden)
    .map((c) => c.key)
  return { visibleKeys, order }
}

function reconcileState<T>(
  columns: readonly DataTableColumn<T>[],
  raw: Partial<StoredColumnState> | null,
): StoredColumnState {
  const defaults = buildDefaultState(columns)
  if (!raw || !Array.isArray(raw.order) || !Array.isArray(raw.visibleKeys)) {
    return defaults
  }

  const colMap = new Map<string, { col: DataTableColumn<T>; idx: number; pinned: boolean }>()
  columns.forEach((col, idx) => {
    colMap.set(col.key, { col, idx, pinned: isPinnedColumn(col, idx) })
  })

  // Keep leading pinned columns at the start, trailing pinned columns (e.g. actions) at the end,
  // and reorder only movable columns in between.
  const leadingPinned: string[] = []
  const trailingPinned: string[] = []
  const movableKeys: string[] = []

  columns.forEach((col, idx) => {
    const pinned = isPinnedColumn(col, idx)
    if (!pinned) {
      movableKeys.push(col.key)
    } else if (col.key === 'actions' || idx === columns.length - 1) {
      trailingPinned.push(col.key)
    } else {
      leadingPinned.push(col.key)
    }
  })

  const movableSet = new Set(movableKeys)
  const savedMovable = raw.order.filter((k) => typeof k === 'string' && movableSet.has(k))
  const missingMovable = movableKeys.filter((k) => !savedMovable.includes(k))
  const order = [...leadingPinned, ...savedMovable, ...missingMovable, ...trailingPinned]

  const savedVisibleSet = new Set(raw.visibleKeys.filter((k) => typeof k === 'string' && colMap.has(k)))
  const savedOrderSet = new Set(raw.order.filter((k) => typeof k === 'string'))

  const visibleKeys: string[] = []
  for (const key of order) {
    const entry = colMap.get(key)
    if (!entry) continue
    if (entry.pinned) {
      visibleKeys.push(key)
    } else if (savedOrderSet.has(key)) {
      if (savedVisibleSet.has(key)) visibleKeys.push(key)
    } else if (!entry.col.defaultHidden) {
      visibleKeys.push(key)
    }
  }

  return { visibleKeys, order }
}

function readStoredState<T>(tableId: string, columns: readonly DataTableColumn<T>[]): StoredColumnState {
  if (typeof window === 'undefined') return buildDefaultState(columns)
  try {
    const text = window.localStorage.getItem(`${STORAGE_PREFIX}${tableId}`)
    if (!text) return buildDefaultState(columns)
    const parsed = JSON.parse(text) as Partial<StoredColumnState>
    return reconcileState(columns, parsed)
  } catch {
    return buildDefaultState(columns)
  }
}

function writeStoredState(tableId: string, state: StoredColumnState): void {
  if (typeof window === 'undefined') return
  try {
    window.localStorage.setItem(`${STORAGE_PREFIX}${tableId}`, JSON.stringify(state))
  } catch {
    // Ignore storage quota or private-mode errors.
  }
}

function removeStoredState(tableId: string): void {
  if (typeof window === 'undefined') return
  try {
    window.localStorage.removeItem(`${STORAGE_PREFIX}${tableId}`)
  } catch {
    // Ignore storage errors.
  }
}

export function useTableColumnSettings<T>(
  tableId: string,
  columns: readonly DataTableColumn<T>[],
): TableColumnSettingsController<T> {
  const columnSchemaKey = useMemo(
    () => columns.map((c) => `${c.key}:${c.defaultHidden ? '0' : '1'}:${c.required || c.pinned ? 'p' : 'm'}`).join('|'),
    [columns],
  )

  const [state, setState] = useState<StoredColumnState>(() => readStoredState(tableId, columns))

  useEffect(() => {
    setState(readStoredState(tableId, columns))
    // Re-reconcile only when tableId or column schema definition changes.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [tableId, columnSchemaKey])

  const defaultState = useMemo(() => buildDefaultState(columns), [columns])

  const colMeta = useMemo(() => {
    const map = new Map<string, { col: DataTableColumn<T>; pinned: boolean }>()
    columns.forEach((col, idx) => {
      map.set(col.key, { col, pinned: isPinnedColumn(col, idx) })
    })
    return map
  }, [columns])

  const orderedKeys = useMemo(() => reconcileState(columns, state).order, [columns, state])
  const visibleSet = useMemo(() => new Set(reconcileState(columns, state).visibleKeys), [columns, state])

  const setVisible = useCallback(
    (key: string, visible: boolean) => {
      const meta = colMeta.get(key)
      if (!meta || meta.pinned) return
      setState((prev) => {
        const current = reconcileState(columns, prev)
        const nextSet = new Set(current.visibleKeys)
        if (visible) nextSet.add(key)
        else nextSet.delete(key)
        const next: StoredColumnState = {
          order: current.order,
          visibleKeys: current.order.filter((k) => nextSet.has(k)),
        }
        writeStoredState(tableId, next)
        return next
      })
    },
    [colMeta, columns, tableId],
  )

  const move = useCallback(
    (key: string, delta: -1 | 1) => {
      const meta = colMeta.get(key)
      if (!meta || meta.pinned) return
      setState((prev) => {
        const current = reconcileState(columns, prev)
        const movableIndices: number[] = []
        current.order.forEach((k, i) => {
          if (!colMeta.get(k)?.pinned) movableIndices.push(i)
        })
        const currentIdx = current.order.indexOf(key)
        const movablePos = movableIndices.indexOf(currentIdx)
        const targetMovablePos = movablePos + delta
        if (movablePos < 0 || targetMovablePos < 0 || targetMovablePos >= movableIndices.length) {
          return prev
        }
        const swapIdx = movableIndices[targetMovablePos]
        const nextOrder = [...current.order]
        const tmp = nextOrder[currentIdx]
        nextOrder[currentIdx] = nextOrder[swapIdx]
        nextOrder[swapIdx] = tmp
        const visSet = new Set(current.visibleKeys)
        const next: StoredColumnState = {
          order: nextOrder,
          visibleKeys: nextOrder.filter((k) => visSet.has(k)),
        }
        writeStoredState(tableId, next)
        return next
      })
    },
    [colMeta, columns, tableId],
  )

  const reset = useCallback(() => {
    removeStoredState(tableId)
    setState(buildDefaultState(columns))
  }, [columns, tableId])

  const settingsItems = useMemo<TableColumnSettingItem[]>(() => {
    const movableKeys = orderedKeys.filter((k) => !colMeta.get(k)?.pinned)
    return orderedKeys
      .map((key) => {
        const entry = colMeta.get(key)
        if (!entry) return null
        const movablePos = entry.pinned ? -1 : movableKeys.indexOf(key)
        return {
          key,
          label: entry.col.label,
          visible: visibleSet.has(key),
          pinned: entry.pinned,
          canMoveUp: !entry.pinned && movablePos > 0,
          canMoveDown: !entry.pinned && movablePos >= 0 && movablePos < movableKeys.length - 1,
        }
      })
      .filter((item): item is TableColumnSettingItem => item !== null)
  }, [colMeta, orderedKeys, visibleSet])

  const visibleColumns = useMemo<DataTableColumn<T>[]>(() => {
    return orderedKeys
      .filter((k) => visibleSet.has(k))
      .map((k) => colMeta.get(k)?.col)
      .filter((col): col is DataTableColumn<T> => Boolean(col))
  }, [colMeta, orderedKeys, visibleSet])

  const changed = useMemo(() => {
    if (orderedKeys.length !== defaultState.order.length) return true
    for (let i = 0; i < orderedKeys.length; i++) {
      if (orderedKeys[i] !== defaultState.order[i]) return true
    }
    if (visibleSet.size !== defaultState.visibleKeys.length) return true
    for (const k of defaultState.visibleKeys) {
      if (!visibleSet.has(k)) return true
    }
    return false
  }, [defaultState, orderedKeys, visibleSet])

  return {
    tableId,
    settingsItems,
    visibleColumns,
    setVisible,
    move,
    reset,
    changed,
  }
}
