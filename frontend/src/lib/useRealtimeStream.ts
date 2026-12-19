import { useEffect } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { connectEventStream, type RealtimeConnectionStatus, type RealtimeTopic } from '@/api/eventStream'
import { useUIStore } from '@/stores/uiStore'

const TOPIC_QUERY_KEYS: Record<RealtimeTopic, readonly (readonly string[])[]> = {
  overview: [['overview']],
  queues: [['queues'], ['queue-history'], ['queue-item-diagnostics']],
  events: [['events'], ['dashboard-recent-events']],
  analytics: [['analytics']],
  repos: [['repos'], ['repos-available'], ['repo-onboarding']],
  policies: [['policy-global'], ['policy-pools'], ['policy-repos'], ['global-policy'], ['pools']],
  settings: [['system-settings'], ['system-update']],
}

const INVALIDATE_DEBOUNCE_MS = 150
const CONNECTED_FALLBACK_POLL_MS = 60_000

export function useRealtimeStream(enabled = true): void {
  const qc = useQueryClient()

  useEffect(() => {
    const setRealtimeStatus = useUIStore.getState().setRealtimeStatus
    if (!enabled) {
      setRealtimeStatus('idle')
      return
    }

    let previousStatus: RealtimeConnectionStatus = 'idle'
    const pendingTopics = new Set<RealtimeTopic>()
    let flushTimer: ReturnType<typeof setTimeout> | null = null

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

    const stop = connectEventStream({
      onStatus: (status) => {
        const recovered = previousStatus === 'reconnecting' && status === 'connected'
        previousStatus = status
        setRealtimeStatus(status)
        if (recovered) {
          scheduleInvalidate(['overview', 'queues'])
        }
      },
      onInvalidate: (topics) => {
        scheduleInvalidate(topics)
      },
    })

    return () => {
      if (flushTimer !== null) {
        clearTimeout(flushTimer)
        flushTimer = null
      }
      pendingTopics.clear()
      stop()
    }
  }, [enabled, qc])
}

export function useAdaptiveRefetchInterval(fallbackMs: number): number {
  const realtimeStatus = useUIStore((s) => s.realtimeStatus)
  return realtimeStatus === 'connected' ? CONNECTED_FALLBACK_POLL_MS : fallbackMs
}
