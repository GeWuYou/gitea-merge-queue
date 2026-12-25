import { parseResponse } from './clientError'
import type { LoginResponse } from './types'

export type AuthChangeEvent = { type: 'refreshed'; data: LoginResponse } | { type: 'expired' } | { type: 'logout' }

const NO_AUTO_REFRESH_PATHS = new Set([
  '/api/v1/auth/login',
  '/api/v1/auth/refresh',
  '/api/v1/auth/logout',
  '/api/v1/auth/me',
  '/api/v1/auth/passkeys/login/begin',
  '/api/v1/auth/passkeys/login/finish',
])

// Short-lived Access JWT is held strictly in memory (never localStorage/sessionStorage).
let memoryAccessToken: string | null = null
let accessTokenExpiresAt = 0
let refreshTimer: number | null = null

export type RefreshOutcome =
  | { status: 'ok'; data: LoginResponse | null }
  | { status: 'unauthorized'; data: null }
  | { status: 'transient_error'; data: null }

let inflightRefresh: Promise<RefreshOutcome> | null = null
let lastRemoteRefresh: { data: LoginResponse; receivedAt: number } | null = null

const authListeners = new Set<(event: AuthChangeEvent) => void>()

type BroadcastAuthMessage = { type: 'refreshed'; data: LoginResponse; expiresAt: number } | { type: 'logout' }

let authChannel: BroadcastChannel | null = null

function ensureAuthChannel(): BroadcastChannel | null {
  if (authChannel || typeof BroadcastChannel === 'undefined') {
    return authChannel
  }
  try {
    authChannel = new BroadcastChannel('mq-auth')
    authChannel.onmessage = (event: MessageEvent<BroadcastAuthMessage>) => {
      const msg = event.data
      if (!msg || typeof msg !== 'object') return
      if (msg.type === 'refreshed' && msg.data?.access_token) {
        lastRemoteRefresh = { data: msg.data, receivedAt: Date.now() }
        applyAccessToken(msg.data.access_token, msg.data.expires_in, msg.expiresAt)
        emitAuthChange({ type: 'refreshed', data: msg.data })
      } else if (msg.type === 'logout') {
        lastRemoteRefresh = null
        applyAccessToken(null)
        emitAuthChange({ type: 'logout' })
      }
    }
  } catch {
    authChannel = null
  }
  return authChannel
}

function broadcastAuthMessage(msg: BroadcastAuthMessage) {
  try {
    ensureAuthChannel()?.postMessage(msg)
  } catch {
    // Ignore cross-tab broadcast errors in restricted environments.
  }
}

function emitAuthChange(event: AuthChangeEvent) {
  for (const listener of authListeners) {
    try {
      listener(event)
    } catch {
      // Keep auth dispatch isolated from listener errors.
    }
  }
}

export function subscribeAuthChange(listener: (event: AuthChangeEvent) => void): () => void {
  ensureAuthChannel()
  authListeners.add(listener)
  return () => {
    authListeners.delete(listener)
  }
}

function parseJwtExpiryMs(token: string): number {
  const parts = token.split('.')
  if (parts.length !== 3) return 0
  try {
    const normalized = parts[1].replace(/-/g, '+').replace(/_/g, '/')
    const padded = normalized.padEnd(Math.ceil(normalized.length / 4) * 4, '=')
    const decoded = atob(padded)
    const payload = JSON.parse(decoded) as { exp?: number }
    if (typeof payload.exp === 'number' && Number.isFinite(payload.exp)) {
      return payload.exp * 1000
    }
  } catch {
    // Non-JWT or test token string.
  }
  return 0
}

function clearProactiveRefreshTimer() {
  if (refreshTimer !== null && typeof window !== 'undefined') {
    window.clearTimeout(refreshTimer)
    refreshTimer = null
  }
}

function scheduleProactiveRefresh() {
  clearProactiveRefreshTimer()
  if (typeof window === 'undefined' || !memoryAccessToken || accessTokenExpiresAt <= 0) {
    return
  }
  const remainingMs = accessTokenExpiresAt - Date.now()
  if (remainingMs <= 65_000) {
    return
  }
  const delayMs = Math.max(5_000, remainingMs - 60_000)
  refreshTimer = window.setTimeout(() => {
    refreshTimer = null
    if (memoryAccessToken) {
      void refreshSessionOnce()
    }
  }, delayMs)
}

function applyAccessToken(token: string | null, expiresInSec?: number, explicitExpiresAt?: number) {
  clearProactiveRefreshTimer()
  const cleaned = token && token.trim() ? token.trim() : null
  memoryAccessToken = cleaned
  if (!cleaned) {
    accessTokenExpiresAt = 0
    return
  }
  if (explicitExpiresAt && explicitExpiresAt > 0) {
    accessTokenExpiresAt = explicitExpiresAt
  } else if (expiresInSec && expiresInSec > 0) {
    accessTokenExpiresAt = Date.now() + expiresInSec * 1000
  } else {
    accessTokenExpiresAt = parseJwtExpiryMs(cleaned)
  }
  scheduleProactiveRefresh()
}

export function setAccessToken(token: string | null, expiresInSec?: number) {
  if (!token) {
    lastRemoteRefresh = null
  }
  applyAccessToken(token, expiresInSec)
}

export function getAccessToken(): string | null {
  return memoryAccessToken
}

export function applyLoginSession(res: LoginResponse) {
  applyAccessToken(res.access_token || null, res.expires_in)
  if (res.access_token) {
    broadcastAuthMessage({ type: 'refreshed', data: res, expiresAt: accessTokenExpiresAt })
    emitAuthChange({ type: 'refreshed', data: res })
  }
}

export function clearLoginSession() {
  lastRemoteRefresh = null
  applyAccessToken(null)
  broadcastAuthMessage({ type: 'logout' })
  emitAuthChange({ type: 'logout' })
}

async function withRefreshLock<T>(fn: () => Promise<T>): Promise<T> {
  if (typeof navigator !== 'undefined' && navigator.locks && typeof navigator.locks.request === 'function') {
    return navigator.locks.request('mq-auth-refresh', fn)
  }
  return fn()
}

async function rawFetch(path: string, init?: RequestInit): Promise<Response> {
  const headers: Record<string, string> = {
    'Content-Type': 'application/json',
    ...((init?.headers as Record<string, string> | undefined) ?? {}),
  }
  if (memoryAccessToken && !headers.Authorization) {
    headers.Authorization = `Bearer ${memoryAccessToken}`
  }
  return fetch(path, {
    credentials: 'include',
    ...init,
    headers,
  })
}

// Single-flight refresh coalesces concurrent 401s across requests and browser tabs
// so rotated refresh tokens are never replayed.
export async function refreshSessionWithOutcome(): Promise<RefreshOutcome> {
  ensureAuthChannel()
  if (inflightRefresh) {
    return inflightRefresh
  }
  const startedAt = Date.now()
  inflightRefresh = withRefreshLock<RefreshOutcome>(async () => {
    // If a sibling tab already completed a refresh while we waited for the lock, reuse it.
    if (
      lastRemoteRefresh &&
      lastRemoteRefresh.receivedAt >= startedAt - 500 &&
      memoryAccessToken &&
      accessTokenExpiresAt > Date.now() + 60_000
    ) {
      return { status: 'ok', data: lastRemoteRefresh.data }
    }
    try {
      const res = await fetch('/api/v1/auth/refresh', {
        method: 'POST',
        credentials: 'include',
        headers: { 'Content-Type': 'application/json' },
      })
      if (res.status === 401 || res.status === 403) {
        lastRemoteRefresh = null
        applyAccessToken(null)
        emitAuthChange({ type: 'expired' })
        return { status: 'unauthorized', data: null }
      }
      if (!res.ok) {
        // Transient 5xx / 429 error: keep current session state intact instead of logging out.
        return { status: 'transient_error', data: null }
      }
      const raw = await res.text()
      const data = raw ? (JSON.parse(raw) as LoginResponse) : null
      if (data?.access_token) {
        applyAccessToken(data.access_token, data.expires_in)
        broadcastAuthMessage({ type: 'refreshed', data, expiresAt: accessTokenExpiresAt })
        emitAuthChange({ type: 'refreshed', data })
      }
      return { status: 'ok', data }
    } catch {
      // Transient network error: preserve existing state and let subsequent retries recover.
      return { status: 'transient_error', data: null }
    }
  }).finally(() => {
    inflightRefresh = null
  })
  return inflightRefresh
}

export async function refreshSessionOnce(): Promise<LoginResponse | null> {
  const outcome = await refreshSessionWithOutcome()
  return outcome.status === 'ok' ? outcome.data : null
}

// Proactively refreshes the in-memory access JWT when it is expired or expiring within 30s
// so callers (REST requests and SSE streams) avoid unnecessary 401 round-trips after tab wake-up.
export async function ensureFreshAccessToken(): Promise<string | null> {
  if (memoryAccessToken && accessTokenExpiresAt > 0 && Date.now() >= accessTokenExpiresAt - 30_000) {
    await refreshSessionOnce()
  }
  return memoryAccessToken
}

export async function request<T>(path: string, init?: RequestInit, allowRefresh = true): Promise<T> {
  const pathname = path.split('?')[0]
  const canRefresh = allowRefresh && !NO_AUTO_REFRESH_PATHS.has(pathname)

  if (canRefresh) {
    await ensureFreshAccessToken()
  }

  const sentToken = memoryAccessToken
  const res = await rawFetch(path, init)
  if (res.status === 401 && canRefresh) {
    // If a sibling request or tab already rotated the token while our request was in flight,
    // retry directly with the fresh token instead of triggering a second refresh rotation.
    if (memoryAccessToken && memoryAccessToken !== sentToken) {
      const retryRes = await rawFetch(path, init)
      return parseResponse<T>(retryRes)
    }
    const refreshed = await refreshSessionOnce()
    if (refreshed?.access_token) {
      const retryRes = await rawFetch(path, init)
      return parseResponse<T>(retryRes)
    }
  }
  return parseResponse<T>(res)
}

export function buildQuery(params?: Record<string, string | number | undefined>): string {
  const qs = new URLSearchParams()
  for (const [k, v] of Object.entries(params ?? {})) {
    if (v !== undefined && v !== '') qs.set(k, String(v))
  }
  const s = qs.toString()
  return s ? `?${s}` : ''
}
