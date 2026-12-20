import type { UserRole } from '@/api/client'

export type CliConsentPreset = 'analyst' | 'operator' | 'tuner' | 'custom'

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

const ALL_CAPABILITIES: CapabilityKey[] = [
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
  admin: ALL_CAPABILITIES,
}

export const PRESET_DEFINITIONS: Record<
  Exclude<CliConsentPreset, 'custom'>,
  { role: UserRole; scopes: CapabilityKey[] }
> = {
  analyst: {
    role: 'viewer',
    scopes: ['dashboard.read', 'queues.read', 'repos.read', 'policies.read', 'events.read'],
  },
  operator: {
    role: 'operator',
    scopes: [
      'dashboard.read',
      'queues.read',
      'queues.operate',
      'repos.read',
      'repos.write',
      'policies.read',
      'events.read',
    ],
  },
  tuner: {
    role: 'admin',
    scopes: [
      'dashboard.read',
      'queues.read',
      'queues.operate',
      'repos.read',
      'repos.write',
      'policies.read',
      'policies.write',
      'events.read',
    ],
  },
}

export const TTL_DAY_OPTIONS = [1, 7, 30, 90, 180, 365] as const

export function isSafeLoopbackCallbackURL(raw?: string | null): boolean {
  if (!raw || typeof raw !== 'string') return false
  const trimmed = raw.trim()
  if (!trimmed) return false
  try {
    const parsed = new URL(trimmed)
    if (parsed.protocol !== 'http:') return false
    if (parsed.username !== '' || parsed.password !== '') return false
    if (parsed.hash !== '' || trimmed.includes('#')) return false
    if (parsed.pathname !== '/callback') return false
    const host = parsed.hostname.toLowerCase()
    if (host !== '127.0.0.1' && host !== 'localhost' && host !== '::1' && host !== '[::1]') {
      return false
    }
    if (parsed.port === '' || !/^\d+$/.test(parsed.port)) return false
    const portNum = Number(parsed.port)
    return Number.isInteger(portNum) && portNum >= 1024 && portNum <= 65535
  } catch {
    return false
  }
}

const ALLOWED_OAUTH_IDE_SCHEMES = new Set([
  'cursor:',
  'vscode:',
  'vscode-insiders:',
  'windsurf:',
  'antigravity:',
  'claude:',
])

export function isSafeOAuthCallbackURL(raw?: string | null): boolean {
  if (!raw || typeof raw !== 'string') return false
  const trimmed = raw.trim()
  if (!trimmed || trimmed.includes('#')) return false
  try {
    const parsed = new URL(trimmed)
    if (parsed.username !== '' || parsed.password !== '') return false
    if (parsed.hash !== '') return false
    const proto = parsed.protocol.toLowerCase()
    if (proto === 'https:') {
      return Boolean(parsed.hostname)
    }
    if (proto === 'http:') {
      const host = parsed.hostname.toLowerCase()
      if (host !== '127.0.0.1' && host !== 'localhost' && host !== '::1' && host !== '[::1]') {
        return false
      }
      if (parsed.port === '' || !/^\d+$/.test(parsed.port)) return false
      const portNum = Number(parsed.port)
      return Number.isInteger(portNum) && portNum >= 1 && portNum <= 65535
    }
    if (ALLOWED_OAUTH_IDE_SCHEMES.has(proto)) {
      return trimmed.length > proto.length
    }
    return false
  } catch {
    return false
  }
}
