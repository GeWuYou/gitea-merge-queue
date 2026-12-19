import fs from 'node:fs'
import path from 'node:path'
import { fileURLToPath, pathToFileURL } from 'node:url'

export type GovernanceRuleId =
  | 'i18n-key-parity'
  | 'datetime-locale-helper'
  | 'no-static-logo-img'
  | 'no-native-select'
  | 'no-hardcoded-a11y-or-toast'
  | 'table-mobile-fallback'
  | 'shared-pagination-only'
  | 'no-raw-hex-in-modules'
  | 'document-lang-sync'

export interface GovernanceViolation {
  rule: GovernanceRuleId
  file: string
  line?: number
  message: string
}

function isPlainObject(val: unknown): val is Record<string, unknown> {
  return typeof val === 'object' && val !== null && !Array.isArray(val)
}

function extractPlaceholders(str: string): string[] {
  const found = new Set<string>()
  const re = /\{([A-Za-z0-9_]+)\}/g
  let match: RegExpExecArray | null
  while ((match = re.exec(str)) !== null) {
    found.add(match[1])
  }
  return [...found].sort()
}

export function checkI18nParity(
  zhObj: Record<string, unknown>,
  enObj: Record<string, unknown>,
  fileLabel = 'src/locales/{zh-CN,en}.ts',
): GovernanceViolation[] {
  const violations: GovernanceViolation[] = []

  function walk(a: Record<string, unknown>, b: Record<string, unknown>, prefix: string) {
    const keys = new Set([...Object.keys(a), ...Object.keys(b)])
    for (const key of [...keys].sort()) {
      const fullKey = prefix ? `${prefix}.${key}` : key
      const hasA = Object.prototype.hasOwnProperty.call(a, key)
      const hasB = Object.prototype.hasOwnProperty.call(b, key)
      if (!hasA) {
        violations.push({
          rule: 'i18n-key-parity',
          file: fileLabel,
          message: `Missing key "${fullKey}" in zh-CN.ts (present in en.ts)`,
        })
        continue
      }
      if (!hasB) {
        violations.push({
          rule: 'i18n-key-parity',
          file: fileLabel,
          message: `Missing key "${fullKey}" in en.ts (present in zh-CN.ts)`,
        })
        continue
      }
      const valA = a[key]
      const valB = b[key]
      if (isPlainObject(valA) && isPlainObject(valB)) {
        walk(valA, valB, fullKey)
      } else if (typeof valA === 'string' && typeof valB === 'string') {
        const phA = extractPlaceholders(valA)
        const phB = extractPlaceholders(valB)
        if (phA.join(',') !== phB.join(',')) {
          violations.push({
            rule: 'i18n-key-parity',
            file: fileLabel,
            message: `Placeholder mismatch at "${fullKey}": zh-CN has [${phA.join(', ')}], en has [${phB.join(', ')}]`,
          })
        }
      } else if (typeof valA !== typeof valB || isPlainObject(valA) !== isPlainObject(valB)) {
        violations.push({
          rule: 'i18n-key-parity',
          file: fileLabel,
          message: `Type mismatch at "${fullKey}" between zh-CN.ts and en.ts`,
        })
      }
    }
  }

  walk(zhObj, enObj, '')
  return violations
}

function lineNumberAt(content: string, index: number): number {
  let line = 1
  for (let i = 0; i < index && i < content.length; i += 1) {
    if (content.charCodeAt(i) === 10) line += 1
  }
  return line
}

function findSingleArgFormatRelativeTimeCalls(content: string): number[] {
  const lines: number[] = []
  const re = /\bformatRelativeTime\s*\(/g
  let match: RegExpExecArray | null
  while ((match = re.exec(content)) !== null) {
    const startIdx = match.index
    const before = content.slice(Math.max(0, startIdx - 20), startIdx)
    if (/\bfunction\s+$/.test(before)) continue

    let idx = re.lastIndex
    let depth = 1
    let topLevelCommas = 0
    let hasContent = false
    let quote: string | null = null

    while (idx < content.length && depth > 0) {
      const ch = content[idx]
      if (quote) {
        if (ch === '\\') {
          idx += 2
          continue
        }
        if (ch === quote) quote = null
      } else if (ch === '\'' || ch === '"' || ch === '`') {
        quote = ch
        hasContent = true
      } else if (ch === '(' || ch === '[' || ch === '{') {
        depth += 1
        hasContent = true
      } else if (ch === ')' || ch === ']' || ch === '}') {
        depth -= 1
      } else if (ch === ',' && depth === 1) {
        topLevelCommas += 1
      } else if (!/\s/.test(ch)) {
        hasContent = true
      }
      idx += 1
    }

    if (depth === 0 && hasContent && topLevelCommas === 0) {
      lines.push(lineNumberAt(content, startIdx))
    }
  }
  return lines
}

function collectSourceFiles(dir: string): string[] {
  const results: string[] = []
  if (!fs.existsSync(dir)) return results
  const entries = fs.readdirSync(dir, { withFileTypes: true })
  for (const entry of entries) {
    const fullPath = path.join(dir, entry.name)
    if (entry.isDirectory()) {
      results.push(...collectSourceFiles(fullPath))
    } else if (entry.isFile() && /\.(ts|tsx)$/.test(entry.name)) {
      results.push(fullPath)
    }
  }
  return results.sort()
}

function toPosixRel(rootDir: string, absPath: string): string {
  return path.relative(rootDir, absPath).split(path.sep).join('/')
}

export function checkSourceFile(relPath: string, content: string): GovernanceViolation[] {
  const violations: GovernanceViolation[] = []
  const isTest = /\.(test|spec)\.(ts|tsx)$/.test(relPath) || relPath.startsWith('src/test/')
  const isGenerated = relPath.startsWith('src/api/generated/')

  if (isTest || isGenerated) {
    return violations
  }

  // Rule 2: datetime-locale-helper
  if (relPath !== 'src/lib/utils.ts') {
    const bareLocaleRe = /\.(toLocaleString|toLocaleDateString|toLocaleTimeString)\s*\(/g
    let m: RegExpExecArray | null
    while ((m = bareLocaleRe.exec(content)) !== null) {
      violations.push({
        rule: 'datetime-locale-helper',
        file: relPath,
        line: lineNumberAt(content, m.index),
        message: `Forbidden bare .${m[1]}() call; use formatDateTime/formatDateOnly/formatTimeOnly from @/lib/utils`,
      })
    }

    const intlDtRe = /\bnew\s+Intl\.DateTimeFormat\s*\(/g
    while ((m = intlDtRe.exec(content)) !== null) {
      violations.push({
        rule: 'datetime-locale-helper',
        file: relPath,
        line: lineNumberAt(content, m.index),
        message: 'Forbidden direct new Intl.DateTimeFormat(); use centralized helpers from @/lib/utils',
      })
    }

    for (const line of findSingleArgFormatRelativeTimeCalls(content)) {
      violations.push({
        rule: 'datetime-locale-helper',
        file: relPath,
        line,
        message: 'formatRelativeTime() must pass explicit locale as the second argument',
      })
    }
  }

  // Rule 3: no-static-logo-img
  {
    const logoRe = /\/logo\.png\b/g
    let m: RegExpExecArray | null
    while ((m = logoRe.exec(content)) !== null) {
      violations.push({
        rule: 'no-static-logo-img',
        file: relPath,
        line: lineNumberAt(content, m.index),
        message: 'Forbidden static /logo.png image reference; use <BrandMark /> instead',
      })
    }
  }

  // Rule 4: no-native-select
  {
    const selectRe = /<select(?:\s|>|\/)/g
    let m: RegExpExecArray | null
    while ((m = selectRe.exec(content)) !== null) {
      violations.push({
        rule: 'no-native-select',
        file: relPath,
        line: lineNumberAt(content, m.index),
        message: 'Forbidden native <select> element; use <AppSelect /> instead',
      })
    }
  }

  // Rule 5: no-hardcoded-a11y-or-toast
  if (relPath.startsWith('src/components/') || relPath.startsWith('src/modules/')) {
    const a11yRe = /\b(aria-label|title)\s*=\s*(?:"([^"]*)"|'([^']*)')/g
    let m: RegExpExecArray | null
    while ((m = a11yRe.exec(content)) !== null) {
      const literal = m[2] ?? m[3] ?? ''
      if (/[A-Za-z]/.test(literal)) {
        violations.push({
          rule: 'no-hardcoded-a11y-or-toast',
          file: relPath,
          line: lineNumberAt(content, m.index),
          message: `Hardcoded ASCII literal in ${m[1]}="${literal}"; localize via getMessages(locale)`,
        })
      }
    }

    const toastRe = /\bshowToast\s*\(\s*(?:'[^']*'|"[^"]*"|[^,]+)\s*,\s*(?:'([^']*)'|"([^"]*)")/g
    while ((m = toastRe.exec(content)) !== null) {
      const literal = m[1] ?? m[2] ?? ''
      if (/[A-Za-z]/.test(literal)) {
        violations.push({
          rule: 'no-hardcoded-a11y-or-toast',
          file: relPath,
          line: lineNumberAt(content, m.index),
          message: `Hardcoded ASCII literal in showToast(..., "${literal}"); localize via getMessages(locale)`,
        })
      }
    }
  }

  // Rule 6: table-mobile-fallback
  if (relPath.startsWith('src/modules/') && relPath.endsWith('.tsx')) {
    if (/<table(?:\s|>)/.test(content) && !/data-testid=["'][a-z0-9-]+-mobile-cards["']/.test(content)) {
      violations.push({
        rule: 'table-mobile-fallback',
        file: relPath,
        message: 'Module containing <table> must include a responsive fallback with data-testid="...-mobile-cards"',
      })
    }
  }

  // Rule 7: shared-pagination-only
  if (relPath !== 'src/components/ui/AppPagination.tsx' && !relPath.startsWith('src/locales/')) {
    const adHocPagRe = /\b(prevPage|nextPage)\b/g
    let m: RegExpExecArray | null
    while ((m = adHocPagRe.exec(content)) !== null) {
      violations.push({
        rule: 'shared-pagination-only',
        file: relPath,
        line: lineNumberAt(content, m.index),
        message: `Ad-hoc pagination reference "${m[1]}" forbidden outside AppPagination.tsx`,
      })
    }
  }

  // Rule 8: no-raw-hex-in-modules
  if (relPath.startsWith('src/modules/')) {
    const hexRe = /(?<![A-Za-z0-9_])#(?:[0-9a-fA-F]{3}|[0-9a-fA-F]{6}|[0-9a-fA-F]{8})\b/g
    let m: RegExpExecArray | null
    while ((m = hexRe.exec(content)) !== null) {
      violations.push({
        rule: 'no-raw-hex-in-modules',
        file: relPath,
        line: lineNumberAt(content, m.index),
        message: `Raw hex color "${m[0]}" forbidden in src/modules/; use CSS design tokens`,
      })
    }
  }

  // Rule 9: document-lang-sync
  if (relPath === 'src/stores/uiStore.ts') {
    if (!/documentElement\.lang\s*=/.test(content)) {
      violations.push({
        rule: 'document-lang-sync',
        file: relPath,
        message: 'src/stores/uiStore.ts must sync document.documentElement.lang with active locale',
      })
    }
  }

  return violations
}

export async function runGovernanceChecks(frontendRoot: string): Promise<GovernanceViolation[]> {
  const violations: GovernanceViolation[] = []
  const srcDir = path.join(frontendRoot, 'src')

  // Rule 1: i18n-key-parity
  const zhPath = path.join(srcDir, 'locales', 'zh-CN.ts')
  const enPath = path.join(srcDir, 'locales', 'en.ts')
  if (fs.existsSync(zhPath) && fs.existsSync(enPath)) {
    const cacheBust = `?t=${Date.now()}-${Math.random().toString(36).slice(2)}`
    const zhMod = (await import(`${pathToFileURL(zhPath).href}${cacheBust}`)) as { zhCN?: Record<string, unknown> }
    const enMod = (await import(`${pathToFileURL(enPath).href}${cacheBust}`)) as { en?: Record<string, unknown> }
    if (!zhMod.zhCN || !enMod.en) {
      violations.push({
        rule: 'i18n-key-parity',
        file: 'src/locales/{zh-CN,en}.ts',
        message: 'Expected named exports zhCN in zh-CN.ts and en in en.ts',
      })
    } else {
      violations.push(...checkI18nParity(zhMod.zhCN, enMod.en))
    }
  } else {
    violations.push({
      rule: 'i18n-key-parity',
      file: 'src/locales/{zh-CN,en}.ts',
      message: 'Missing locale files src/locales/zh-CN.ts or src/locales/en.ts',
    })
  }

  const uiStorePath = path.join(srcDir, 'stores', 'uiStore.ts')
  if (!fs.existsSync(uiStorePath)) {
    violations.push({
      rule: 'document-lang-sync',
      file: 'src/stores/uiStore.ts',
      message: 'Missing src/stores/uiStore.ts',
    })
  }

  for (const absPath of collectSourceFiles(srcDir)) {
    const relPath = toPosixRel(frontendRoot, absPath)
    const content = fs.readFileSync(absPath, 'utf8')
    violations.push(...checkSourceFile(relPath, content))
  }

  return violations
}

const isMain =
  typeof process !== 'undefined' &&
  Boolean(process.argv[1]) &&
  path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)

if (isMain) {
  const frontendRoot = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..')
  runGovernanceChecks(frontendRoot)
    .then((violations) => {
      if (violations.length === 0) {
        console.log('✓ UI governance checks passed (9 rules, 0 violations)')
        process.exit(0)
      }
      console.error(`✗ UI governance check failed with ${violations.length} violation(s):`)
      for (const v of violations) {
        const loc = v.line ? `${v.file}:${v.line}` : v.file
        console.error(`  [${v.rule}] ${loc} — ${v.message}`)
      }
      process.exit(1)
    })
    .catch((err) => {
      console.error('✗ UI governance check crashed:', err)
      process.exit(1)
    })
}
