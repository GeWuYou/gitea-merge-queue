import { act, render, renderHook } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import type { ReactNode } from 'react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import * as eventStream from '@/api/eventStream'
import { useUIStore } from '@/stores/uiStore'
import { triggerRealtimeReconnect, useAdaptiveRefetchInterval, useRealtimeStream } from './useRealtimeStream'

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

  it('debounces topic invalidations, maps access/update topics, and triggers active catch-up invalidation after reconnect', () => {
    vi.useFakeTimers()
    const qc = new QueryClient()
    const invalidateSpy = vi.spyOn(qc, 'invalidateQueries').mockResolvedValue()

    let capturedOnStatus: ((s: eventStream.RealtimeConnectionStatus) => void) | null = null
    let capturedOnInvalidate: ((t: eventStream.RealtimeTopic[]) => void) | null = null
    const stopSpy = vi.fn()
    const connectSpy = vi.spyOn(eventStream, 'connectEventStream').mockImplementation((opts) => {
      capturedOnStatus = opts.onStatus
      capturedOnInvalidate = opts.onInvalidate
      return stopSpy
    })

    const wrapper = ({ children }: { children: ReactNode }) => (
      <QueryClientProvider client={qc}>{children}</QueryClientProvider>
    )
    render(<StreamHarness />, { wrapper })

    act(() => {
      capturedOnInvalidate?.(['queues'])
      capturedOnInvalidate?.(['queues', 'events', 'audit', 'access', 'update', 'settings', 'policies'])
    })
    expect(invalidateSpy).not.toHaveBeenCalled()

    act(() => {
      vi.advanceTimersByTime(160)
    })
    const keys = invalidateSpy.mock.calls.map((c) => (c[0] as { queryKey: string[] }).queryKey[0])
    expect(keys).toEqual(
      expect.arrayContaining([
        'queues',
        'queue-history',
        'queue-item-diagnostics',
        'events',
        'security-audit-logs',
        'dashboard-recent-events',
        'access-users',
        'access-sessions',
        'access-tokens',
        'access-passkeys',
        'system-update',
        'system-settings',
        'policy-global',
        'policy-pools',
        'policy-repos',
      ]),
    )
    expect(keys).not.toContain('global-policy')
    expect(keys.filter((k) => k === 'queues')).toHaveLength(1)

    // settings alone must not invalidate system-update.
    invalidateSpy.mockClear()
    act(() => {
      capturedOnInvalidate?.(['settings'])
      vi.advanceTimersByTime(160)
    })
    expect(invalidateSpy.mock.calls.map((c) => (c[0] as { queryKey: string[] }).queryKey[0])).toEqual([
      'system-settings',
    ])

    // Reconnect from reconnecting -> connected invalidates all domain prefixes with refetchType: 'active'.
    invalidateSpy.mockClear()
    act(() => {
      capturedOnStatus?.('reconnecting')
      capturedOnStatus?.('connected')
    })
    expect(useUIStore.getState().realtimeStatus).toBe('connected')
    expect(invalidateSpy.mock.calls.every((c) => (c[0] as { refetchType?: string }).refetchType === 'active')).toBe(
      true,
    )
    const recoveryKeys = invalidateSpy.mock.calls.map((c) => (c[0] as { queryKey: string[] }).queryKey[0])
    expect(recoveryKeys).toEqual(
      expect.arrayContaining([
        'overview',
        'queues',
        'queue-history',
        'events',
        'security-audit-logs',
        'dashboard-recent-events',
        'analytics',
        'repos',
        'policy-global',
        'policy-pools',
        'policy-repos',
        'system-settings',
        'access-users',
        'access-sessions',
        'access-tokens',
        'access-passkeys',
        'system-update',
      ]),
    )

    // Manual triggerRealtimeReconnect restarts the SSE stream and invalidates active domain queries.
    invalidateSpy.mockClear()
    act(() => {
      triggerRealtimeReconnect()
    })
    expect(stopSpy).toHaveBeenCalledTimes(1)
    expect(connectSpy).toHaveBeenCalledTimes(2)
    expect(invalidateSpy.mock.calls.length).toBeGreaterThanOrEqual(16)
  })
})
