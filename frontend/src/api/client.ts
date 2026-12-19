import type { components } from './generated/schema'

export type HealthResponse = components['schemas']['HealthResponse']
export type ReadyResponse = components['schemas']['ReadyResponse']
export type OverviewResponse = components['schemas']['OverviewResponse']
export type AnalyticsResponse = components['schemas']['AnalyticsResponse']
export type AnalyticsSummary = components['schemas']['AnalyticsSummary']
export type AnalyticsTrendPoint = components['schemas']['AnalyticsTrendPoint']
export type RepoAnalytics = components['schemas']['RepoAnalytics']
export type EjectionReasonStat = components['schemas']['EjectionReasonStat']
export type EjectCategory = components['schemas']['EjectCategory']
export type WebhookTelemetry = components['schemas']['WebhookTelemetry']
export type EngineRuntimeStats = components['schemas']['EngineRuntimeStats']
export type DiagnosticBriefResponse = components['schemas']['DiagnosticBriefResponse']
export type DiagnosticRecommendation = components['schemas']['DiagnosticRecommendation']
export type QueueListResponse = components['schemas']['QueueListResponse']
export type QueueHistoryResponse = components['schemas']['QueueHistoryResponse']
export type QueueItemDiagnostics = components['schemas']['QueueItemDiagnostics']
export type QueueHistoryItem = components['schemas']['QueueHistoryItem']
export type RepoQueueView = components['schemas']['RepoQueueView']
export type ActiveBatchView = components['schemas']['ActiveBatchView']
export type QueueItem = components['schemas']['QueueItem']
export type QueueState = components['schemas']['QueueState']
export type GlobalPolicy = components['schemas']['GlobalPolicy']
export type RunnerPool = components['schemas']['RunnerPool']
export type RunnerPoolListResponse = components['schemas']['RunnerPoolListResponse']
export type RepoOverride = components['schemas']['RepoOverride']
export type RepoOverrideListResponse = components['schemas']['RepoOverrideListResponse']
export type RepoDiagnostic = components['schemas']['RepoDiagnostic']
export type RepoDiagnosticsListResponse = components['schemas']['RepoDiagnosticsListResponse']
export type AvailableRepo = components['schemas']['AvailableRepo']
export type AvailableReposResponse = components['schemas']['AvailableReposResponse']
export type LinkRepoRequest = components['schemas']['LinkRepoRequest']
export type LinkRepoResponse = components['schemas']['LinkRepoResponse']
export type SyncLabelsResponse = components['schemas']['SyncLabelsResponse']
export type AuditEvent = components['schemas']['AuditEvent']
export type AuditEventListResponse = components['schemas']['AuditEventListResponse']
export type AuthStatusResponse = components['schemas']['AuthStatusResponse']
export type LoginResponse = components['schemas']['LoginResponse']
export type UserRole = components['schemas']['UserRole']
export type UserProfile = components['schemas']['UserProfile']
export type UserListResponse = components['schemas']['UserListResponse']
export type UpdateUserRequest = components['schemas']['UpdateUserRequest']
export type AuthSessionView = components['schemas']['AuthSessionView']
export type AuthSessionListResponse = components['schemas']['AuthSessionListResponse']
export type CLIAuthMode = components['schemas']['CLIAuthMode']
export type CLIAuthRequestView = components['schemas']['CLIAuthRequestView']
export type CLIAuthApproveRequest = components['schemas']['CLIAuthApproveRequest']
export type CLIAuthApproveResponse = components['schemas']['CLIAuthApproveResponse']
export type CLIAuthDenyResponse = components['schemas']['CLIAuthDenyResponse']
export type PasskeyChallengeResponse = components['schemas']['PasskeyChallengeResponse']
export type PasskeyView = components['schemas']['PasskeyView']
export type PasskeyListResponse = components['schemas']['PasskeyListResponse']
export type APITokenView = components['schemas']['APITokenView']
export type APITokenListResponse = components['schemas']['APITokenListResponse']
export type CreateAPITokenRequest = components['schemas']['CreateAPITokenRequest']
export type CreateAPITokenResponse = components['schemas']['CreateAPITokenResponse']
export type ActionResult = components['schemas']['ActionResult']
export type UpdateInfoResponse = components['schemas']['UpdateInfoResponse']
export type UpdateOperationStatus = components['schemas']['UpdateOperationStatus']
export type UpdateCleanupSummary = components['schemas']['UpdateCleanupSummary']
export type UpdateOperationState = components['schemas']['UpdateOperationState']
export type ApplyUpdateRequest = components['schemas']['ApplyUpdateRequest']
export type SystemLogLevel = components['schemas']['SystemLogLevel']
export type SystemUpdateChannel = components['schemas']['SystemUpdateChannel']
export type NotifyEventType = components['schemas']['NotifyEventType']
export type SystemSettings = components['schemas']['SystemSettings']
export type SystemSettingsWrite = components['schemas']['SystemSettingsWrite']
export type SystemSettingsResponse = components['schemas']['SystemSettingsResponse']
export type SystemSettingsUpdateRequest = components['schemas']['SystemSettingsUpdateRequest']
export type ForgeProbeResponse = components['schemas']['ForgeProbeResponse']
export type SystemBackupResponse = components['schemas']['SystemBackupResponse']
export type NotifyTestResponse = components['schemas']['NotifyTestResponse']

export class ApiError extends Error {
  status: number
  code: string
  constructor(status: number, code: string, message: string) {
    super(message)
    this.status = status
    this.code = code
  }
}

export type AuthChangeEvent =
  | { type: 'refreshed'; data: LoginResponse }
  | { type: 'expired' }
  | { type: 'logout' }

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
type RefreshOutcome =
  | { status: 'ok'; data: LoginResponse | null }
  | { status: 'unauthorized'; data: null }
  | { status: 'transient_error'; data: null }

let inflightRefresh: Promise<RefreshOutcome> | null = null
let lastRemoteRefresh: { data: LoginResponse; receivedAt: number } | null = null

const authListeners = new Set<(event: AuthChangeEvent) => void>()

type BroadcastAuthMessage =
  | { type: 'refreshed'; data: LoginResponse; expiresAt: number }
  | { type: 'logout' }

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

async function parseResponse<T>(res: Response): Promise<T> {
  const text = await res.text()
  const parsed = text ? JSON.parse(text) : null
  if (!res.ok) {
    throw new ApiError(res.status, parsed?.code ?? 'http_error', parsed?.message ?? res.statusText)
  }
  return parsed as T
}

// Single-flight refresh coalesces concurrent 401s across requests and browser tabs
// so rotated refresh tokens are never replayed.
async function refreshSessionWithOutcome(): Promise<RefreshOutcome> {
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

async function request<T>(path: string, init?: RequestInit, allowRefresh = true): Promise<T> {
  const pathname = path.split('?')[0]
  const canRefresh = allowRefresh && !NO_AUTO_REFRESH_PATHS.has(pathname)

  // Pre-flight proactive refresh when access JWT is expiring within 30 seconds.
  if (canRefresh && memoryAccessToken && accessTokenExpiresAt > 0 && Date.now() >= accessTokenExpiresAt - 30_000) {
    await refreshSessionOnce()
  }

  const res = await rawFetch(path, init)
  if (res.status === 401 && canRefresh) {
    const refreshed = await refreshSessionOnce()
    if (refreshed?.access_token) {
      const retryRes = await rawFetch(path, init)
      return parseResponse<T>(retryRes)
    }
  }
  return parseResponse<T>(res)
}

export const api = {
  getHealth: () => request<HealthResponse>('/api/v1/health', undefined, false),
  getReady: () => request<ReadyResponse>('/api/v1/ready', undefined, false),
  getAuthStatus: async (): Promise<AuthStatusResponse> => {
    const status = await request<AuthStatusResponse>('/api/v1/auth/me', undefined, false)
    if (status.auth_required && !status.authenticated) {
      const outcome = await refreshSessionWithOutcome()
      if (outcome.status === 'ok' && outcome.data?.authenticated) {
        return {
          auth_required: outcome.data.auth_required,
          authenticated: outcome.data.authenticated,
          oauth_forge_enabled: status.oauth_forge_enabled,
          forge_type: status.forge_type,
          admin_token_enabled: status.admin_token_enabled,
          passkey_enabled: status.passkey_enabled,
          passkey_available: status.passkey_available,
          user: outcome.data.user,
          capabilities: outcome.data.capabilities,
        }
      }
      if (outcome.status === 'transient_error' && memoryAccessToken) {
        throw new ApiError(503, 'transient_refresh_error', 'Session refresh temporarily unavailable')
      }
    }
    return status
  },
  login: async (token: string): Promise<LoginResponse> => {
    const res = await request<LoginResponse>(
      '/api/v1/auth/login',
      {
        method: 'POST',
        body: JSON.stringify({ token }),
      },
      false,
    )
    applyAccessToken(res.access_token || null, res.expires_in)
    if (res.access_token) {
      broadcastAuthMessage({ type: 'refreshed', data: res, expiresAt: accessTokenExpiresAt })
      emitAuthChange({ type: 'refreshed', data: res })
    }
    return res
  },
  logout: async (): Promise<ActionResult> => {
    try {
      return await request<ActionResult>('/api/v1/auth/logout', { method: 'POST' }, false)
    } finally {
      lastRemoteRefresh = null
      applyAccessToken(null)
      broadcastAuthMessage({ type: 'logout' })
      emitAuthChange({ type: 'logout' })
    }
  },
  listAuthSessions: () => request<AuthSessionListResponse>('/api/v1/auth/sessions'),
  revokeAuthSession: (familyId: string) =>
    request<ActionResult>(`/api/v1/auth/sessions/${encodeURIComponent(familyId)}`, { method: 'DELETE' }),
  getCLIAuthRequest: (id: string) =>
    request<CLIAuthRequestView>(`/api/v1/auth/cli/requests/${encodeURIComponent(id)}`),
  approveCLIAuthRequest: (id: string, body: CLIAuthApproveRequest) =>
    request<CLIAuthApproveResponse>(`/api/v1/auth/cli/requests/${encodeURIComponent(id)}/approve`, {
      method: 'POST',
      body: JSON.stringify(body),
    }),
  denyCLIAuthRequest: (id: string) =>
    request<CLIAuthDenyResponse>(`/api/v1/auth/cli/requests/${encodeURIComponent(id)}/deny`, {
      method: 'POST',
    }),
  beginPasskeyLogin: () =>
    request<PasskeyChallengeResponse>('/api/v1/auth/passkeys/login/begin', { method: 'POST' }, false),
  finishPasskeyLogin: async (challengeId: string, credential: Record<string, unknown>): Promise<LoginResponse> => {
    const res = await request<LoginResponse>(
      '/api/v1/auth/passkeys/login/finish',
      {
        method: 'POST',
        body: JSON.stringify({ challenge_id: challengeId, credential }),
      },
      false,
    )
    applyAccessToken(res.access_token || null, res.expires_in)
    if (res.access_token) {
      broadcastAuthMessage({ type: 'refreshed', data: res, expiresAt: accessTokenExpiresAt })
      emitAuthChange({ type: 'refreshed', data: res })
    }
    return res
  },
  listPasskeys: () => request<PasskeyListResponse>('/api/v1/auth/passkeys'),
  beginPasskeyRegistration: () =>
    request<PasskeyChallengeResponse>('/api/v1/auth/passkeys/register/begin', { method: 'POST' }),
  finishPasskeyRegistration: (challengeId: string, name: string, credential: Record<string, unknown>) =>
    request<PasskeyView>('/api/v1/auth/passkeys/register/finish', {
      method: 'POST',
      body: JSON.stringify({ challenge_id: challengeId, name, credential }),
    }),
  renamePasskey: (id: number, name: string) =>
    request<PasskeyView>(`/api/v1/auth/passkeys/${id}`, {
      method: 'PATCH',
      body: JSON.stringify({ name }),
    }),
  deletePasskey: (id: number) =>
    request<ActionResult>(`/api/v1/auth/passkeys/${id}`, { method: 'DELETE' }),
  listAPITokens: () => request<APITokenListResponse>('/api/v1/auth/tokens'),
  createAPIToken: (body: CreateAPITokenRequest) =>
    request<CreateAPITokenResponse>('/api/v1/auth/tokens', {
      method: 'POST',
      body: JSON.stringify(body),
    }),
  revokeAPIToken: (id: number) =>
    request<ActionResult>(`/api/v1/auth/tokens/${id}`, { method: 'DELETE' }),
  listUsers: () => request<UserListResponse>('/api/v1/users'),
  updateUser: (id: number, body: UpdateUserRequest) =>
    request<UserProfile>(`/api/v1/users/${id}`, {
      method: 'PATCH',
      body: JSON.stringify(body),
    }),

  getDiagnosticBrief: (params?: { window?: '24h' | '7d' | '30d' | 'all'; repo?: string }) => {
    const qs = new URLSearchParams()
    if (params?.window) qs.set('window', params.window)
    if (params?.repo) qs.set('repo', params.repo)
    const suffix = qs.toString() ? `?${qs.toString()}` : ''
    return request<DiagnosticBriefResponse>(`/api/v1/diagnostics/brief${suffix}`)
  },
  getOverview: () => request<OverviewResponse>('/api/v1/overview'),
  getAnalytics: (params?: { window?: '24h' | '7d' | '30d' | 'all'; repo?: string; tzOffsetMin?: number }) => {
    const qs = new URLSearchParams()
    if (params?.window) qs.set('window', params.window)
    if (params?.repo) qs.set('repo', params.repo)
    if (params?.tzOffsetMin !== undefined) qs.set('tz_offset_min', String(params.tzOffsetMin))
    const suffix = qs.toString() ? `?${qs.toString()}` : ''
    return request<AnalyticsResponse>(`/api/v1/analytics${suffix}`)
  },
  listQueues: () => request<QueueListResponse>('/api/v1/queues'),
  getQueueItemDiagnostics: (owner: string, repo: string, pr: number, attemptId?: number, signal?: AbortSignal) =>
    request<QueueItemDiagnostics>(
      `/api/v1/queues/${encodeURIComponent(owner)}/${encodeURIComponent(repo)}/items/${pr}/diagnostics${attemptId === undefined ? '' : `?attempt_id=${attemptId}`}`,
      { signal },
    ),
  listQueueHistory: (params?: { repo?: string; state?: string; limit?: number; offset?: number }) => {
    const qs = new URLSearchParams()
    if (params?.repo) qs.set('repo', params.repo)
    if (params?.state) qs.set('state', params.state)
    if (params?.limit) qs.set('limit', String(params.limit))
    if (params?.offset) qs.set('offset', String(params.offset))
    const suffix = qs.toString() ? `?${qs.toString()}` : ''
    return request<QueueHistoryResponse>(`/api/v1/queues/history${suffix}`)
  },
  reconcileAll: () =>
    request<ActionResult>('/api/v1/queues/reconcile-all', {
      method: 'POST',
    }),
  reconcileRepo: (owner: string, repo: string) =>
    request<ActionResult>(`/api/v1/queues/${encodeURIComponent(owner)}/${encodeURIComponent(repo)}/reconcile`, {
      method: 'POST',
    }),
  pauseRepo: (owner: string, repo: string) =>
    request<ActionResult>(`/api/v1/queues/${encodeURIComponent(owner)}/${encodeURIComponent(repo)}/pause`, {
      method: 'POST',
    }),
  resumeRepo: (owner: string, repo: string) =>
    request<ActionResult>(`/api/v1/queues/${encodeURIComponent(owner)}/${encodeURIComponent(repo)}/resume`, {
      method: 'POST',
    }),
  abortRepoBatch: (owner: string, repo: string) =>
    request<ActionResult>(`/api/v1/queues/${encodeURIComponent(owner)}/${encodeURIComponent(repo)}/batch/abort`, {
      method: 'POST',
    }),
  ejectItem: (owner: string, repo: string, pr: number, reason?: string) =>
    request<ActionResult>(
      `/api/v1/queues/${encodeURIComponent(owner)}/${encodeURIComponent(repo)}/items/${pr}/eject`,
      { method: 'POST', body: JSON.stringify({ reason }) },
    ),
  promoteItem: (owner: string, repo: string, pr: number) =>
    request<ActionResult>(
      `/api/v1/queues/${encodeURIComponent(owner)}/${encodeURIComponent(repo)}/items/${pr}/promote`,
      { method: 'POST' },
    ),
  retryItem: (owner: string, repo: string, pr: number) =>
    request<ActionResult>(
      `/api/v1/queues/${encodeURIComponent(owner)}/${encodeURIComponent(repo)}/items/${pr}/retry`,
      { method: 'POST' },
    ),

  getGlobalPolicy: () => request<GlobalPolicy>('/api/v1/policies/global'),
  updateGlobalPolicy: (policy: GlobalPolicy) =>
    request<GlobalPolicy>('/api/v1/policies/global', {
      method: 'PUT',
      body: JSON.stringify(policy),
    }),
  listPools: () => request<RunnerPoolListResponse>('/api/v1/policies/pools'),
  upsertPool: (pool: RunnerPool) =>
    request<RunnerPool>(`/api/v1/policies/pools/${encodeURIComponent(pool.name)}`, {
      method: 'PUT',
      body: JSON.stringify(pool),
    }),
  deletePool: (name: string) =>
    request<ActionResult>(`/api/v1/policies/pools/${encodeURIComponent(name)}`, {
      method: 'DELETE',
    }),
  listRepoOverrides: () => request<RepoOverrideListResponse>('/api/v1/policies/repos'),
  upsertRepoOverride: (owner: string, repo: string, ov: RepoOverride) =>
    request<RepoOverride>(
      `/api/v1/policies/repos/${encodeURIComponent(owner)}/${encodeURIComponent(repo)}`,
      { method: 'PUT', body: JSON.stringify(ov) },
    ),
  deleteRepoOverride: (owner: string, repo: string) =>
    request<ActionResult>(
      `/api/v1/policies/repos/${encodeURIComponent(owner)}/${encodeURIComponent(repo)}`,
      { method: 'DELETE' },
    ),

  listRepos: () => request<RepoDiagnosticsListResponse>('/api/v1/repos'),
  listAvailableRepos: (q?: string) => {
    const qs = new URLSearchParams()
    if (q && q.trim()) qs.set('q', q.trim())
    const suffix = qs.toString() ? `?${qs.toString()}` : ''
    return request<AvailableReposResponse>(`/api/v1/repos/available${suffix}`)
  },
  linkRepo: (owner: string, repo: string, body: LinkRepoRequest = {}) =>
    request<LinkRepoResponse>(
      `/api/v1/repos/${encodeURIComponent(owner)}/${encodeURIComponent(repo)}/link`,
      { method: 'POST', body: JSON.stringify(body) },
    ),
  unlinkRepo: (owner: string, repo: string) =>
    request<ActionResult>(
      `/api/v1/repos/${encodeURIComponent(owner)}/${encodeURIComponent(repo)}/link`,
      { method: 'DELETE' },
    ),
  syncRepoLabels: (owner: string, repo: string) =>
    request<SyncLabelsResponse>(
      `/api/v1/repos/${encodeURIComponent(owner)}/${encodeURIComponent(repo)}/sync-labels`,
      { method: 'POST' },
    ),
  enableRepoBatchPrerequisites: (owner: string, repo: string) =>
    request<ActionResult>(
      `/api/v1/repos/${encodeURIComponent(owner)}/${encodeURIComponent(repo)}/enable-batch-prerequisites`,
      { method: 'POST' },
    ),

  listEvents: (params?: { repo?: string; pr?: number; kind?: string; limit?: number; offset?: number }) => {
    const qs = new URLSearchParams()
    if (params?.repo) qs.set('repo', params.repo)
    if (params?.pr) qs.set('pr', String(params.pr))
    if (params?.kind) qs.set('kind', params.kind)
    if (params?.limit) qs.set('limit', String(params.limit))
    if (params?.offset) qs.set('offset', String(params.offset))
    const suffix = qs.toString() ? `?${qs.toString()}` : ''
    return request<AuditEventListResponse>(`/api/v1/events${suffix}`)
  },

  getSystemUpdate: () => request<UpdateInfoResponse>('/api/v1/system/update'),
  checkSystemUpdate: () => request<UpdateInfoResponse>('/api/v1/system/update/check', { method: 'POST' }),
  applySystemUpdate: (body: ApplyUpdateRequest) =>
    request<UpdateOperationStatus>('/api/v1/system/update/apply', {
      method: 'POST',
      body: JSON.stringify(body),
    }),
  getSystemUpdateStatus: () => request<UpdateOperationStatus>('/api/v1/system/update/status'),
  getSystemSettings: () => request<SystemSettingsResponse>('/api/v1/system/settings'),
  updateSystemSettings: (body: SystemSettingsUpdateRequest) =>
    request<SystemSettingsResponse>('/api/v1/system/settings', {
      method: 'PUT',
      body: JSON.stringify(body),
    }),
  probeForgeConnection: () => request<ForgeProbeResponse>('/api/v1/system/settings/probe-forge', { method: 'POST' }),
  createSystemBackup: () => request<SystemBackupResponse>('/api/v1/system/settings/backup', { method: 'POST' }),
  sendTestNotification: () => request<NotifyTestResponse>('/api/v1/system/settings/notify/test', { method: 'POST' }),
}
