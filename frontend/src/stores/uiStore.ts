import { create } from 'zustand'
import type { Locale } from '@/locales'

export type Theme = 'light' | 'dark'
export type AccentPreset = 'cobalt' | 'sakura' | 'astral' | 'emerald'

const VALID_ACCENTS: readonly AccentPreset[] = ['cobalt', 'sakura', 'astral', 'emerald']

interface UIState {
  theme: Theme
  accent: AccentPreset
  locale: Locale
  sidebarCollapsed: boolean
  updateModalOpen: boolean
  commandOpen: boolean
  toast: { id: number; kind: 'success' | 'error' | 'info'; text: string } | null
  setTheme: (theme: Theme) => void
  toggleTheme: () => void
  setAccent: (accent: AccentPreset) => void
  setLocale: (locale: Locale) => void
  toggleLocale: () => void
  setSidebarCollapsed: (collapsed: boolean) => void
  toggleSidebar: () => void
  setUpdateModalOpen: (open: boolean) => void
  setCommandOpen: (open: boolean) => void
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

const FAVICON_PALETTE: Record<Theme, Record<AccentPreset, { primary: string; secondary: string; onPrimary: string }>> = {
  light: {
    cobalt: { primary: '#2563eb', secondary: '#7c3aed', onPrimary: '#ffffff' },
    sakura: { primary: '#d43261', secondary: '#5b8def', onPrimary: '#ffffff' },
    astral: { primary: '#6254d8', secondary: '#4e82f0', onPrimary: '#ffffff' },
    emerald: { primary: '#16805a', secondary: '#2563eb', onPrimary: '#ffffff' },
  },
  dark: {
    cobalt: { primary: '#60a5fa', secondary: '#a78bfa', onPrimary: '#0b1120' },
    sakura: { primary: '#f46b90', secondary: '#7aa8ff', onPrimary: '#ffffff' },
    astral: { primary: '#b5a3ff', secondary: '#85b6ff', onPrimary: '#0f1024' },
    emerald: { primary: '#5dd3a2', secondary: '#7aa8ff', onPrimary: '#081c15' },
  },
}

export function buildFaviconDataUri(theme: Theme, accent: AccentPreset): string {
  const colors = FAVICON_PALETTE[theme]?.[accent] ?? FAVICON_PALETTE.light.cobalt
  const svg = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 36 36"><defs><linearGradient id="g" x1="0" y1="0" x2="36" y2="36" gradientUnits="userSpaceOnUse"><stop offset="0%" stop-color="${colors.primary}"/><stop offset="100%" stop-color="${colors.secondary}"/></linearGradient></defs><rect x="1" y="1" width="34" height="34" rx="9" fill="url(#g)"/><path d="M12 9.5V13C12 16.5 18 16 18 19.5M24 9.5V13C24 16.5 18 16 18 19.5M18 19.5V27.5" fill="none" stroke="${colors.onPrimary}" stroke-width="2.6" stroke-linecap="round" stroke-linejoin="round"/><circle cx="12" cy="9.5" r="2.1" fill="${colors.onPrimary}"/><circle cx="24" cy="9.5" r="2.1" fill="${colors.onPrimary}"/><circle cx="18" cy="19.5" r="2.9" fill="url(#g)" stroke="${colors.onPrimary}" stroke-width="2.4"/><circle cx="18" cy="27.5" r="2.1" fill="${colors.onPrimary}"/></svg>`
  return `data:image/svg+xml;charset=utf-8,${encodeURIComponent(svg)}`
}

export function syncDynamicFavicon(theme: Theme, accent: AccentPreset): void {
  if (typeof document === 'undefined' || !document.head) return
  try {
    let link = document.querySelector<HTMLLinkElement>('link[rel="icon"]')
    if (!link) {
      link = document.createElement('link')
      link.rel = 'icon'
      document.head.appendChild(link)
    }
    link.type = 'image/svg+xml'
    link.href = buildFaviconDataUri(theme, accent)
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
  syncDynamicFavicon(theme, accent)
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
  updateModalOpen: false,
  commandOpen: false,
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
  setUpdateModalOpen: (open) => set({ updateModalOpen: open }),
  setCommandOpen: (open) => set({ commandOpen: open }),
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
