import type { UserRole } from '@/api/client'
import { ALL_CAPABILITIES, PRESET_SCOPE_LISTS, ROLE_CAPABILITIES, ROLE_RANK, type CapabilityKey } from './rbacCatalog'

export function getRoleRank(role: string): number {
  return ROLE_RANK[role as UserRole] ?? 0
}

export function getAvailableCapsForRole(
  role: string,
  authRequired: boolean,
  can: (cap: CapabilityKey) => boolean,
): CapabilityKey[] {
  const base = role in ROLE_CAPABILITIES ? ROLE_CAPABILITIES[role as UserRole] : ALL_CAPABILITIES
  return base.filter((cap) => !authRequired || can(cap))
}

export type CliConsentPreset = 'analyst' | 'operator' | 'tuner' | 'custom'

export const PRESET_DEFINITIONS: Record<
  Exclude<CliConsentPreset, 'custom'>,
  { role: UserRole; scopes: CapabilityKey[] }
> = {
  analyst: {
    role: 'viewer',
    scopes: PRESET_SCOPE_LISTS.readonly,
  },
  operator: {
    role: 'operator',
    scopes: PRESET_SCOPE_LISTS.operator,
  },
  tuner: {
    role: 'admin',
    scopes: PRESET_SCOPE_LISTS.tuner,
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
