import fs from 'node:fs'
import path from 'node:path'
import { fileURLToPath, pathToFileURL } from 'node:url'
import ts from 'typescript'
import { en } from '../src/locales/en'
import { NAMING_PRESENTATION_KEYS, NAMING_PRESENTATION_TABLES } from '../src/locales/namingPresentation'
import { RUNTIME_MESSAGE_CATALOGS } from '../src/locales/runtimeMessages'
import { zhCN } from '../src/locales/zh-CN'

export interface I18nViolation {
  rule:
    | 'catalog-key-parity'
    | 'placeholder-parity'
    | 'catalog-value-locale'
    | 'backend-presentation-parity'
    | 'no-inline-locale-map'
    | 'no-raw-api-error-toast'
    | 'no-hardcoded-jsx-copy'
  file: string
  line?: number
  message: string
}

interface BackendPresentationSnapshot {
  namingSlots: string[]
  namingPresets: string[]
  namingVariables: string[]
  namingErrorCodes: string[]
  refPrefixes: string[]
  registryStatuses: string[]
  candidateKinds: string[]
  frozenIdentifiers: string[]
  frozenIdentifierKinds: string[]
  apiErrorCodes: string[]
  userSources: string[]
  webhookOutcomes: string[]
  batchIncompatibilityCodes: string[]
  runtimeMessageKeys: string[]
}

const HAN_RE = /[\u4e00-\u9fff]/
const SENTENCE_LATIN_RE = /[A-Za-z]{2,}(?:\s+[A-Za-z]{2,}){2,}/
const SKIP_DIRS = new Set(['node_modules', 'dist', 'generated', 'locales'])

// Explicit technical allowlist for zh-CN values that intentionally stay Latin (brand/protocol tokens).
const ZH_LATIN_ALLOWLIST = new Set([
  'MergeRail',
  'Gitea',
  'Forgejo',
  'GitHub',
  'GitLab',
  'Gitea OAuth',
  'Forgejo OAuth',
  'GitHub OAuth',
  'GitLab OAuth',
  'GitHub OAuth2',
  'GitLab OAuth2',
  'Conventional Commits',
  'MergeRail Default',
  'Fast-Forward Only',
  'Merge Commit',
  'Dry-Run',
  '.mergerail.toml',
  'PR',
  'CI',
  'CLI',
  'MCP',
  'OAuth',
  'WebAuthn',
  'Passkey',
  'Passkeys',
  'API',
  'SSE',
  'SQLite',
  'JSON',
  'HTTP',
  'URL',
  'SHA',
  'TLS',
  'RBAC',
  'YAML',
  'TOML',
  'Actions',
  'Runner',
  'Webhook',
  'Auto',
  'Batch',
  'Train',
  'Single',
  'Bisect',
  'Rebase',
  'Squash',
  'Merge',
  'Debug',
  'Info',
  'Warn',
  'Error',
  'Trace',
  'OK',
  'N/A',
  'ID',
  'IP',
  'UTC',
  'P50',
  'UUIDv7',
  'CAS',
  'Git',
  'Loopback',
  'Device Flow',
  'Claude Code',
  'Codex',
  'Cursor',
  'VS Code',
  'Prometheus',
  'Bearer',
  'Docker Compose',
  'GitHub Releases',
  'macOS / Linux',
  'Windows',
  'batch',
  'bisect',
  'priority',
  'rollback',
  'single',
  'train',
  'fast-forward-only',
  'rebase-merge',
  'auto_ready',
  'label',
  'branch_prefix',
  'MERGERAIL_ADMIN_TOKEN',
])

function extractPlaceholders(str: string): string[] {
  const out = new Set<string>()
  const re = /\{([A-Za-z0-9_]+)\}/g
  let m: RegExpExecArray | null
  while ((m = re.exec(str)) !== null) out.add(m[1])
  return [...out].sort()
}

function compareSets(label: string, backend: readonly string[], frontend: readonly string[], out: I18nViolation[]) {
  const bSet = new Set(backend)
  const fSet = new Set(frontend)
  for (const k of [...bSet].sort()) {
    if (!fSet.has(k)) {
      out.push({
        rule: 'backend-presentation-parity',
        file: 'checks/backend-presentation.json',
        message: `Missing ${label} key "${k}" in frontend localization catalog.`,
      })
    }
  }
  for (const k of [...fSet].sort()) {
    if (!bSet.has(k)) {
      out.push({
        rule: 'backend-presentation-parity',
        file: 'checks/backend-presentation.json',
        message: `Stale ${label} key "${k}" in frontend catalog (absent from Go snapshot).`,
      })
    }
  }
}

export function checkCatalogPair(
  zhObj: Readonly<Record<string, unknown>>,
  enObj: Readonly<Record<string, unknown>>,
  label: string,
  checkLocaleValues = true,
): I18nViolation[] {
  const violations: I18nViolation[] = []

  function walk(a: Readonly<Record<string, unknown>>, b: Readonly<Record<string, unknown>>, prefix: string) {
    const keys = new Set([...Object.keys(a), ...Object.keys(b)])
    for (const key of [...keys].sort()) {
      const fullKey = prefix ? `${prefix}.${key}` : key
      const hasA = Object.prototype.hasOwnProperty.call(a, key)
      const hasB = Object.prototype.hasOwnProperty.call(b, key)
      if (!hasA || !hasB) {
        violations.push({
          rule: 'catalog-key-parity',
          file: label,
          message: `Key "${fullKey}" missing in ${!hasA ? 'zh-CN' : 'en'}.`,
        })
        continue
      }
      const va = a[key]
      const vb = b[key]
      if (typeof va === 'string' && typeof vb === 'string') {
        const pa = extractPlaceholders(va)
        const pb = extractPlaceholders(vb)
        if (pa.join(',') !== pb.join(',')) {
          violations.push({
            rule: 'placeholder-parity',
            file: label,
            message: `Placeholder mismatch for "${fullKey}": zh-CN={${pa.join(',')}} vs en={${pb.join(',')}}.`,
          })
        }
        if (checkLocaleValues) {
          if (HAN_RE.test(vb)) {
            violations.push({
              rule: 'catalog-value-locale',
              file: label,
              message: `English value for "${fullKey}" must not contain Han characters: "${vb}".`,
            })
          }
          const stripped = va.replace(/\{[^}]+\}/g, '').replace(/`[^`]+`/g, '').trim()
          if (
            stripped.length > 0 &&
            !HAN_RE.test(stripped) &&
            !ZH_LATIN_ALLOWLIST.has(stripped) &&
            SENTENCE_LATIN_RE.test(stripped)
          ) {
            violations.push({
              rule: 'catalog-value-locale',
              file: label,
              message: `zh-CN value for "${fullKey}" appears to be untranslated English prose: "${va}".`,
            })
          }
        }
      } else if (va && vb && typeof va === 'object' && typeof vb === 'object' && !Array.isArray(va) && !Array.isArray(vb)) {
        walk(va as Record<string, unknown>, vb as Record<string, unknown>, fullKey)
      }
    }
  }

  walk(zhObj, enObj, '')
  return violations
}

export function checkBackendPresentationParity(snapshot: BackendPresentationSnapshot): I18nViolation[] {
  const out: I18nViolation[] = []
  compareSets('namingSlots', snapshot.namingSlots, NAMING_PRESENTATION_KEYS.namingSlots, out)
  compareSets('namingPresets', snapshot.namingPresets, NAMING_PRESENTATION_KEYS.namingPresets, out)
  compareSets('namingVariables', snapshot.namingVariables, NAMING_PRESENTATION_KEYS.namingVariables, out)
  compareSets('namingErrorCodes', snapshot.namingErrorCodes, NAMING_PRESENTATION_KEYS.namingErrorCodes, out)
  compareSets('refPrefixes', snapshot.refPrefixes, NAMING_PRESENTATION_KEYS.refPrefixes, out)
  compareSets('registryStatuses', snapshot.registryStatuses, NAMING_PRESENTATION_KEYS.registryStatuses, out)
  compareSets('candidateKinds', snapshot.candidateKinds, NAMING_PRESENTATION_KEYS.candidateKinds, out)
  compareSets('frozenIdentifiers', snapshot.frozenIdentifiers, NAMING_PRESENTATION_KEYS.frozenIdentifiers, out)
  compareSets('frozenIdentifierKinds', snapshot.frozenIdentifierKinds, NAMING_PRESENTATION_KEYS.frozenIdentifierKinds, out)
  compareSets(
    'apiErrorCodes',
    snapshot.apiErrorCodes.map((c) => `error.${c}`),
    Object.keys(zhCN.apiErrors),
    out,
  )
  compareSets('userSources', snapshot.userSources, Object.keys(zhCN.userSources), out)
  compareSets('webhookOutcomes', snapshot.webhookOutcomes, Object.keys(zhCN.webhookOutcomes), out)
  compareSets('batchIncompatibilityCodes', snapshot.batchIncompatibilityCodes, Object.keys(zhCN.batchIncompatibility), out)
  compareSets('runtimeMessageKeys', snapshot.runtimeMessageKeys, Object.keys(RUNTIME_MESSAGE_CATALOGS['zh-CN']), out)
  return out
}

export function auditI18nSourceFile(source: string, relPath: string): I18nViolation[] {
  const normalized = relPath.replace(/\\/g, '/')
  const violations: I18nViolation[] = []
  const sf = ts.createSourceFile(
    normalized,
    source,
    ts.ScriptTarget.Latest,
    true,
    normalized.endsWith('.tsx') ? ts.ScriptKind.TSX : ts.ScriptKind.TS,
  )

  function lineOf(node: ts.Node): number {
    return sf.getLineAndCharacterOfPosition(node.getStart(sf)).line + 1
  }

  function visit(node: ts.Node) {
    // Detect module-local { en: ..., 'zh-CN': ... } inline locale maps outside src/locales/.
    if (ts.isObjectLiteralExpression(node)) {
      const propNames = new Set(
        node.properties
          .filter(ts.isPropertyAssignment)
          .map((p) => (ts.isIdentifier(p.name) ? p.name.text : ts.isStringLiteral(p.name) ? p.name.text : '')),
      )
      if (propNames.has('en') && propNames.has('zh-CN')) {
        violations.push({
          rule: 'no-inline-locale-map',
          file: normalized,
          line: lineOf(node),
          message: 'Inline { en, "zh-CN" } locale map is forbidden outside src/locales/.',
        })
      }
    }

    // Detect raw showToast('error', e.message) bypassing resolveApiErrorMessage.
    if (
      ts.isCallExpression(node) &&
      ts.isIdentifier(node.expression) &&
      node.expression.text === 'showToast' &&
      node.arguments.length >= 2 &&
      ts.isStringLiteral(node.arguments[0]) &&
      node.arguments[0].text === 'error'
    ) {
      const argText = node.arguments[1].getText(sf)
      if (/^[a-zA-Z0-9_]+\.message$/.test(argText)) {
        violations.push({
          rule: 'no-raw-api-error-toast',
          file: normalized,
          line: lineOf(node),
          message: `Raw error toast "${argText}" bypasses resolveApiErrorMessage(err, t.apiErrors).`,
        })
      }
    }

    // Detect hardcoded multi-word prose or Han text in JSX text nodes.
    if (ts.isJsxText(node)) {
      const text = node.getText(sf).trim()
      if (text && (HAN_RE.test(text) || /[A-Za-z]{2,}\s+[A-Za-z]{2,}/.test(text))) {
        violations.push({
          rule: 'no-hardcoded-jsx-copy',
          file: normalized,
          line: lineOf(node),
          message: `Hardcoded JSX text "${text.slice(0, 60)}" must come from src/locales/.`,
        })
      }
    }

    ts.forEachChild(node, visit)
  }

  visit(sf)
  return violations
}

function walkSourceFiles(dir: string, out: string[] = []): string[] {
  for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
    if (SKIP_DIRS.has(entry.name)) continue
    const full = path.join(dir, entry.name)
    if (entry.isDirectory()) walkSourceFiles(full, out)
    else if (/\.(ts|tsx)$/.test(entry.name) && !/\.test\.(ts|tsx)$/.test(entry.name)) out.push(full)
  }
  return out
}

export function runI18nGovernance(frontendRoot: string): I18nViolation[] {
  const violations: I18nViolation[] = []
  violations.push(...checkCatalogPair(zhCN, en, 'src/locales/{zh-CN,en}.ts', true))
  violations.push(
    ...checkCatalogPair(
      RUNTIME_MESSAGE_CATALOGS['zh-CN'],
      RUNTIME_MESSAGE_CATALOGS.en,
      'src/locales/runtime/{zh-CN,en}.ts',
      true,
    ),
  )

  for (const [name, table] of Object.entries(NAMING_PRESENTATION_TABLES)) {
    violations.push(
      ...checkCatalogPair(
        table['zh-CN'] as Record<string, unknown>,
        table.en as Record<string, unknown>,
        `src/locales/namingPresentation.ts#${name}`,
        true,
      ),
    )
  }

  const snapshotPath = path.join(frontendRoot, 'checks', 'backend-presentation.json')
  const snapshot = JSON.parse(fs.readFileSync(snapshotPath, 'utf8')) as BackendPresentationSnapshot
  violations.push(...checkBackendPresentationParity(snapshot))

  for (const file of walkSourceFiles(path.join(frontendRoot, 'src'))) {
    const rel = path.relative(frontendRoot, file).replace(/\\/g, '/')
    violations.push(...auditI18nSourceFile(fs.readFileSync(file, 'utf8'), rel))
  }

  return violations
}

if (import.meta.url === pathToFileURL(process.argv[1] ?? '').href) {
  const frontendRoot = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..')
  const violations = runI18nGovernance(frontendRoot)
  if (violations.length > 0) {
    console.error(`i18n governance failed (${violations.length} violation(s)):`)
    for (const v of violations) {
      console.error(`  [${v.rule}] ${v.file}${v.line ? `:${v.line}` : ''} — ${v.message}`)
    }
    process.exit(1)
  }
  console.log('✓ i18n governance passed (100% locale parity, backend snapshot synced, no raw error toasts).')
}
