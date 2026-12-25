import {
  applyLoginSession,
  buildQuery,
  clearLoginSession,
  getAccessToken,
  refreshSessionWithOutcome,
  request,
} from './authSession'
import { ApiError } from './clientError'
import type {
  ActionResult,
  AnalyticsResponse,
  APITokenListResponse,
  ApplyUpdateRequest,
  AuditEventListResponse,
  AuthSessionListResponse,
  AuthStatusResponse,
  AvailableReposResponse,
  CLIAuthApproveRequest,
  CLIAuthApproveResponse,
  CLIAuthDenyResponse,
  CLIAuthRequestView,
  CreateAPITokenRequest,
  CreateAPITokenResponse,
  CreateRoleRequest,
  DiagnosticBriefResponse,
  DiagnosticsBundleRequest,
  DiagnosticsBundleResponse,
  FlakyJobsResponse,
  ForgeProbeResponse,
  GlobalPolicy,
  HealthResponse,
  LinkRepoRequest,
  LinkRepoResponse,
  LoginResponse,
  NotificationChannel,
  NotificationChannelListResponse,
  NotificationChannelRequest,
  NotificationChannelTestResponse,
  NotificationDeliveryListResponse,
  NotificationDeliveryStatus,
  NotifyTestResponse,
  OverviewResponse,
  PasskeyChallengeResponse,
  PasskeyListResponse,
  PasskeyView,
  PermissionListResponse,
  PolicySimulateRequest,
  PolicySimulationResponse,
  QueueHistoryResponse,
  QueueItemDiagnostics,
  QueueListResponse,
  ReadyResponse,
  RepoDiagnosticsListResponse,
  RepoOverride,
  RepoOverrideListResponse,
  RoleListResponse,
  RoleRecord,
  RunnerPool,
  RunnerPoolListResponse,
  RunnerTopologyResponse,
  SecurityAuditCategory,
  SecurityAuditListResponse,
  SecurityAuditResult,
  SetRolePermissionsRequest,
  SyncLabelsResponse,
  SystemBackupListResponse,
  SystemBackupResponse,
  SystemSettingsResponse,
  SystemSettingsUpdateRequest,
  UpdateInfoResponse,
  UpdateOperationStatus,
  UpdateRoleRequest,
  UpdateUserRequest,
  UserListResponse,
  UserProfile,
  WebhookDeliveryDetail,
  WebhookDeliveryListResponse,
} from './types'

export * from './types'
export { ApiError, resolveApiErrorMessage, type ApiErrorDetail } from './clientError'
export { isBusinessId } from '@/platform/businessId'
export {
  ensureFreshAccessToken,
  getAccessToken,
  refreshSessionOnce,
  request,
  setAccessToken,
  subscribeAuthChange,
  type AuthChangeEvent,
} from './authSession'

export function fetchPermissions() {
  return request<PermissionListResponse>('/api/v1/permissions')
}

export function fetchRoles() {
  return request<RoleListResponse>('/api/v1/roles')
}

export function createRole(body: CreateRoleRequest) {
  return request<RoleRecord>('/api/v1/roles', {
    method: 'POST',
    body: JSON.stringify(body),
  })
}

export function updateRole(id: string, body: UpdateRoleRequest) {
  return request<RoleRecord>(`/api/v1/roles/${encodeURIComponent(id)}`, {
    method: 'PATCH',
    body: JSON.stringify(body),
  })
}

export function deleteRole(id: string) {
  return request<ActionResult>(`/api/v1/roles/${encodeURIComponent(id)}`, {
    method: 'DELETE',
  })
}

export function setRolePermissions(id: string, permissions: string[]) {
  const payload: SetRolePermissionsRequest = { permissions }
  return request<RoleRecord>(`/api/v1/roles/${encodeURIComponent(id)}/permissions`, {
    method: 'PUT',
    body: JSON.stringify(payload),
  })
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
      if (outcome.status === 'transient_error' && getAccessToken()) {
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
    applyLoginSession(res)
    return res
  },
  logout: async (): Promise<ActionResult> => {
    try {
      return await request<ActionResult>('/api/v1/auth/logout', { method: 'POST' }, false)
    } finally {
      clearLoginSession()
    }
  },
  listAuthSessions: () => request<AuthSessionListResponse>('/api/v1/auth/sessions'),
  revokeAuthSession: (familyId: string) =>
    request<ActionResult>(`/api/v1/auth/sessions/${encodeURIComponent(familyId)}`, { method: 'DELETE' }),
  getCLIAuthRequest: (id: string) => request<CLIAuthRequestView>(`/api/v1/auth/cli/requests/${encodeURIComponent(id)}`),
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
    applyLoginSession(res)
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
  renamePasskey: (id: string, name: string) =>
    request<PasskeyView>(`/api/v1/auth/passkeys/${encodeURIComponent(id)}`, {
      method: 'PATCH',
      body: JSON.stringify({ name }),
    }),
  deletePasskey: (id: string) =>
    request<ActionResult>(`/api/v1/auth/passkeys/${encodeURIComponent(id)}`, { method: 'DELETE' }),
  listAPITokens: () => request<APITokenListResponse>('/api/v1/auth/tokens'),
  createAPIToken: (body: CreateAPITokenRequest) =>
    request<CreateAPITokenResponse>('/api/v1/auth/tokens', {
      method: 'POST',
      body: JSON.stringify(body),
    }),
  revokeAPIToken: (id: string) =>
    request<ActionResult>(`/api/v1/auth/tokens/${encodeURIComponent(id)}`, { method: 'DELETE' }),
  rotateAPIToken: (id: string) =>
    request<CreateAPITokenResponse>(`/api/v1/auth/tokens/${encodeURIComponent(id)}/rotate`, { method: 'POST' }),
  listUsers: () => request<UserListResponse>('/api/v1/users'),
  updateUser: (id: string, body: UpdateUserRequest) =>
    request<UserProfile>(`/api/v1/users/${encodeURIComponent(id)}`, {
      method: 'PATCH',
      body: JSON.stringify(body),
    }),
  fetchPermissions,
  fetchRoles,
  createRole,
  updateRole,
  deleteRole,
  setRolePermissions,

  getDiagnosticBrief: (params?: { window?: '24h' | '7d' | '30d' | 'all'; repo?: string }) =>
    request<DiagnosticBriefResponse>(`/api/v1/diagnostics/brief${buildQuery(params)}`),
  createDiagnosticsBundle: (body?: DiagnosticsBundleRequest) =>
    request<DiagnosticsBundleResponse>('/api/v1/diagnostics/bundle', {
      method: 'POST',
      body: JSON.stringify(body ?? {}),
    }),
  getFlakyJobs: (params?: { window?: string; repo?: string; limit?: number }) =>
    request<FlakyJobsResponse>(`/api/v1/analytics/flaky-jobs${buildQuery(params)}`),
  listWebhookDeliveries: (params?: {
    repo?: string
    event?: string
    outcome?: string
    limit?: number
    offset?: number
  }) => request<WebhookDeliveryListResponse>(`/api/v1/webhooks/deliveries${buildQuery(params)}`),
  getWebhookDelivery: (id: number) => request<WebhookDeliveryDetail>(`/api/v1/webhooks/deliveries/${id}`),
  replayWebhookDelivery: (id: number) =>
    request<ActionResult>(`/api/v1/webhooks/deliveries/${id}/replay`, { method: 'POST' }),
  getOverview: () => request<OverviewResponse>('/api/v1/overview'),
  listRunners: () => request<RunnerTopologyResponse>('/api/v1/runners'),
  getAnalytics: (params?: { window?: '24h' | '7d' | '30d' | 'all'; repo?: string; tzOffsetMin?: number }) =>
    request<AnalyticsResponse>(
      `/api/v1/analytics${buildQuery({ window: params?.window, repo: params?.repo, tz_offset_min: params?.tzOffsetMin })}`,
    ),
  listQueues: () => request<QueueListResponse>('/api/v1/queues'),
  getQueueItemDiagnostics: (owner: string, repo: string, pr: number, attemptId?: string, signal?: AbortSignal) =>
    request<QueueItemDiagnostics>(
      `/api/v1/queues/${encodeURIComponent(owner)}/${encodeURIComponent(repo)}/items/${pr}/diagnostics${attemptId ? `?attempt_id=${encodeURIComponent(attemptId)}` : ''}`,
      { signal },
    ),
  listQueueHistory: (params?: { repo?: string; state?: string; limit?: number; offset?: number }) =>
    request<QueueHistoryResponse>(`/api/v1/queues/history${buildQuery(params)}`),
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
    request<ActionResult>(`/api/v1/queues/${encodeURIComponent(owner)}/${encodeURIComponent(repo)}/items/${pr}/eject`, {
      method: 'POST',
      body: JSON.stringify({ reason }),
    }),
  promoteItem: (owner: string, repo: string, pr: number) =>
    request<ActionResult>(
      `/api/v1/queues/${encodeURIComponent(owner)}/${encodeURIComponent(repo)}/items/${pr}/promote`,
      { method: 'POST' },
    ),
  retryItem: (owner: string, repo: string, pr: number) =>
    request<ActionResult>(`/api/v1/queues/${encodeURIComponent(owner)}/${encodeURIComponent(repo)}/items/${pr}/retry`, {
      method: 'POST',
    }),
  rerunFailedItem: (owner: string, repo: string, pr: number) =>
    request<ActionResult>(
      `/api/v1/queues/${encodeURIComponent(owner)}/${encodeURIComponent(repo)}/items/${pr}/rerun-failed`,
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
    request<RepoOverride>(`/api/v1/policies/repos/${encodeURIComponent(owner)}/${encodeURIComponent(repo)}`, {
      method: 'PUT',
      body: JSON.stringify(ov),
    }),
  deleteRepoOverride: (owner: string, repo: string) =>
    request<ActionResult>(`/api/v1/policies/repos/${encodeURIComponent(owner)}/${encodeURIComponent(repo)}`, {
      method: 'DELETE',
    }),
  simulatePolicy: (body: PolicySimulateRequest) =>
    request<PolicySimulationResponse>('/api/v1/policies/simulate', { method: 'POST', body: JSON.stringify(body) }),

  listRepos: () => request<RepoDiagnosticsListResponse>('/api/v1/repos'),
  listAvailableRepos: (q?: string) => {
    const qs = new URLSearchParams()
    if (q && q.trim()) qs.set('q', q.trim())
    const suffix = qs.toString() ? `?${qs.toString()}` : ''
    return request<AvailableReposResponse>(`/api/v1/repos/available${suffix}`)
  },
  linkRepo: (owner: string, repo: string, body: LinkRepoRequest = {}) =>
    request<LinkRepoResponse>(`/api/v1/repos/${encodeURIComponent(owner)}/${encodeURIComponent(repo)}/link`, {
      method: 'POST',
      body: JSON.stringify(body),
    }),
  unlinkRepo: (owner: string, repo: string) =>
    request<ActionResult>(`/api/v1/repos/${encodeURIComponent(owner)}/${encodeURIComponent(repo)}/link`, {
      method: 'DELETE',
    }),
  syncRepoLabels: (owner: string, repo: string) =>
    request<SyncLabelsResponse>(`/api/v1/repos/${encodeURIComponent(owner)}/${encodeURIComponent(repo)}/sync-labels`, {
      method: 'POST',
    }),
  enableRepoBatchPrerequisites: (owner: string, repo: string) =>
    request<ActionResult>(
      `/api/v1/repos/${encodeURIComponent(owner)}/${encodeURIComponent(repo)}/enable-batch-prerequisites`,
      { method: 'POST' },
    ),

  listEvents: (params?: {
    repo?: string
    pr?: number
    kind?: string
    since?: string
    until?: string
    limit?: number
    offset?: number
    cursor?: string
  }) => request<AuditEventListResponse>(`/api/v1/events${buildQuery(params)}`),
  getSecurityAuditLogs: (params?: {
    category?: SecurityAuditCategory
    action?: string
    result?: SecurityAuditResult
    actor?: string
    q?: string
    since?: string
    until?: string
    limit?: number
    offset?: number
    cursor?: string
  }) => request<SecurityAuditListResponse>(`/api/v1/audit-logs${buildQuery(params)}`),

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
  listSystemBackups: (verify?: boolean) =>
    request<SystemBackupListResponse>(`/api/v1/system/backups${verify ? '?verify=true' : ''}`),
  sendTestNotification: () => request<NotifyTestResponse>('/api/v1/system/settings/notify/test', { method: 'POST' }),
  listNotificationChannels: () => request<NotificationChannelListResponse>('/api/v1/notifications/channels'),
  createNotificationChannel: (body: NotificationChannelRequest) =>
    request<NotificationChannel>('/api/v1/notifications/channels', {
      method: 'POST',
      body: JSON.stringify(body),
    }),
  updateNotificationChannel: (id: string, body: NotificationChannelRequest) =>
    request<NotificationChannel>(`/api/v1/notifications/channels/${encodeURIComponent(id)}`, {
      method: 'PUT',
      body: JSON.stringify(body),
    }),
  deleteNotificationChannel: (id: string) =>
    request<ActionResult>(`/api/v1/notifications/channels/${encodeURIComponent(id)}`, { method: 'DELETE' }),
  testNotificationChannel: (id: string) =>
    request<NotificationChannelTestResponse>(`/api/v1/notifications/channels/${encodeURIComponent(id)}/test`, {
      method: 'POST',
    }),
  listNotificationDeliveries: (params?: {
    channel_id?: string
    event?: string
    status?: NotificationDeliveryStatus
    repo?: string
    limit?: number
    offset?: number
  }) => request<NotificationDeliveryListResponse>(`/api/v1/notifications/deliveries${buildQuery(params)}`),
}
