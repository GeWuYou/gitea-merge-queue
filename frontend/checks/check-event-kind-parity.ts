import fs from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'

export type ParityViolationRule =
  | 'missing-queue-event-meta'
  | 'dead-queue-event-meta'
  | 'missing-queue-event-i18n'
  | 'dead-queue-event-i18n'
  | 'missing-audit-action-meta'
  | 'dead-audit-action-meta'
  | 'missing-audit-action-i18n'
  | 'dead-audit-action-i18n'
  | 'parse-error'

export interface EventParityViolation {
  rule: ParityViolationRule
  file: string
  key: string
  message: string
}

export interface EventParitySources {
  goEventKinds: string
  eventMetaTs: string
  auditMetaTs: string
  zhCNTs: string
  enTs: string
}

export function extractGoConstants(goSource: string, prefix: 'QueueEvent' | 'AuditAction'): string[] {
  const re = new RegExp(`^\\s*${prefix}\\w+\\s+\\w+\\s*=\\s*"([^"]+)"`, 'gm')
  const out: string[] = []
  let m: RegExpExecArray | null
  while ((m = re.exec(goSource)) !== null) {
    out.push(m[1])
  }
  return out
}

function extractBalancedBlock(source: string, openBraceIdx: number): string | null {
  if (openBraceIdx < 0 || source[openBraceIdx] !== '{') return null
  let depth = 0
  let inSingle = false
  let inDouble = false
  let escaped = false
  for (let i = openBraceIdx; i < source.length; i += 1) {
    const ch = source[i]
    if (escaped) {
      escaped = false
      continue
    }
    if ((inSingle || inDouble) && ch === '\\') {
      escaped = true
      continue
    }
    if (!inDouble && ch === "'") {
      inSingle = !inSingle
      continue
    }
    if (!inSingle && ch === '"') {
      inDouble = !inDouble
      continue
    }
    if (inSingle || inDouble) continue
    if (ch === '{') depth += 1
    else if (ch === '}') {
      depth -= 1
      if (depth === 0) return source.slice(openBraceIdx + 1, i)
    }
  }
  return null
}

function extractTopLevelObjectKeys(blockBody: string): string[] {
  const keys: string[] = []
  let depth = 0
  const lines = blockBody.split('\n')
  for (const rawLine of lines) {
    const trimmed = rawLine.trim()
    if (!trimmed || trimmed.startsWith('//')) continue
    if (depth === 0) {
      const m = trimmed.match(/^(?:'([^']+)'|"([^"]+)"|([A-Za-z0-9_]+))\s*:/)
      if (m) {
        keys.push(m[1] ?? m[2] ?? m[3])
      }
    }
    let inSingle = false
    let inDouble = false
    let escaped = false
    for (let i = 0; i < trimmed.length; i += 1) {
      const ch = trimmed[i]
      if (escaped) {
        escaped = false
        continue
      }
      if ((inSingle || inDouble) && ch === '\\') {
        escaped = true
        continue
      }
      if (!inDouble && ch === "'") {
        inSingle = !inSingle
        continue
      }
      if (!inSingle && ch === '"') {
        inDouble = !inDouble
        continue
      }
      if (inSingle || inDouble) continue
      if (ch === '{') depth += 1
      else if (ch === '}') depth = Math.max(0, depth - 1)
    }
  }
  return keys
}

function extractKeysAfterMarker(source: string, marker: RegExp): string[] | null {
  const m = marker.exec(source)
  if (!m) return null
  const braceIdx = source.indexOf('{', m.index + m[0].length - 1)
  const body = extractBalancedBlock(source, braceIdx)
  if (body === null) return null
  return extractTopLevelObjectKeys(body)
}

function extractNestedSectionKeys(source: string, parentKey: string, childKey: string): string[] | null {
  const parentMatch = new RegExp(`^\\s{2}${parentKey}:\\s*\\{`, 'm').exec(source)
  if (!parentMatch) return null
  const parentBrace = source.indexOf('{', parentMatch.index)
  const parentBody = extractBalancedBlock(source, parentBrace)
  if (parentBody === null) return null
  return extractKeysAfterMarker(parentBody, new RegExp(`\\b${childKey}:\\s*\\{`))
}

function compareSets(
  expected: readonly string[],
  actual: readonly string[],
  file: string,
  missingRule: ParityViolationRule,
  deadRule: ParityViolationRule,
  entityLabel: string,
): EventParityViolation[] {
  const violations: EventParityViolation[] = []
  const expectedSet = new Set(expected)
  const actualSet = new Set(actual)

  for (const key of expected) {
    if (!actualSet.has(key)) {
      violations.push({
        rule: missingRule,
        file,
        key,
        message: `Backend ${entityLabel} "${key}" is missing from ${file}`,
      })
    }
  }
  for (const key of actual) {
    if (!expectedSet.has(key)) {
      violations.push({
        rule: deadRule,
        file,
        key,
        message: `Unemitted/dead ${entityLabel} "${key}" in ${file} does not exist in backend/internal/domain/event_kinds.go`,
      })
    }
  }
  return violations
}

export function checkEventKindParityFromSources(sources: EventParitySources): EventParityViolation[] {
  const violations: EventParityViolation[] = []

  const backendQueueKinds = extractGoConstants(sources.goEventKinds, 'QueueEvent')
  const backendAuditActions = extractGoConstants(sources.goEventKinds, 'AuditAction')

  if (backendQueueKinds.length === 0) {
    violations.push({
      rule: 'parse-error',
      file: '../backend/internal/domain/event_kinds.go',
      key: 'QueueEvent*',
      message: 'Failed to parse any QueueEvent* constants from backend/internal/domain/event_kinds.go',
    })
  }
  if (backendAuditActions.length === 0) {
    violations.push({
      rule: 'parse-error',
      file: '../backend/internal/domain/event_kinds.go',
      key: 'AuditAction*',
      message: 'Failed to parse any AuditAction* constants from backend/internal/domain/event_kinds.go',
    })
  }

  const eventMetaKeys = extractKeysAfterMarker(sources.eventMetaTs, /const\s+QUEUE_EVENT_TONES\s*=\s*\{/)
  const zhQueueKeys = extractNestedSectionKeys(sources.zhCNTs, 'events', 'kinds')
  const enQueueKeys = extractNestedSectionKeys(sources.enTs, 'events', 'kinds')

  if (!eventMetaKeys) {
    violations.push({
      rule: 'parse-error',
      file: 'src/lib/eventMeta.ts',
      key: 'QUEUE_EVENT_TONES',
      message: 'Could not find QUEUE_EVENT_TONES map in src/lib/eventMeta.ts',
    })
  } else {
    violations.push(
      ...compareSets(
        backendQueueKinds,
        eventMetaKeys,
        'src/lib/eventMeta.ts',
        'missing-queue-event-meta',
        'dead-queue-event-meta',
        'queue event kind',
      ),
    )
  }

  if (!zhQueueKeys) {
    violations.push({
      rule: 'parse-error',
      file: 'src/locales/zh-CN.ts',
      key: 'events.kinds',
      message: 'Could not find events.kinds in src/locales/zh-CN.ts',
    })
  } else {
    violations.push(
      ...compareSets(
        backendQueueKinds,
        zhQueueKeys,
        'src/locales/zh-CN.ts',
        'missing-queue-event-i18n',
        'dead-queue-event-i18n',
        'queue event kind',
      ),
    )
  }

  if (!enQueueKeys) {
    violations.push({
      rule: 'parse-error',
      file: 'src/locales/en.ts',
      key: 'events.kinds',
      message: 'Could not find events.kinds in src/locales/en.ts',
    })
  } else {
    violations.push(
      ...compareSets(
        backendQueueKinds,
        enQueueKeys,
        'src/locales/en.ts',
        'missing-queue-event-i18n',
        'dead-queue-event-i18n',
        'queue event kind',
      ),
    )
  }

  const auditMetaKeys = extractKeysAfterMarker(sources.auditMetaTs, /const\s+SECURITY_AUDIT_ACTION_META\s*=\s*\{/)
  const zhAuditKeys = extractNestedSectionKeys(sources.zhCNTs, 'audit', 'actions')
  const enAuditKeys = extractNestedSectionKeys(sources.enTs, 'audit', 'actions')

  if (!auditMetaKeys) {
    violations.push({
      rule: 'parse-error',
      file: 'src/lib/auditMeta.ts',
      key: 'SECURITY_AUDIT_ACTION_META',
      message: 'Could not find SECURITY_AUDIT_ACTION_META map in src/lib/auditMeta.ts',
    })
  } else {
    violations.push(
      ...compareSets(
        backendAuditActions,
        auditMetaKeys,
        'src/lib/auditMeta.ts',
        'missing-audit-action-meta',
        'dead-audit-action-meta',
        'security audit action',
      ),
    )
  }

  if (!zhAuditKeys) {
    violations.push({
      rule: 'parse-error',
      file: 'src/locales/zh-CN.ts',
      key: 'audit.actions',
      message: 'Could not find audit.actions in src/locales/zh-CN.ts',
    })
  } else {
    violations.push(
      ...compareSets(
        backendAuditActions,
        zhAuditKeys,
        'src/locales/zh-CN.ts',
        'missing-audit-action-i18n',
        'dead-audit-action-i18n',
        'security audit action',
      ),
    )
  }

  if (!enAuditKeys) {
    violations.push({
      rule: 'parse-error',
      file: 'src/locales/en.ts',
      key: 'audit.actions',
      message: 'Could not find audit.actions in src/locales/en.ts',
    })
  } else {
    violations.push(
      ...compareSets(
        backendAuditActions,
        enAuditKeys,
        'src/locales/en.ts',
        'missing-audit-action-i18n',
        'dead-audit-action-i18n',
        'security audit action',
      ),
    )
  }

  return violations
}

export function checkEventKindParity(frontendRoot: string): EventParityViolation[] {
  const goPath = path.resolve(frontendRoot, '../backend/internal/domain/event_kinds.go')
  return checkEventKindParityFromSources({
    goEventKinds: fs.readFileSync(goPath, 'utf8'),
    eventMetaTs: fs.readFileSync(path.join(frontendRoot, 'src/lib/eventMeta.ts'), 'utf8'),
    auditMetaTs: fs.readFileSync(path.join(frontendRoot, 'src/lib/auditMeta.ts'), 'utf8'),
    zhCNTs: fs.readFileSync(path.join(frontendRoot, 'src/locales/zh-CN.ts'), 'utf8'),
    enTs: fs.readFileSync(path.join(frontendRoot, 'src/locales/en.ts'), 'utf8'),
  })
}

const isMain =
  typeof process !== 'undefined' &&
  Boolean(process.argv[1]) &&
  path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)

if (isMain) {
  const frontendRoot = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..')
  const violations = checkEventKindParity(frontendRoot)
  if (violations.length === 0) {
    console.log('✓ Event kind & security audit i18n parity passed (0 violations)')
    process.exit(0)
  }
  console.error(`✗ Event kind & security audit i18n parity failed with ${violations.length} violation(s):`)
  for (const v of violations) {
    console.error(`  [${v.rule}] ${v.file} (${v.key}) — ${v.message}`)
  }
  process.exit(1)
}
