import type { APITokenView, PermissionDefinition, RoleRecord, UserProfile, UserRole } from '@/api/client'

export type CapabilityKey =
  | 'dashboard.read'
  | 'queues.read'
  | 'queues.operate'
  | 'repos.read'
  | 'repos.write'
  | 'policies.read'
  | 'policies.write'
  | 'events.read'
  | 'metrics.read'
  | 'system.update'
  | 'users.manage'

export const ALL_CAPABILITIES: readonly CapabilityKey[] = [
  'dashboard.read',
  'queues.read',
  'queues.operate',
  'repos.read',
  'repos.write',
  'policies.read',
  'policies.write',
  'events.read',
  'metrics.read',
  'system.update',
  'users.manage',
]

export const ROLE_RANK: Record<UserRole, number> = {
  viewer: 1,
  operator: 2,
  admin: 3,
}

export const ROLE_CAPABILITIES: Record<UserRole, CapabilityKey[]> = {
  viewer: ['dashboard.read', 'queues.read', 'repos.read', 'policies.read', 'events.read', 'metrics.read'],
  operator: [
    'dashboard.read',
    'queues.read',
    'queues.operate',
    'repos.read',
    'repos.write',
    'policies.read',
    'events.read',
    'metrics.read',
  ],
  admin: [...ALL_CAPABILITIES],
}

export const PRESET_SCOPE_LISTS: Record<'metrics' | 'readonly' | 'operator' | 'tuner', CapabilityKey[]> = {
  metrics: ['metrics.read'],
  readonly: ['dashboard.read', 'queues.read', 'repos.read', 'policies.read', 'events.read'],
  operator: [
    'dashboard.read',
    'queues.read',
    'queues.operate',
    'repos.read',
    'repos.write',
    'policies.read',
    'events.read',
  ],
  tuner: [
    'dashboard.read',
    'queues.read',
    'queues.operate',
    'repos.read',
    'repos.write',
    'policies.read',
    'policies.write',
    'events.read',
  ],
}

export const FALLBACK_PERMISSIONS: readonly PermissionDefinition[] = [
  { key: 'dashboard.read', domain: 'dashboard', description: '', is_destructive: false },
  { key: 'queues.read', domain: 'queues', description: '', is_destructive: false },
  { key: 'queues.operate', domain: 'queues', description: '', is_destructive: true },
  { key: 'repos.read', domain: 'repos', description: '', is_destructive: false },
  { key: 'repos.write', domain: 'repos', description: '', is_destructive: true },
  { key: 'policies.read', domain: 'policies', description: '', is_destructive: false },
  { key: 'policies.write', domain: 'policies', description: '', is_destructive: true },
  { key: 'events.read', domain: 'events', description: '', is_destructive: false },
  { key: 'metrics.read', domain: 'metrics', description: '', is_destructive: false },
  { key: 'system.update', domain: 'system', description: '', is_destructive: true },
  { key: 'users.manage', domain: 'access', description: '', is_destructive: true },
]

export function buildFallbackRoles(users: readonly UserProfile[] = []): RoleRecord[] {
  const counts: Record<string, number> = {}
  for (const u of users) {
    counts[u.role] = (counts[u.role] ?? 0) + 1
  }
  const ts = '2026-01-01T00:00:00Z'
  return [
    {
      id: '01900000-0000-7000-8000-000000000001',
      slug: 'viewer',
      name: 'Viewer',
      description: '',
      is_system: true,
      rank: ROLE_RANK.viewer,
      permissions: [...ROLE_CAPABILITIES.viewer],
      user_count: counts.viewer ?? 0,
      created_at: ts,
      updated_at: ts,
    },
    {
      id: '01900000-0000-7000-8000-000000000002',
      slug: 'operator',
      name: 'Operator',
      description: '',
      is_system: true,
      rank: ROLE_RANK.operator,
      permissions: [...ROLE_CAPABILITIES.operator],
      user_count: counts.operator ?? 0,
      created_at: ts,
      updated_at: ts,
    },
    {
      id: '01900000-0000-7000-8000-000000000003',
      slug: 'admin',
      name: 'Admin',
      description: '',
      is_system: true,
      rank: ROLE_RANK.admin,
      permissions: [...ROLE_CAPABILITIES.admin],
      user_count: counts.admin ?? 0,
      created_at: ts,
      updated_at: ts,
    },
  ]
}

export function getRoleDisplayName(
  role: Pick<RoleRecord, 'slug' | 'name'>,
  labels: { roleAdmin: string; roleOperator: string; roleViewer: string },
): string {
  if (role.slug === 'admin') return labels.roleAdmin
  if (role.slug === 'operator') return labels.roleOperator
  if (role.slug === 'viewer') return labels.roleViewer
  return role.name || role.slug
}

export function getRoleDescription(
  role: Pick<RoleRecord, 'slug' | 'description'>,
  labels: { roleHintAdmin: string; roleHintOperator: string; roleHintViewer: string },
): string {
  if (role.slug === 'admin') return labels.roleHintAdmin
  if (role.slug === 'operator') return labels.roleHintOperator
  if (role.slug === 'viewer') return labels.roleHintViewer
  return role.description
}

export function getRoleBadgeVariant(slug: string): 'primary' | 'info' | 'neutral' {
  if (slug === 'admin') return 'primary'
  if (slug === 'operator') return 'info'
  return 'neutral'
}

export interface PermissionDomainGroup {
  domain: string
  permissions: PermissionDefinition[]
}

export function groupPermissionsByDomain(permissions: readonly PermissionDefinition[]): PermissionDomainGroup[] {
  const order: string[] = []
  const byDomain = new Map<string, PermissionDefinition[]>()
  for (const perm of permissions) {
    const domain = perm.domain || 'other'
    let list = byDomain.get(domain)
    if (!list) {
      list = []
      byDomain.set(domain, list)
      order.push(domain)
    }
    list.push(perm)
  }
  return order.map((domain) => ({ domain, permissions: byDomain.get(domain) ?? [] }))
}

export type TokenHealthStatus = 'active' | 'expiring' | 'expired' | 'revoked'

const EXPIRING_SOON_MS = 14 * 24 * 60 * 60 * 1000

export function getTokenStatus(
  tok: Pick<APITokenView, 'revoked_at' | 'expires_at'>,
  nowMs: number = Date.now(),
): TokenHealthStatus {
  if (tok.revoked_at) return 'revoked'
  if (tok.expires_at) {
    const expMs = Date.parse(tok.expires_at)
    if (Number.isFinite(expMs)) {
      if (expMs <= nowMs) return 'expired'
      if (expMs - nowMs <= EXPIRING_SOON_MS) return 'expiring'
    }
  }
  return 'active'
}
