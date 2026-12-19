import { useEffect, useState } from 'react'
import { useUIStore } from '@/stores/uiStore'

export interface ChartPalette {
  fg: string
  fgMuted: string
  fgFaint: string
  border: string
  surface: string
  surfaceRaised: string
  primary: string
  success: string
  warning: string
  danger: string
  info: string
  secondary: string
  fontUi: string
  shadowFloating: string
}

const LIGHT_FALLBACK: ChartPalette = {
  fg: '#1b2030',
  fgMuted: '#5a6378',
  fgFaint: '#8b94a8',
  border: '#e3e7f0',
  surface: '#ffffff',
  surfaceRaised: '#ffffff',
  primary: '#2563eb',
  success: '#14704d',
  warning: '#b45309',
  danger: '#c82333',
  info: '#2459b8',
  secondary: '#7c3aed',
  fontUi: 'system-ui, -apple-system, sans-serif',
  shadowFloating: '0 8px 24px rgb(15 23 42 / 12%)',
}

const DARK_FALLBACK: ChartPalette = {
  fg: '#edf1fa',
  fgMuted: '#a4b0c9',
  fgFaint: '#74829e',
  border: '#28334d',
  surface: '#161c2c',
  surfaceRaised: '#1b2235',
  primary: '#60a5fa',
  success: '#5dd3a2',
  warning: '#f2c65e',
  danger: '#f58c96',
  info: '#7aa8ff',
  secondary: '#a78bfa',
  fontUi: 'system-ui, -apple-system, sans-serif',
  shadowFloating: '0 12px 32px rgb(0 0 0 / 48%)',
}

function readPalette(isDark: boolean): ChartPalette {
  const fb = isDark ? DARK_FALLBACK : LIGHT_FALLBACK
  if (typeof window === 'undefined' || typeof document === 'undefined') {
    return fb
  }
  const style = window.getComputedStyle(document.documentElement)
  const pick = (varName: string, fallback: string) => {
    const val = style.getPropertyValue(varName).trim()
    return val || fallback
  }
  return {
    fg: pick('--app-fg', fb.fg),
    fgMuted: pick('--app-fg-muted', fb.fgMuted),
    fgFaint: pick('--app-fg-faint', fb.fgFaint),
    border: pick('--app-border', fb.border),
    surface: pick('--app-surface', fb.surface),
    surfaceRaised: pick('--app-surface-raised', fb.surfaceRaised),
    primary: pick('--app-primary', fb.primary),
    success: pick('--app-success', fb.success),
    warning: pick('--app-warning', fb.warning),
    danger: pick('--app-danger', fb.danger),
    info: pick('--app-info', fb.info),
    secondary: pick('--app-accent-secondary', fb.secondary),
    fontUi: pick('--app-font-ui', fb.fontUi),
    shadowFloating: pick('--app-shadow-floating', fb.shadowFloating),
  }
}

export function useChartPalette(): ChartPalette {
  const theme = useUIStore((s) => s.theme)
  const accent = useUIStore((s) => s.accent)
  const [palette, setPalette] = useState<ChartPalette>(() => readPalette(theme === 'dark'))

  useEffect(() => {
    const next = readPalette(theme === 'dark')
    setPalette(next)
  }, [theme, accent])

  return palette
}
