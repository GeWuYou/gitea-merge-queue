import { StrictMode } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, cleanup, renderHook } from '@testing-library/react'
import { useDeferredPending } from './useDeferredPending'

describe('useDeferredPending', () => {
  beforeEach(() => {
    vi.useFakeTimers()
  })

  afterEach(() => {
    cleanup()
    vi.useRealTimers()
  })

  it('never shows for pending states shorter than delayMs', () => {
    const { result, rerender } = renderHook(({ pending }) => useDeferredPending(pending), {
      initialProps: { pending: true },
    })

    expect(result.current).toBe(false)
    act(() => {
      vi.advanceTimersByTime(200)
    })
    expect(result.current).toBe(false)

    rerender({ pending: false })
    act(() => {
      vi.advanceTimersByTime(500)
    })
    expect(result.current).toBe(false)
  })

  it('shows after delayMs and holds for at least minVisibleMs once visible', () => {
    const { result, rerender } = renderHook(({ pending }) => useDeferredPending(pending), {
      initialProps: { pending: true },
    })

    act(() => {
      vi.advanceTimersByTime(250)
    })
    expect(result.current).toBe(true)

    // Pending finishes 100ms after becoming visible -> must hold for remaining 400ms
    act(() => {
      vi.advanceTimersByTime(100)
    })
    rerender({ pending: false })
    expect(result.current).toBe(true)

    act(() => {
      vi.advanceTimersByTime(399)
    })
    expect(result.current).toBe(true)

    act(() => {
      vi.advanceTimersByTime(1)
    })
    expect(result.current).toBe(false)
  })

  it('hides immediately when pending lasted longer than delayMs + minVisibleMs', () => {
    const { result, rerender } = renderHook(({ pending }) => useDeferredPending(pending), {
      initialProps: { pending: true },
    })

    act(() => {
      vi.advanceTimersByTime(800)
    })
    expect(result.current).toBe(true)

    rerender({ pending: false })
    expect(result.current).toBe(false)
  })

  it('cancels pending hide timer if isPending becomes true again during minVisibleMs', () => {
    const { result, rerender } = renderHook(({ pending }) => useDeferredPending(pending), {
      initialProps: { pending: true },
    })

    act(() => {
      vi.advanceTimersByTime(250)
    })
    expect(result.current).toBe(true)

    rerender({ pending: false })
    act(() => {
      vi.advanceTimersByTime(200)
    })
    expect(result.current).toBe(true)

    rerender({ pending: true })
    act(() => {
      vi.advanceTimersByTime(600)
    })
    expect(result.current).toBe(true)
  })

  it('works cleanly under React.StrictMode double-invoked effects', () => {
    const { result, rerender } = renderHook(({ pending }) => useDeferredPending(pending), {
      initialProps: { pending: true },
      wrapper: StrictMode,
    })

    expect(result.current).toBe(false)
    act(() => {
      vi.advanceTimersByTime(250)
    })
    expect(result.current).toBe(true)

    rerender({ pending: false })
    act(() => {
      vi.advanceTimersByTime(500)
    })
    expect(result.current).toBe(false)
  })
})
