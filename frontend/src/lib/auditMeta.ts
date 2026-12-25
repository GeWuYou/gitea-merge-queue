import type { SecurityAuditActorType, SecurityAuditCategory, SecurityAuditResult } from '@/api/client'
import { getMessages, type Locale } from '@/locales'

export type AuditTone = 'success' | 'danger' | 'warning' | 'info' | 'neutral'

export interface AuditActionDisplayMeta {
  label: string
  category: SecurityAuditCategory
  tone: AuditTone
}

const SECURITY_AUDIT_ACTION_META = {
  'auth.oauth_login': { category: 'auth', tone: 'info' },
  'auth.admin_token_login': { category: 'auth', tone: 'warning' },
  'auth.passkey_login': { category: 'auth', tone: 'info' },
  'auth.passkey_registered': { category: 'auth', tone: 'success' },
  'auth.passkey_renamed': { category: 'auth', tone: 'neutral' },
  'auth.passkey_deleted': { category: 'auth', tone: 'warning' },
  'auth.passkey_clone_warning': { category: 'auth', tone: 'danger' },
  'auth.token_replay_revoked': { category: 'auth', tone: 'danger' },
  'auth.cli_approved': { category: 'auth', tone: 'info' },
  'auth.cli_denied': { category: 'auth', tone: 'warning' },
  'auth.cli_exchanged': { category: 'auth', tone: 'info' },
  'auth.mcp_approved': { category: 'auth', tone: 'info' },
  'auth.mcp_denied': { category: 'auth', tone: 'warning' },
  'auth.mcp_exchanged': { category: 'auth', tone: 'info' },
  'auth.mcp_client_registered': { category: 'auth', tone: 'info' },
  'auth.logout': { category: 'auth', tone: 'neutral' },
  'auth.login_failed': { category: 'auth', tone: 'danger' },
  'access.role_updated': { category: 'access', tone: 'warning' },
  'access.role_created': { category: 'access', tone: 'success' },
  'access.role_modified': { category: 'access', tone: 'info' },
  'access.role_deleted': { category: 'access', tone: 'warning' },
  'access.role_permissions_updated': { category: 'access', tone: 'warning' },
  'access.user_created': { category: 'access', tone: 'success' },
  'access.user_deleted': { category: 'access', tone: 'warning' },
  'access.session_revoked': { category: 'access', tone: 'warning' },
  'access.api_token_created': { category: 'access', tone: 'info' },
  'access.api_token_rotated': { category: 'access', tone: 'warning' },
  'access.api_token_revoked': { category: 'access', tone: 'warning' },
  'policy.global_updated': { category: 'policy', tone: 'info' },
  'policy.pool_updated': { category: 'policy', tone: 'info' },
  'policy.pool_deleted': { category: 'policy', tone: 'warning' },
  'policy.repo_override_updated': { category: 'policy', tone: 'info' },
  'policy.repo_override_deleted': { category: 'policy', tone: 'warning' },
  'policy.naming_updated': { category: 'policy', tone: 'info' },
  'repo.linked': { category: 'repo', tone: 'success' },
  'repo.unlinked': { category: 'repo', tone: 'warning' },
  'repo.paused': { category: 'repo', tone: 'warning' },
  'repo.resumed': { category: 'repo', tone: 'success' },
  'repo.batch_prerequisites_enabled': { category: 'repo', tone: 'info' },
  'repo.queue_rerun_failed': { category: 'repo', tone: 'info' },
  'repo.pr_command': { category: 'repo', tone: 'info' },
  'system.settings_updated': { category: 'system', tone: 'info' },
  'system.backup_created': { category: 'system', tone: 'success' },
  'system.update_applied': { category: 'system', tone: 'warning' },
  'system.notify_channel_created': { category: 'system', tone: 'success' },
  'system.notify_channel_updated': { category: 'system', tone: 'info' },
  'system.notify_channel_deleted': { category: 'system', tone: 'warning' },
  'system.webhook_delivery_replayed': { category: 'system', tone: 'info' },
  'system.diagnostics_bundle_created': { category: 'system', tone: 'info' },
} as const satisfies Record<string, { category: SecurityAuditCategory; tone: AuditTone }>

export type SecurityAuditAction = keyof typeof SECURITY_AUDIT_ACTION_META

export const ALL_AUDIT_ACTIONS = Object.keys(SECURITY_AUDIT_ACTION_META) as readonly SecurityAuditAction[]

export const ALL_AUDIT_CATEGORIES: readonly SecurityAuditCategory[] = ['auth', 'access', 'policy', 'repo', 'system']

export const ALL_AUDIT_RESULTS: readonly SecurityAuditResult[] = ['success', 'denied', 'failed']

const CATEGORY_TONES: Record<SecurityAuditCategory, AuditTone> = {
  auth: 'info',
  access: 'warning',
  policy: 'neutral',
  repo: 'info',
  system: 'neutral',
}

const RESULT_TONES: Record<SecurityAuditResult, AuditTone> = {
  success: 'success',
  denied: 'warning',
  failed: 'danger',
}

export function getAuditActionMeta(action: string, locale: Locale): AuditActionDisplayMeta {
  const actions = getMessages(locale).audit.actions as Record<string, string>
  const meta = (
    SECURITY_AUDIT_ACTION_META as Record<string, { category: SecurityAuditCategory; tone: AuditTone } | undefined>
  )[action]
  if (meta) {
    return {
      label: actions[action] ?? action,
      category: meta.category,
      tone: meta.tone,
    }
  }
  return {
    label: actions[action] ?? action,
    category: 'system',
    tone: 'neutral',
  }
}

export function getAuditCategoryMeta(
  category: SecurityAuditCategory,
  locale: Locale,
): { label: string; tone: AuditTone } {
  const labels = getMessages(locale).audit.categories as Record<string, string>
  return {
    label: labels[category] ?? category,
    tone: CATEGORY_TONES[category] ?? 'neutral',
  }
}

export function getAuditResultMeta(result: SecurityAuditResult, locale: Locale): { label: string; tone: AuditTone } {
  const labels = getMessages(locale).audit.results as Record<string, string>
  return {
    label: labels[result] ?? result,
    tone: RESULT_TONES[result] ?? 'neutral',
  }
}

export function getAuditActorTypeLabel(actorType: SecurityAuditActorType, locale: Locale): string {
  const labels = getMessages(locale).audit.actorTypes as Record<string, string>
  return labels[actorType] ?? actorType
}
