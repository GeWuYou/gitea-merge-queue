import { create } from 'zustand'
import type { Locale } from '@/locales'

export type Theme = 'dark' | 'light'

interface UIState {
  theme: Theme
  locale: Locale
  toast: { id: number; kind: 'success' | 'error'; text: string } | null
  setTheme: (theme: Theme) => void
  toggleTheme: () => void
  setLocale: (locale: Locale) => void
  toggleLocale: () => void
  showToast: (kind: 'success' | 'error', text: string) => void
  clearToast: () => void
}

function initialTheme(): Theme {
  if (typeof window === 'undefined') return 'dark'
  const saved = window.localStorage.getItem('mq_theme')
  if (saved === 'light' || saved === 'dark') return saved
  return 'dark'
}

function initialLocale(): Locale {
  if (typeof window === 'undefined') return 'zh-CN'
  const saved = window.localStorage.getItem('mq_locale')
  if (saved === 'en' || saved === 'zh-CN') return saved
  return navigator.language.toLowerCase().startsWith('zh') ? 'zh-CN' : 'en'
}

function applyThemeClass(theme: Theme) {
  if (typeof document === 'undefined') return
  document.documentElement.classList.toggle('dark', theme === 'dark')
}

const initTheme = initialTheme()
applyThemeClass(initTheme)

export const useUIStore = create<UIState>((set, get) => ({
  theme: initTheme,
  locale: initialLocale(),
  toast: null,
  setTheme: (theme) => {
    applyThemeClass(theme)
    if (typeof window !== 'undefined') window.localStorage.setItem('mq_theme', theme)
    set({ theme })
  },
  toggleTheme: () => {
    const next: Theme = get().theme === 'dark' ? 'light' : 'dark'
    get().setTheme(next)
  },
  setLocale: (locale) => {
    if (typeof window !== 'undefined') window.localStorage.setItem('mq_locale', locale)
    set({ locale })
  },
  toggleLocale: () => {
    const next: Locale = get().locale === 'zh-CN' ? 'en' : 'zh-CN'
    get().setLocale(next)
  },
  showToast: (kind, text) => {
    const id = Date.now()
    set({ toast: { id, kind, text } })
    window.setTimeout(() => {
      if (get().toast?.id === id) set({ toast: null })
    }, 3500)
  },
  clearToast: () => set({ toast: null }),
}))
