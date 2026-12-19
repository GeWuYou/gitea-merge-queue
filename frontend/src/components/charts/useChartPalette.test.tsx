import { afterEach, describe, expect, it } from 'vitest'
import { act, cleanup, renderHook } from '@testing-library/react'
import { useChartPalette } from './useChartPalette'
import { useUIStore, type AccentPreset } from '@/stores/uiStore'

describe('useChartPalette fixed accent-independent data-viz tokens', () => {
  afterEach(() => {
    cleanup()
    useUIStore.getState().setTheme('light')
    useUIStore.getState().setAccent('cobalt')
  })

  it('keeps data-viz chart series colors invariant across all 4 accents in light and dark modes', () => {
    const accents: AccentPreset[] = ['cobalt', 'sakura', 'astral', 'emerald']

    for (const theme of ['light', 'dark'] as const) {
      act(() => {
        useUIStore.getState().setTheme(theme)
        useUIStore.getState().setAccent('cobalt')
      })

      const { result, unmount } = renderHook(() => useChartPalette())
      const baseline = {
        chartMerged: result.current.chartMerged,
        chartUpdates: result.current.chartUpdates,
        chartEjected: result.current.chartEjected,
        chartSavedCI: result.current.chartSavedCI,
        chartTimeout: result.current.chartTimeout,
        chartMissing: result.current.chartMissing,
        chartPush: result.current.chartPush,
        chartRejected: result.current.chartRejected,
        chartNeutral: result.current.chartNeutral,
      }

      // All 4 main trend series must be distinct non-empty colors
      const trendColors = new Set([
        baseline.chartMerged,
        baseline.chartUpdates,
        baseline.chartEjected,
        baseline.chartSavedCI,
      ])
      expect(trendColors.size).toBe(4)
      for (const c of trendColors) expect(c).toBeTruthy()

      for (const accent of accents) {
        act(() => {
          useUIStore.getState().setAccent(accent)
        })
        expect(result.current.chartMerged).toBe(baseline.chartMerged)
        expect(result.current.chartUpdates).toBe(baseline.chartUpdates)
        expect(result.current.chartEjected).toBe(baseline.chartEjected)
        expect(result.current.chartSavedCI).toBe(baseline.chartSavedCI)
        expect(result.current.chartTimeout).toBe(baseline.chartTimeout)
        expect(result.current.chartMissing).toBe(baseline.chartMissing)
        expect(result.current.chartPush).toBe(baseline.chartPush)
        expect(result.current.chartRejected).toBe(baseline.chartRejected)
        expect(result.current.chartNeutral).toBe(baseline.chartNeutral)
      }

      unmount()
    }
  })
})
