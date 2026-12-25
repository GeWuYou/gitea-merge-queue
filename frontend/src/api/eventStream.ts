import { ensureFreshAccessToken, getAccessToken, refreshSessionOnce, subscribeAuthChange } from './client'

export type RealtimeTopic =
  'overview' | 'queues' | 'events' | 'audit' | 'analytics' | 'repos' | 'policies' | 'settings' | 'access' | 'update'

export type RealtimeConnectionStatus = 'idle' | 'connecting' | 'connected' | 'reconnecting' | 'unavailable'

interface ConnectEventStreamOptions {
  onStatus: (status: RealtimeConnectionStatus) => void
  onInvalidate: (topics: RealtimeTopic[]) => void
  onConnected?: (topics: RealtimeTopic[]) => void
  url?: string
  initialRetryMs?: number
  maxRetryMs?: number
  watchdogMs?: number
}

const VALID_TOPICS = new Set<RealtimeTopic>([
  'overview',
  'queues',
  'events',
  'audit',
  'analytics',
  'repos',
  'policies',
  'settings',
  'access',
  'update',
])

const DEFAULT_INITIAL_RETRY_MS = 3_000
const DEFAULT_MAX_RETRY_MS = 60_000
const DEFAULT_WATCHDOG_MS = 45_000

function parseTopics(raw: unknown): RealtimeTopic[] {
  if (!Array.isArray(raw)) return []
  const out: RealtimeTopic[] = []
  for (const item of raw) {
    if (typeof item === 'string' && VALID_TOPICS.has(item as RealtimeTopic)) {
      out.push(item as RealtimeTopic)
    }
  }
  return out
}

function dispatchSSEFrame(
  eventName: string,
  dataLines: string[],
  onFrame: (event: string, data: Record<string, unknown>) => void,
): void {
  if (!eventName && dataLines.length === 0) return
  const raw = dataLines.join('\n').trim()
  if (!raw) {
    onFrame(eventName || 'message', {})
    return
  }
  try {
    const parsed = JSON.parse(raw) as unknown
    if (parsed && typeof parsed === 'object' && !Array.isArray(parsed)) {
      onFrame(eventName || 'message', parsed as Record<string, unknown>)
    }
  } catch {
    // Ignore malformed SSE JSON frames without dropping the stream.
  }
}

export function connectEventStream(options: ConnectEventStreamOptions): () => void {
  const url = options.url ?? '/api/v1/stream'
  const initialRetryMs = options.initialRetryMs ?? DEFAULT_INITIAL_RETRY_MS
  const maxRetryMs = options.maxRetryMs ?? DEFAULT_MAX_RETRY_MS
  const watchdogMs = options.watchdogMs ?? DEFAULT_WATCHDOG_MS

  let disposed = false
  let stoppedUnavailable = false
  let controller: AbortController | null = null
  let retryTimer: ReturnType<typeof setTimeout> | null = null
  let watchdogTimer: ReturnType<typeof setTimeout> | null = null
  let retryDelayMs = initialRetryMs
  let hasConnectedOnce = false

  const clearTimers = () => {
    if (retryTimer !== null) {
      clearTimeout(retryTimer)
      retryTimer = null
    }
    if (watchdogTimer !== null) {
      clearTimeout(watchdogTimer)
      watchdogTimer = null
    }
  }

  const abortActive = () => {
    clearTimers()
    if (controller) {
      controller.abort()
      controller = null
    }
  }

  const resetWatchdog = (activeController: AbortController) => {
    if (watchdogTimer !== null) clearTimeout(watchdogTimer)
    watchdogTimer = setTimeout(() => {
      if (disposed || controller !== activeController) return
      activeController.abort()
    }, watchdogMs)
  }

  const scheduleReconnect = () => {
    if (disposed || stoppedUnavailable) return
    if (typeof document !== 'undefined' && document.hidden) return
    clearTimers()
    options.onStatus('reconnecting')
    const jitter = Math.round(retryDelayMs * (0.85 + Math.random() * 0.3))
    const waitMs = Math.min(maxRetryMs, Math.max(250, jitter))
    retryDelayMs = Math.min(maxRetryMs, retryDelayMs * 2)
    retryTimer = setTimeout(() => {
      retryTimer = null
      void openStream()
    }, waitMs)
  }

  const openStream = async () => {
    if (disposed || stoppedUnavailable) return
    if (typeof document !== 'undefined' && document.hidden) {
      options.onStatus('idle')
      return
    }

    abortActive()
    const activeController = new AbortController()
    controller = activeController
    options.onStatus(hasConnectedOnce ? 'reconnecting' : 'connecting')

    const token = await ensureFreshAccessToken()
    if (disposed || controller !== activeController) return

    const headers: Record<string, string> = { Accept: 'text/event-stream' }
    if (token) {
      headers.Authorization = `Bearer ${token}`
    }

    try {
      const resp = await fetch(url, {
        method: 'GET',
        headers,
        credentials: 'same-origin',
        cache: 'no-store',
        signal: activeController.signal,
      })

      if (disposed || controller !== activeController) return

      if (resp.status === 401) {
        const latestToken = getAccessToken()
        if (latestToken && latestToken !== token) {
          retryDelayMs = initialRetryMs
          void openStream()
          return
        }
        const refreshed = await refreshSessionOnce()
        if (disposed || controller !== activeController) return
        if (refreshed) {
          retryDelayMs = initialRetryMs
          void openStream()
        } else {
          options.onStatus('idle')
        }
        return
      }

      if (resp.status === 403 || resp.status === 404) {
        stoppedUnavailable = true
        options.onStatus('unavailable')
        return
      }

      if (!resp.ok || !resp.body) {
        scheduleReconnect()
        return
      }

      const reader = resp.body.getReader()
      const decoder = new TextDecoder()
      let buffer = ''
      let currentEvent = ''
      let dataLines: string[] = []

      resetWatchdog(activeController)

      const handleFrame = (eventName: string, payload: Record<string, unknown>) => {
        resetWatchdog(activeController)
        if (eventName === 'connected') {
          hasConnectedOnce = true
          retryDelayMs = initialRetryMs
          options.onStatus('connected')
          options.onConnected?.(parseTopics(payload.topics))
          return
        }
        if (eventName === 'invalidate') {
          const topics = parseTopics(payload.topics)
          if (topics.length > 0) {
            options.onInvalidate(topics)
          }
        }
      }

      while (!disposed && controller === activeController) {
        const { value, done } = await reader.read()
        if (done) break
        resetWatchdog(activeController)
        buffer += decoder.decode(value, { stream: true })

        let newlineIdx = buffer.indexOf('\n')
        while (newlineIdx !== -1) {
          const rawLine = buffer.slice(0, newlineIdx)
          buffer = buffer.slice(newlineIdx + 1)
          const line = rawLine.endsWith('\r') ? rawLine.slice(0, -1) : rawLine

          if (line === '') {
            dispatchSSEFrame(currentEvent, dataLines, handleFrame)
            currentEvent = ''
            dataLines = []
          } else if (line.startsWith(':')) {
            // SSE comment keep-alive
          } else if (line.startsWith('event:')) {
            currentEvent = line.slice(6).trim()
          } else if (line.startsWith('data:')) {
            const val = line.slice(5)
            dataLines.push(val.startsWith(' ') ? val.slice(1) : val)
          }

          newlineIdx = buffer.indexOf('\n')
        }
      }

      if (!disposed && controller === activeController) {
        scheduleReconnect()
      }
    } catch {
      if (disposed || controller !== activeController) return
      scheduleReconnect()
    }
  }

  const unsubAuth = subscribeAuthChange((ev) => {
    if (disposed) return
    if (ev.type === 'logout' || ev.type === 'expired') {
      stoppedUnavailable = false
      hasConnectedOnce = false
      abortActive()
      options.onStatus('idle')
      return
    }
    if (ev.type === 'refreshed') {
      stoppedUnavailable = false
      retryDelayMs = initialRetryMs
      void openStream()
    }
  })

  const onVisibilityChange = () => {
    if (disposed || stoppedUnavailable) return
    if (document.hidden) {
      abortActive()
      options.onStatus('idle')
    } else {
      retryDelayMs = initialRetryMs
      void openStream()
    }
  }

  if (typeof document !== 'undefined') {
    document.addEventListener('visibilitychange', onVisibilityChange)
  }

  void openStream()

  return () => {
    disposed = true
    unsubAuth()
    if (typeof document !== 'undefined') {
      document.removeEventListener('visibilitychange', onVisibilityChange)
    }
    abortActive()
    options.onStatus('idle')
  }
}
