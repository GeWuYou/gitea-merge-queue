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
  /** Fixed accent-independent data-viz series colors */
  chartMerged: string
  chartUpdates: string
  chartEjected: string
  chartSavedCI: string
  chartTimeout: string
  chartMissing: string
  chartPush: string
  chartRejected: string
  chartNeutral: string
  fontUi: string
  shadowFloating: string
}

const EMPTY_PALETTE: ChartPalette = {
  fg: '',
  fgMuted: '',
  fgFaint: '',
  border: '',
  surface: '',
  surfaceRaised: '',
  primary: '',
  success: '',
  warning: '',
  danger: '',
  info: '',
  secondary: '',
  chartMerged: '',
  chartUpdates: '',
  chartEjected: '',
  chartSavedCI: '',
  chartTimeout: '',
  chartMissing: '',
  chartPush: '',
  chartRejected: '',
  chartNeutral: '',
  fontUi: 'system-ui, -apple-system, sans-serif',
  shadowFloating: 'none',
}

function readPalette(): ChartPalette {
  if (typeof window === 'undefined' || typeof document === 'undefined') {
    return EMPTY_PALETTE
  }
  const style = window.getComputedStyle(document.documentElement)
  const pick = (varName: string, fallback = '') => style.getPropertyValue(varName).trim() || fallback
  return {
    fg: pick('--app-fg'),
    fgMuted: pick('--app-fg-muted'),
    fgFaint: pick('--app-fg-faint'),
    border: pick('--app-border'),
    surface: pick('--app-surface'),
    surfaceRaised: pick('--app-surface-raised'),
    primary: pick('--app-primary'),
    success: pick('--app-success'),
    warning: pick('--app-warning'),
    danger: pick('--app-danger'),
    info: pick('--app-info'),
    secondary: pick('--app-accent-secondary'),
    chartMerged: pick('--app-chart-merged'),
    chartUpdates: pick('--app-chart-updates'),
    chartEjected: pick('--app-chart-ejected'),
    chartSavedCI: pick('--app-chart-saved-ci'),
    chartTimeout: pick('--app-chart-timeout'),
    chartMissing: pick('--app-chart-missing'),
    chartPush: pick('--app-chart-push'),
    chartRejected: pick('--app-chart-rejected'),
    chartNeutral: pick('--app-chart-neutral'),
    fontUi: pick('--app-font-ui', EMPTY_PALETTE.fontUi),
    shadowFloating: pick('--app-shadow-floating', EMPTY_PALETTE.shadowFloating),
  }
}

export function useChartPalette(): ChartPalette {
  const theme = useUIStore((s) => s.theme)
  const accent = useUIStore((s) => s.accent)
  const [palette, setPalette] = useState<ChartPalette>(() => readPalette())

  useEffect(() => {
    setPalette(readPalette())
  }, [theme, accent])

  return palette
}
