import { useEffect } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { connectEventStream, type RealtimeConnectionStatus, type RealtimeTopic } from '@/api/eventStream'
import { useUIStore } from '@/stores/uiStore'

const TOPIC_QUERY_KEYS: Record<RealtimeTopic, readonly (readonly string[])[]> = {
  overview: [['overview']],
  queues: [['queues'], ['queue-history'], ['queue-item-diagnostics']],
  events: [['events'], ['dashboard-recent-events']],
  audit: [['security-audit-logs']],
  analytics: [['analytics']],
  repos: [['repos'], ['repos-available'], ['repo-onboarding']],
  policies: [['policy-global'], ['policy-pools'], ['policy-repos'], ['pools']],
  settings: [['system-settings']],
  access: [['access-users'], ['roles'], ['access-sessions'], ['access-tokens'], ['access-passkeys']],
  update: [['system-update']],
}

const RECOVERY_QUERY_KEYS: readonly (readonly string[])[] = [
  ['overview'],
  ['queues'],
  ['queue-history'],
  ['events'],
  ['security-audit-logs'],
  ['dashboard-recent-events'],
  ['analytics'],
  ['repos'],
  ['policy-global'],
  ['policy-pools'],
  ['policy-repos'],
  ['system-settings'],
  ['access-users'],
  ['roles'],
  ['access-sessions'],
  ['access-tokens'],
  ['access-passkeys'],
  ['system-update'],
]

const INVALIDATE_DEBOUNCE_MS = 150
const CONNECTED_FALLBACK_POLL_MS = 60_000

let activeReconnectHandler: (() => void) | null = null

export function triggerRealtimeReconnect(): void {
  activeReconnectHandler?.()
}

export function useRealtimeStream(enabled = true): void {
  const qc = useQueryClient()

  useEffect(() => {
    const setRealtimeStatus = useUIStore.getState().setRealtimeStatus
    if (!enabled) {
      setRealtimeStatus('idle')
      return
    }

    let previousStatus: RealtimeConnectionStatus = 'idle'
    let hasConnectedOnce = false
    const pendingTopics = new Set<RealtimeTopic>()
    let flushTimer: ReturnType<typeof setTimeout> | null = null
    let stopStream: (() => void) | null = null

    const invalidateActiveRecoveryQueries = () => {
      for (const queryKey of RECOVERY_QUERY_KEYS) {
        void qc.invalidateQueries({ queryKey, refetchType: 'active' })
      }
    }

    const flushInvalidations = () => {
      flushTimer = null
      if (pendingTopics.size === 0) return
      const keys = new Set<string>()
      const prefixes: (readonly string[])[] = []
      for (const topic of pendingTopics) {
        for (const prefix of TOPIC_QUERY_KEYS[topic]) {
          const sig = prefix.join('\u0000')
          if (!keys.has(sig)) {
            keys.add(sig)
            prefixes.push(prefix)
          }
        }
      }
      pendingTopics.clear()
      for (const queryKey of prefixes) {
        void qc.invalidateQueries({ queryKey })
      }
    }

    const scheduleInvalidate = (topics: RealtimeTopic[]) => {
      for (const topic of topics) pendingTopics.add(topic)
      if (flushTimer === null) {
        flushTimer = setTimeout(flushInvalidations, INVALIDATE_DEBOUNCE_MS)
      }
    }

    const startStream = () => {
      stopStream?.()
      stopStream = connectEventStream({
        onStatus: (status) => {
          const wasDegraded =
            previousStatus === 'reconnecting' ||
            previousStatus === 'unavailable' ||
            (hasConnectedOnce && previousStatus !== 'connected')
          const recovered = wasDegraded && status === 'connected'
          if (status === 'connected') {
            hasConnectedOnce = true
          }
          previousStatus = status
          setRealtimeStatus(status)
          if (recovered) {
            invalidateActiveRecoveryQueries()
          }
        },
        onInvalidate: (topics) => {
          scheduleInvalidate(topics)
        },
      })
    }

    const reconnectHandler = () => {
      startStream()
      invalidateActiveRecoveryQueries()
    }
    activeReconnectHandler = reconnectHandler
    startStream()

    return () => {
      if (activeReconnectHandler === reconnectHandler) {
        activeReconnectHandler = null
      }
      if (flushTimer !== null) {
        clearTimeout(flushTimer)
        flushTimer = null
      }
      pendingTopics.clear()
      stopStream?.()
      stopStream = null
    }
  }, [enabled, qc])
}

export function useAdaptiveRefetchInterval(fallbackMs: number): number {
  const realtimeStatus = useUIStore((s) => s.realtimeStatus)
  return realtimeStatus === 'connected' ? CONNECTED_FALLBACK_POLL_MS : fallbackMs
}
