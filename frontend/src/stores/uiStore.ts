import { create } from 'zustand'
import type { RealtimeConnectionStatus } from '@/api/eventStream'
import { renderBrandMarkSvgString } from '@/components/branding/brandMarkGeometry'
import type { Locale } from '@/locales'

export type Theme = 'light' | 'dark'
export type AccentPreset = 'cobalt' | 'sakura' | 'astral' | 'emerald'

const VALID_ACCENTS: readonly AccentPreset[] = ['cobalt', 'sakura', 'astral', 'emerald']

interface UIState {
  theme: Theme
  accent: AccentPreset
  locale: Locale
  sidebarCollapsed: boolean
  pageTabsEnabled: boolean
  updateModalOpen: boolean
  commandOpen: boolean
  realtimeStatus: RealtimeConnectionStatus
  toast: { id: number; kind: 'success' | 'error' | 'info'; text: string } | null
  setTheme: (theme: Theme) => void
  toggleTheme: () => void
  setAccent: (accent: AccentPreset) => void
  setLocale: (locale: Locale) => void
  toggleLocale: () => void
  setSidebarCollapsed: (collapsed: boolean) => void
  toggleSidebar: () => void
  setPageTabsEnabled: (enabled: boolean) => void
  togglePageTabs: () => void
  setUpdateModalOpen: (open: boolean) => void
  setCommandOpen: (open: boolean) => void
  setRealtimeStatus: (status: RealtimeConnectionStatus) => void
  showToast: (kind: 'success' | 'error' | 'info', text: string) => void
  clearToast: () => void
}

function safeStorageGet(key: string): string | null {
  try {
    return typeof window !== 'undefined' ? window.localStorage.getItem(key) : null
  } catch {
    return null
  }
}

function safeStorageSet(key: string, value: string): void {
  try {
    if (typeof window !== 'undefined') window.localStorage.setItem(key, value)
  } catch {
    // Ignore storage quota or private-mode failures.
  }
}

function initialTheme(): Theme {
  const saved = safeStorageGet('mq_theme')
  if (saved === 'dark' || saved === 'light') return saved
  return 'light'
}

function initialAccent(): AccentPreset {
  const saved = safeStorageGet('mq_accent')
  if (saved && (VALID_ACCENTS as readonly string[]).includes(saved)) {
    return saved as AccentPreset
  }
  return 'cobalt'
}

function initialLocale(): Locale {
  const saved = safeStorageGet('mq_locale')
  if (saved === 'en' || saved === 'zh-CN') return saved
  if (typeof navigator !== 'undefined' && navigator.language.toLowerCase().startsWith('zh')) {
    return 'zh-CN'
  }
  return 'en'
}

function initialSidebarCollapsed(): boolean {
  return safeStorageGet('mq_sidebar_collapsed') === 'true'
}

function initialPageTabsEnabled(): boolean {
  return safeStorageGet('mq_page_tabs_enabled') !== 'false'
}

function readTokenColor(varName: string): string {
  if (typeof window === 'undefined' || typeof document === 'undefined') return ''
  return window.getComputedStyle(document.documentElement).getPropertyValue(varName).trim()
}

function buildFaviconDataUri(): string {
  const primary = readTokenColor('--app-primary')
  const secondary = readTokenColor('--app-accent-secondary') || primary
  const onPrimary = readTokenColor('--app-on-primary')
  if (!primary || !onPrimary) return ''
  const svg = renderBrandMarkSvgString({ primary, secondary, onPrimary })
  return `data:image/svg+xml;charset=utf-8,${encodeURIComponent(svg)}`
}

function syncDynamicFavicon(): void {
  if (typeof document === 'undefined' || !document.head) return
  try {
    const uri = buildFaviconDataUri()
    if (!uri) return
    let link = document.querySelector<HTMLLinkElement>('link[rel="icon"]')
    if (!link) {
      link = document.createElement('link')
      link.rel = 'icon'
      document.head.appendChild(link)
    }
    link.type = 'image/svg+xml'
    link.href = uri
  } catch {
    // Safely ignore in restricted DOM/SSR environments.
  }
}

function applyAppearance(theme: Theme, accent: AccentPreset) {
  if (typeof document === 'undefined') return
  const root = document.documentElement
  root.dataset.theme = theme
  root.dataset.accent = accent
  root.classList.toggle('dark', theme === 'dark')
  syncDynamicFavicon()
}

function applyLocale(locale: Locale) {
  if (typeof document === 'undefined') return
  document.documentElement.lang = locale
}

const initTheme = initialTheme()
const initAccent = initialAccent()
const initLocale = initialLocale()
applyAppearance(initTheme, initAccent)
applyLocale(initLocale)

export const useUIStore = create<UIState>((set, get) => ({
  theme: initTheme,
  accent: initAccent,
  locale: initLocale,
  sidebarCollapsed: initialSidebarCollapsed(),
  pageTabsEnabled: initialPageTabsEnabled(),
  updateModalOpen: false,
  commandOpen: false,
  realtimeStatus: 'idle',
  toast: null,
  setTheme: (theme) => {
    applyAppearance(theme, get().accent)
    safeStorageSet('mq_theme', theme)
    set({ theme })
  },
  toggleTheme: () => {
    const next: Theme = get().theme === 'dark' ? 'light' : 'dark'
    get().setTheme(next)
  },
  setAccent: (accent) => {
    applyAppearance(get().theme, accent)
    safeStorageSet('mq_accent', accent)
    set({ accent })
  },
  setLocale: (locale) => {
    applyLocale(locale)
    safeStorageSet('mq_locale', locale)
    set({ locale })
  },
  toggleLocale: () => {
    const next: Locale = get().locale === 'zh-CN' ? 'en' : 'zh-CN'
    get().setLocale(next)
  },
  setSidebarCollapsed: (collapsed) => {
    safeStorageSet('mq_sidebar_collapsed', String(collapsed))
    set({ sidebarCollapsed: collapsed })
  },
  toggleSidebar: () => {
    get().setSidebarCollapsed(!get().sidebarCollapsed)
  },
  setPageTabsEnabled: (enabled) => {
    safeStorageSet('mq_page_tabs_enabled', String(enabled))
    set({ pageTabsEnabled: enabled })
  },
  togglePageTabs: () => {
    get().setPageTabsEnabled(!get().pageTabsEnabled)
  },
  setUpdateModalOpen: (open) => set({ updateModalOpen: open }),
  setCommandOpen: (open) => set({ commandOpen: open }),
  setRealtimeStatus: (realtimeStatus) => set({ realtimeStatus }),
  showToast: (kind, text) => {
    const id = Date.now()
    set({ toast: { id, kind, text } })
    if (typeof window !== 'undefined') {
      window.setTimeout(() => {
        if (get().toast?.id === id) set({ toast: null })
      }, 4000)
    }
  },
  clearToast: () => set({ toast: null }),
}))
