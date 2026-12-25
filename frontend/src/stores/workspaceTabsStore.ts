import { create } from 'zustand'
import { CONSOLE_ROUTES, type ConsoleRouteId, type ConsoleRouteMeta } from '@/app/routeManifest'

const STORAGE_KEY = 'mq_workspace_tabs_v1'

export interface WorkspaceTab {
  id: ConsoleRouteId
  pathname: string
  search: string
  pinned: boolean
}

const VALID_ROUTE_IDS = new Set<ConsoleRouteId>(CONSOLE_ROUTES.map((route) => route.id))

function createHomeTab(search = ''): WorkspaceTab {
  return { id: 'dashboard', pathname: '/', search, pinned: true }
}

export function matchConsoleRoute(pathname: string): ConsoleRouteMeta | null {
  if (pathname.startsWith('/auth/cli') || pathname.startsWith('/cli/authorize')) {
    return null
  }
  for (const route of CONSOLE_ROUTES) {
    if (route.exact ? pathname === route.path : pathname === route.path || pathname.startsWith(`${route.path}/`)) {
      return route
    }
  }
  return null
}

function normalizeTabs(raw: unknown): WorkspaceTab[] {
  const seen = new Set<ConsoleRouteId>()
  let homeTab = createHomeTab()
  const rest: WorkspaceTab[] = []

  if (Array.isArray(raw)) {
    for (const entry of raw) {
      if (!entry || typeof entry !== 'object') continue
      const candidate = entry as Partial<WorkspaceTab>
      if (typeof candidate.id !== 'string' || !VALID_ROUTE_IDS.has(candidate.id as ConsoleRouteId)) continue
      const id = candidate.id as ConsoleRouteId
      if (seen.has(id)) continue
      seen.add(id)
      const search = typeof candidate.search === 'string' ? candidate.search : ''
      if (id === 'dashboard') {
        homeTab = createHomeTab(search)
      } else {
        const meta = CONSOLE_ROUTES.find((r) => r.id === id)
        const pathname =
          typeof candidate.pathname === 'string' && candidate.pathname.startsWith('/')
            ? candidate.pathname
            : (meta?.path ?? '/')
        rest.push({ id, pathname, search, pinned: false })
      }
    }
  }

  return [homeTab, ...rest]
}

function loadPersistedTabs(): WorkspaceTab[] {
  try {
    if (typeof window === 'undefined') return [createHomeTab()]
    const raw = window.sessionStorage.getItem(STORAGE_KEY)
    if (!raw) return [createHomeTab()]
    return normalizeTabs(JSON.parse(raw))
  } catch {
    return [createHomeTab()]
  }
}

function persistTabs(tabs: readonly WorkspaceTab[]): void {
  try {
    if (typeof window !== 'undefined') {
      window.sessionStorage.setItem(STORAGE_KEY, JSON.stringify(tabs))
    }
  } catch {
    // Ignore storage quota or private-mode failures.
  }
}

interface WorkspaceTabsState {
  tabs: WorkspaceTab[]
  openOrUpdateTab: (id: ConsoleRouteId, pathname: string, search: string) => void
  closeTab: (id: ConsoleRouteId) => WorkspaceTab | null
  closeOtherTabs: (keepId: ConsoleRouteId) => void
  closeRightTabs: (anchorId: ConsoleRouteId) => void
  closeAllClosableTabs: () => WorkspaceTab
  reconcileTabs: (allowedIds: readonly ConsoleRouteId[]) => void
}

export const useWorkspaceTabsStore = create<WorkspaceTabsState>((set, get) => ({
  tabs: loadPersistedTabs(),
  openOrUpdateTab: (id, pathname, search) => {
    const current = get().tabs
    const idx = current.findIndex((t) => t.id === id)
    if (idx !== -1) {
      const existing = current[idx]
      if (existing.pathname === pathname && existing.search === search) return
      const next = current.map((t, i) => (i === idx ? { ...t, pathname, search } : t))
      persistTabs(next)
      set({ tabs: next })
      return
    }
    const next = normalizeTabs([...current, { id, pathname, search, pinned: id === 'dashboard' }])
    persistTabs(next)
    set({ tabs: next })
  },
  closeTab: (id) => {
    const current = get().tabs
    const idx = current.findIndex((t) => t.id === id)
    if (idx === -1 || current[idx].pinned) return null
    const next = current.filter((t) => t.id !== id)
    const fallback = next[Math.min(idx, next.length - 1)] ?? next[0] ?? createHomeTab()
    persistTabs(next)
    set({ tabs: next })
    return fallback
  },
  closeOtherTabs: (keepId) => {
    const current = get().tabs
    const next = current.filter((t) => t.pinned || t.id === keepId)
    if (next.length === current.length) return
    persistTabs(next)
    set({ tabs: next })
  },
  closeRightTabs: (anchorId) => {
    const current = get().tabs
    const idx = current.findIndex((t) => t.id === anchorId)
    if (idx === -1) return
    const next = current.filter((t, i) => t.pinned || i <= idx)
    if (next.length === current.length) return
    persistTabs(next)
    set({ tabs: next })
  },
  closeAllClosableTabs: () => {
    const current = get().tabs
    const next = current.filter((t) => t.pinned)
    const ensured = next.length > 0 ? next : [createHomeTab()]
    if (ensured.length !== current.length) {
      persistTabs(ensured)
      set({ tabs: ensured })
    }
    return ensured[0]
  },
  reconcileTabs: (allowedIds) => {
    const allowed = new Set<ConsoleRouteId>(['dashboard', ...allowedIds])
    const current = get().tabs
    const next = current.filter((t) => t.pinned || allowed.has(t.id))
    if (next.length === current.length) return
    persistTabs(next)
    set({ tabs: next })
  },
}))
