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
export type QueueListResponse = components['schemas']['QueueListResponse']
export type QueueHistoryResponse = components['schemas']['QueueHistoryResponse']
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
export type APITokenView = components['schemas']['APITokenView']
export type APITokenListResponse = components['schemas']['APITokenListResponse']
export type CreateAPITokenRequest = components['schemas']['CreateAPITokenRequest']
export type CreateAPITokenResponse = components['schemas']['CreateAPITokenResponse']
export type ActionResult = components['schemas']['ActionResult']
export type UpdateInfoResponse = components['schemas']['UpdateInfoResponse']
export type UpdateOperationStatus = components['schemas']['UpdateOperationStatus']
export type UpdateOperationState = components['schemas']['UpdateOperationState']
export type ApplyUpdateRequest = components['schemas']['ApplyUpdateRequest']

export class ApiError extends Error {
  status: number
  code: string
  constructor(status: number, code: string, message: string) {
    super(message)
    this.status = status
    this.code = code
  }
}

// Short-lived Access JWT is held strictly in memory (never localStorage/sessionStorage).
let memoryAccessToken: string | null = null
let inflightRefresh: Promise<LoginResponse | null> | null = null

export function setAccessToken(token: string | null) {
  memoryAccessToken = token && token.trim() ? token.trim() : null
}

export function getAccessToken(): string | null {
  return memoryAccessToken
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

// Single-flight refresh coalesces concurrent 401s so rotated refresh tokens are never replayed.
export async function refreshSessionOnce(): Promise<LoginResponse | null> {
  if (inflightRefresh) {
    return inflightRefresh
  }
  inflightRefresh = (async () => {
    try {
      const res = await fetch('/api/v1/auth/refresh', {
        method: 'POST',
        credentials: 'include',
        headers: { 'Content-Type': 'application/json' },
      })
      if (!res.ok) {
        setAccessToken(null)
        return null
      }
      const raw = await res.text()
      const data = raw ? (JSON.parse(raw) as LoginResponse) : null
      setAccessToken(data?.access_token || null)
      return data
    } catch {
      setAccessToken(null)
      return null
    } finally {
      inflightRefresh = null
    }
  })()
  return inflightRefresh
}

async function request<T>(path: string, init?: RequestInit, allowRefresh = true): Promise<T> {
  const res = await rawFetch(path, init)
  if (res.status === 401 && allowRefresh && !path.startsWith('/api/v1/auth/')) {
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
    if (status.auth_required && !status.authenticated && !memoryAccessToken) {
      const refreshed = await refreshSessionOnce()
      if (refreshed?.authenticated) {
        return {
          auth_required: refreshed.auth_required,
          authenticated: refreshed.authenticated,
          oauth_gitea_enabled: status.oauth_gitea_enabled,
          admin_token_enabled: status.admin_token_enabled,
          user: refreshed.user,
          capabilities: refreshed.capabilities,
        }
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
    setAccessToken(res.access_token || null)
    return res
  },
  logout: async (): Promise<ActionResult> => {
    try {
      return await request<ActionResult>('/api/v1/auth/logout', { method: 'POST' }, false)
    } finally {
      setAccessToken(null)
    }
  },
  listAuthSessions: () => request<AuthSessionListResponse>('/api/v1/auth/sessions'),
  revokeAuthSession: (familyId: string) =>
    request<ActionResult>(`/api/v1/auth/sessions/${encodeURIComponent(familyId)}`, { method: 'DELETE' }),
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
}
