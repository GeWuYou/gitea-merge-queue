import { act, render, renderHook } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import type { ReactNode } from 'react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import * as eventStream from '@/api/eventStream'
import { useUIStore } from '@/stores/uiStore'
import { useAdaptiveRefetchInterval, useRealtimeStream } from './useRealtimeStream'

function StreamHarness() {
  useRealtimeStream(true)
  return null
}

describe('useRealtimeStream and useAdaptiveRefetchInterval', () => {
  afterEach(() => {
    vi.useRealTimers()
    vi.restoreAllMocks()
    useUIStore.getState().setRealtimeStatus('idle')
  })

  it('switches polling interval to 60s when SSE is connected and restores fallback otherwise', () => {
    const { result } = renderHook(() => useAdaptiveRefetchInterval(5000))
    expect(result.current).toBe(5000)

    act(() => {
      useUIStore.getState().setRealtimeStatus('connected')
    })
    expect(result.current).toBe(60_000)

    act(() => {
      useUIStore.getState().setRealtimeStatus('reconnecting')
    })
    expect(result.current).toBe(5000)
  })

  it('debounces topic invalidations and triggers catch-up invalidation after reconnect', () => {
    vi.useFakeTimers()
    const qc = new QueryClient()
    const invalidateSpy = vi.spyOn(qc, 'invalidateQueries').mockResolvedValue()

    let capturedOnStatus: ((s: eventStream.RealtimeConnectionStatus) => void) | null = null
    let capturedOnInvalidate: ((t: eventStream.RealtimeTopic[]) => void) | null = null
    vi.spyOn(eventStream, 'connectEventStream').mockImplementation((opts) => {
      capturedOnStatus = opts.onStatus
      capturedOnInvalidate = opts.onInvalidate
      return () => {}
    })

    const wrapper = ({ children }: { children: ReactNode }) => (
      <QueryClientProvider client={qc}>{children}</QueryClientProvider>
    )
    render(<StreamHarness />, { wrapper })

    act(() => {
      capturedOnInvalidate?.(['queues'])
      capturedOnInvalidate?.(['queues', 'events'])
    })
    expect(invalidateSpy).not.toHaveBeenCalled()

    act(() => {
      vi.advanceTimersByTime(160)
    })
    const keys = invalidateSpy.mock.calls.map((c) => (c[0] as { queryKey: string[] }).queryKey[0])
    expect(keys).toEqual(expect.arrayContaining(['queues', 'queue-history', 'queue-item-diagnostics', 'events', 'dashboard-recent-events']))
    expect(keys.filter((k) => k === 'queues')).toHaveLength(1)

    invalidateSpy.mockClear()
    act(() => {
      capturedOnStatus?.('reconnecting')
      capturedOnStatus?.('connected')
      vi.advanceTimersByTime(160)
    })
    expect(useUIStore.getState().realtimeStatus).toBe('connected')
    const recoveryKeys = invalidateSpy.mock.calls.map((c) => (c[0] as { queryKey: string[] }).queryKey[0])
    expect(recoveryKeys).toEqual(expect.arrayContaining(['overview', 'queues']))
  })
})
