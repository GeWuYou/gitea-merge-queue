import fs from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import {
  NON_CSS_COLOR_EXEMPT_PATTERNS,
  TAILWIND_COLOR_PREFIXES,
  TAILWIND_RAW_COLOR_NAMES,
  TOKEN_AUTHORITY_FILES,
} from './design-token-policy.ts'
import { DESIGN_TOKEN_RUNTIME_CONTRACTS } from './design-token-runtime-contracts.ts'

export type DesignTokenRuleId =
  | 'no-raw-hex-color'
  | 'no-raw-css-color-fn'
  | 'no-tailwind-raw-color-utility'
  | 'no-bare-100vh'
  | 'no-magic-z-index'
  | 'runtime-token-contract'

export interface DesignTokenViolation {
  rule: DesignTokenRuleId
  file: string
  line?: number
  message: string
}

const RAW_HEX_RE = /(?<![A-Za-z0-9_])#(?:[0-9a-fA-F]{3}|[0-9a-fA-F]{6}|[0-9a-fA-F]{8})\b/g
const RAW_COLOR_FN_RE = /\b(?:rgba?|hsla?|oklch|oklab)\s*\(/g
const TAILWIND_RAW_COLOR_RE = new RegExp(
  `(?<![A-Za-z0-9_-])(?:[a-z0-9-]+:)*(?:${TAILWIND_COLOR_PREFIXES.join('|')})-(?:(?:${TAILWIND_RAW_COLOR_NAMES.filter((n) => n !== 'white' && n !== 'black').join('|')})-(?:50|100|200|300|400|500|600|700|800|900|950)|white|black)(?:/[0-9]{1,3})?(?![A-Za-z0-9_-])`,
  'g',
)
const BARE_100VH_RE = /(?<![A-Za-z0-9_-])100vh(?![A-Za-z0-9_-])/g
const MAGIC_Z_INDEX_RE = /(?<![A-Za-z0-9_-])(?:[a-z0-9-]+:)*z-\[\s*(?:\d{3,}|[6-9]\d)\s*\](?![A-Za-z0-9_-])/g

function collectSourceAndStyleFiles(dir: string): string[] {
  const out: string[] = []
  if (!fs.existsSync(dir)) return out
  for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
    const abs = path.join(dir, entry.name)
    if (entry.isDirectory()) {
      out.push(...collectSourceAndStyleFiles(abs))
    } else if (entry.isFile() && /\.(ts|tsx|css)$/.test(entry.name)) {
      out.push(abs)
    }
  }
  return out.sort()
}

function isLineExempt(relPath: string, lineText: string): boolean {
  return NON_CSS_COLOR_EXEMPT_PATTERNS.some(
    (entry) => entry.file === relPath && entry.linePattern.test(lineText),
  )
}

export function checkDesignTokenFile(relPath: string, content: string): DesignTokenViolation[] {
  if (TOKEN_AUTHORITY_FILES.has(relPath)) return []
  if (/\.(test|spec)\.(ts|tsx)$/.test(relPath) || relPath.startsWith('src/test/')) return []
  if (relPath.startsWith('src/api/generated/') || relPath.startsWith('src/locales/')) return []

  const violations: DesignTokenViolation[] = []
  const lines = content.split('\n')

  for (let i = 0; i < lines.length; i += 1) {
    const lineText = lines[i]
    const trimmed = lineText.trim()
    if (trimmed.startsWith('//') || trimmed.startsWith('*') || trimmed.startsWith('/*')) continue
    if (isLineExempt(relPath, lineText)) continue

    RAW_HEX_RE.lastIndex = 0
    let m: RegExpExecArray | null
    while ((m = RAW_HEX_RE.exec(lineText)) !== null) {
      violations.push({
        rule: 'no-raw-hex-color',
        file: relPath,
        line: i + 1,
        message: `Raw hex color "${m[0]}" forbidden outside src/styles/tokens.css`,
      })
    }

    RAW_COLOR_FN_RE.lastIndex = 0
    while ((m = RAW_COLOR_FN_RE.exec(lineText)) !== null) {
      violations.push({
        rule: 'no-raw-css-color-fn',
        file: relPath,
        line: i + 1,
        message: `Raw CSS color function "${m[0]}...)" forbidden outside src/styles/tokens.css`,
      })
    }

    BARE_100VH_RE.lastIndex = 0
    while (BARE_100VH_RE.exec(lineText) !== null) {
      violations.push({
        rule: 'no-bare-100vh',
        file: relPath,
        line: i + 1,
        message: 'Bare "100vh" forbidden; use "100dvh", "100svh", or a layout token',
      })
    }

    if (relPath.endsWith('.tsx') || relPath.endsWith('.ts')) {
      TAILWIND_RAW_COLOR_RE.lastIndex = 0
      while ((m = TAILWIND_RAW_COLOR_RE.exec(lineText)) !== null) {
        violations.push({
          rule: 'no-tailwind-raw-color-utility',
          file: relPath,
          line: i + 1,
          message: `Raw Tailwind color utility "${m[0]}" forbidden; use semantic var(--app-*) token utilities`,
        })
      }

      MAGIC_Z_INDEX_RE.lastIndex = 0
      while ((m = MAGIC_Z_INDEX_RE.exec(lineText)) !== null) {
        violations.push({
          rule: 'no-magic-z-index',
          file: relPath,
          line: i + 1,
          message: `Magic high arbitrary z-index "${m[0]}" forbidden; use standard z-scale tokens (z-10..z-50)`,
        })
      }
    }
  }

  for (const contract of DESIGN_TOKEN_RUNTIME_CONTRACTS) {
    if (contract.file === relPath && contract.forbiddenPattern.test(content)) {
      violations.push({
        rule: 'runtime-token-contract',
        file: relPath,
        message: contract.message,
      })
    }
  }

  return violations
}

export function checkDesignTokenGovernance(frontendRoot: string): DesignTokenViolation[] {
  const srcDir = path.join(frontendRoot, 'src')
  const violations: DesignTokenViolation[] = []
  for (const abs of collectSourceAndStyleFiles(srcDir)) {
    const rel = path.relative(frontendRoot, abs).split(path.sep).join('/')
    const content = fs.readFileSync(abs, 'utf8')
    violations.push(...checkDesignTokenFile(rel, content))
  }
  return violations
}

const isMain =
  typeof process !== 'undefined' &&
  Boolean(process.argv[1]) &&
  path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)

if (isMain) {
  const frontendRoot = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..')
  const violations = checkDesignTokenGovernance(frontendRoot)
  if (violations.length === 0) {
    console.log('✓ Design token governance passed (single color authority, 0 violations)')
    process.exit(0)
  }
  console.error(`✗ Design token governance failed with ${violations.length} violation(s):`)
  for (const v of violations) {
    const loc = v.line ? `${v.file}:${v.line}` : v.file
    console.error(`  [${v.rule}] ${loc} — ${v.message}`)
  }
  process.exit(1)
}
