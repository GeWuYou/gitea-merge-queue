import path from 'node:path'
import { fileURLToPath } from 'node:url'
import { describe, expect, it } from 'vitest'
import { checkEventKindParity, checkEventKindParityFromSources, extractGoConstants } from './check-event-kind-parity'

const frontendRoot = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..')

describe('check-event-kind-parity', () => {
  it('passes with zero violations on the real backend Go constants and frontend metadata/locales', () => {
    expect(checkEventKindParity(frontendRoot)).toEqual([])
  })

  it('detects missing and dead queue event kinds and security audit actions', () => {
    const goEventKinds = `
package domain
const (
	QueueEventEnqueued QueueEventKind = "enqueued"
	QueueEventMerged QueueEventKind = "merged"
	AuditActionOAuthLogin SecurityAuditAction = "auth.oauth_login"
)
`
    const violations = checkEventKindParityFromSources({
      goEventKinds,
      eventMetaTs: `const QUEUE_EVENT_TONES = {\n  enqueued: 'info',\n  dry_run_skip: 'warning',\n} as const`,
      auditMetaTs: `const SECURITY_AUDIT_ACTION_META = {\n  'auth.oauth_login': { category: 'auth', tone: 'info' },\n  'auth.dead_action': { category: 'auth', tone: 'danger' },\n} as const`,
      zhCNTs: `export const zhCN = {\n  events: {\n    kinds: {\n      enqueued: '进入队列',\n    },\n  },\n  audit: {\n    actions: {\n      'auth.oauth_login': 'OAuth2 登录',\n    },\n  },\n}`,
      enTs: `export const en = {\n  events: {\n    kinds: {\n      enqueued: 'Enqueued',\n      merged: 'Merged',\n    },\n  },\n  audit: {\n    actions: {},\n  },\n}`,
    })

    expect(extractGoConstants(goEventKinds, 'QueueEvent')).toEqual(['enqueued', 'merged'])
    expect(extractGoConstants(goEventKinds, 'AuditAction')).toEqual(['auth.oauth_login'])

    const rules = violations.map((v) => `${v.rule}:${v.key}`)
    expect(rules).toContain('missing-queue-event-meta:merged')
    expect(rules).toContain('dead-queue-event-meta:dry_run_skip')
    expect(rules).toContain('missing-queue-event-i18n:merged')
    expect(rules).toContain('dead-audit-action-meta:auth.dead_action')
    expect(rules).toContain('missing-audit-action-i18n:auth.oauth_login')
  })
})
