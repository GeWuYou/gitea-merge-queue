import type { components } from './generated/schema'

export type HealthResponse = components['schemas']['HealthResponse']
export type ReadyResponse = components['schemas']['ReadyResponse']
export type OverviewResponse = components['schemas']['OverviewResponse']
export type QueueListResponse = components['schemas']['QueueListResponse']
export type RepoQueueView = components['schemas']['RepoQueueView']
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

async function request<T>(path: string, init?: RequestInit): Promise<T> {
  const res = await fetch(path, {
    credentials: 'include',
    headers: {
      'Content-Type': 'application/json',
      ...(init?.headers ?? {}),
    },
    ...init,
  })
  const text = await res.text()
  const parsed = text ? JSON.parse(text) : null
  if (!res.ok) {
    throw new ApiError(res.status, parsed?.code ?? 'http_error', parsed?.message ?? res.statusText)
  }
  return parsed as T
}

export const api = {
  getHealth: () => request<HealthResponse>('/api/v1/health'),
  getReady: () => request<ReadyResponse>('/api/v1/ready'),
  getAuthStatus: () => request<AuthStatusResponse>('/api/v1/auth/me'),
  login: (token: string) =>
    request<AuthStatusResponse>('/api/v1/auth/login', {
      method: 'POST',
      body: JSON.stringify({ token }),
    }),
  logout: () => request<ActionResult>('/api/v1/auth/logout', { method: 'POST' }),

  getOverview: () => request<OverviewResponse>('/api/v1/overview'),
  listQueues: () => request<QueueListResponse>('/api/v1/queues'),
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

  listEvents: (params?: { repo?: string; kind?: string; limit?: number; offset?: number }) => {
    const qs = new URLSearchParams()
    if (params?.repo) qs.set('repo', params.repo)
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
