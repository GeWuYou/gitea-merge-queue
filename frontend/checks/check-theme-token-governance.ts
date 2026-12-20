import fs from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import * as csstree from 'css-tree'

export interface ThemeTokenViolation {
  rule:
    | 'missing-required-token'
    | 'chart-token-accent-override'
    | 'incomplete-accent-preset'
    | 'undefined-token-reference'
  file: string
  message: string
}

export const REQUIRED_LIGHT_AND_DARK_TOKENS = [
  '--app-bg',
  '--app-surface',
  '--app-surface-raised',
  '--app-surface-muted',
  '--app-surface-hover',
  '--app-header-bg',
  '--app-fg',
  '--app-fg-muted',
  '--app-fg-faint',
  '--app-border',
  '--app-border-strong',
  '--app-border-control',
  '--app-shadow-card',
  '--app-shadow-floating',
  '--app-success',
  '--app-warning',
  '--app-danger',
  '--app-info',
  '--app-on-primary',
  '--app-on-danger',
  '--app-switch-thumb',
  '--app-scrim',
  '--app-primary',
  '--app-primary-hover',
  '--app-primary-text',
  '--app-accent-secondary',
  '--app-swatch-cobalt',
  '--app-swatch-sakura',
  '--app-swatch-astral',
  '--app-swatch-emerald',
  '--app-chart-merged',
  '--app-chart-updates',
  '--app-chart-updates-soft',
  '--app-chart-updates-border',
  '--app-chart-ejected',
  '--app-chart-saved-ci',
  '--app-chart-timeout',
  '--app-chart-missing',
  '--app-chart-push',
  '--app-chart-rejected',
  '--app-chart-neutral',
  '--app-auth-card-bg',
  '--app-auth-card-border',
  '--app-auth-card-shadow',
  '--app-scrollbar-thumb',
  '--app-scrollbar-thumb-hover',
] as const

export const REQUIRED_ACCENT_OVERRIDE_TOKENS = [
  '--app-primary',
  '--app-primary-hover',
  '--app-primary-text',
  '--app-accent-secondary',
] as const

export const NON_DEFAULT_ACCENTS = ['sakura', 'astral', 'emerald'] as const

function collectFiles(dir: string, exts: readonly string[]): string[] {
  const out: string[] = []
  if (!fs.existsSync(dir)) return out
  for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
    const abs = path.join(dir, entry.name)
    if (entry.isDirectory()) {
      out.push(...collectFiles(abs, exts))
    } else if (entry.isFile() && exts.some((ext) => entry.name.endsWith(ext))) {
      out.push(abs)
    }
  }
  return out.sort()
}

export function checkThemeTokenGovernance(frontendRoot: string): ThemeTokenViolation[] {
  const violations: ThemeTokenViolation[] = []
  const tokensRel = 'src/styles/tokens.css'
  const tokensPath = path.join(frontendRoot, tokensRel)

  if (!fs.existsSync(tokensPath)) {
    return [{ rule: 'missing-required-token', file: tokensRel, message: 'Missing src/styles/tokens.css' }]
  }

  const cssText = fs.readFileSync(tokensPath, 'utf8')
  const ast = csstree.parse(cssText, { filename: tokensRel })

  const lightRootVars = new Set<string>()
  const darkRootVars = new Set<string>()
  const allDefinedVars = new Set<string>()
  const accentLightVars = new Map<string, Set<string>>()
  const accentDarkVars = new Map<string, Set<string>>()

  csstree.walk(ast, {
    visit: 'Rule',
    enter(node) {
      if (node.type !== 'Rule' || node.prelude.type !== 'SelectorList') return
      const selectors = csstree
        .generate(node.prelude)
        .split(',')
        .map((s) => s.trim())

      const decls: string[] = []
      csstree.walk(node.block, {
        visit: 'Declaration',
        enter(decl) {
          if (decl.type === 'Declaration' && decl.property.startsWith('--')) {
            decls.push(decl.property)
            allDefinedVars.add(decl.property)
          }
        },
      })

      for (const sel of selectors) {
        if (sel === ':root') {
          decls.forEach((d) => lightRootVars.add(d))
        }
        if (sel === ":root[data-theme='dark']" || sel === ':root[data-theme="dark"]' || sel === ':root.dark') {
          decls.forEach((d) => darkRootVars.add(d))
        }

        const accentMatch = sel.match(/\[data-accent=['"]?([a-z0-9-]+)['"]?\]/)
        if (accentMatch) {
          const accent = accentMatch[1]
          const isDark = sel.includes("data-theme='dark'") || sel.includes('data-theme="dark"') || sel.includes('.dark')
          const bucket = isDark ? accentDarkVars : accentLightVars
          if (!bucket.has(accent)) bucket.set(accent, new Set())
          const targetSet = bucket.get(accent)!
          for (const d of decls) {
            targetSet.add(d)
            if (d.startsWith('--app-chart-')) {
              violations.push({
                rule: 'chart-token-accent-override',
                file: tokensRel,
                message: `Data-viz token "${d}" must never be overridden inside accent selector "${sel}"`,
              })
            }
          }
        }
      }
    },
  })

  for (const token of REQUIRED_LIGHT_AND_DARK_TOKENS) {
    if (!lightRootVars.has(token)) {
      violations.push({
        rule: 'missing-required-token',
        file: tokensRel,
        message: `Missing required Light mode token "${token}" in :root`,
      })
    }
    if (!darkRootVars.has(token)) {
      violations.push({
        rule: 'missing-required-token',
        file: tokensRel,
        message: `Missing required Dark mode token "${token}" in :root[data-theme='dark']`,
      })
    }
  }

  for (const accent of NON_DEFAULT_ACCENTS) {
    const lightSet = accentLightVars.get(accent)
    const darkSet = accentDarkVars.get(accent)
    for (const token of REQUIRED_ACCENT_OVERRIDE_TOKENS) {
      if (!lightSet?.has(token)) {
        violations.push({
          rule: 'incomplete-accent-preset',
          file: tokensRel,
          message: `Accent preset "${accent}" (light) is missing override for "${token}"`,
        })
      }
      if (!darkSet?.has(token)) {
        violations.push({
          rule: 'incomplete-accent-preset',
          file: tokensRel,
          message: `Accent preset "${accent}" (dark) is missing override for "${token}"`,
        })
      }
    }
  }

  // Verify every var(--app-*) referenced in src/ is defined in tokens.css
  const srcDir = path.join(frontendRoot, 'src')
  const files = collectFiles(srcDir, ['.ts', '.tsx', '.css'])
  const refRe = /\bvar\(\s*(--app-[a-z0-9-]+)\b/g
  const runtimeGetRe = /getPropertyValue\(\s*['"](--app-[a-z0-9-]+)['"]\s*\)/g

  for (const abs of files) {
    const rel = path.relative(frontendRoot, abs).split(path.sep).join('/')
    if (/\.(test|spec)\.(ts|tsx)$/.test(rel)) continue
    const content = fs.readFileSync(abs, 'utf8')
    for (const re of [refRe, runtimeGetRe]) {
      re.lastIndex = 0
      let m: RegExpExecArray | null
      while ((m = re.exec(content)) !== null) {
        const varName = m[1]
        if (!allDefinedVars.has(varName)) {
          violations.push({
            rule: 'undefined-token-reference',
            file: rel,
            message: `Referenced CSS token "${varName}" is not defined in ${tokensRel}`,
          })
        }
      }
    }
  }

  return violations
}

const isMain =
  typeof process !== 'undefined' &&
  Boolean(process.argv[1]) &&
  path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)

if (isMain) {
  const frontendRoot = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..')
  const violations = checkThemeTokenGovernance(frontendRoot)
  if (violations.length === 0) {
    console.log('✓ Theme token governance passed (0 violations)')
    process.exit(0)
  }
  console.error(`✗ Theme token governance failed with ${violations.length} violation(s):`)
  for (const v of violations) {
    console.error(`  [${v.rule}] ${v.file} — ${v.message}`)
  }
  process.exit(1)
}
