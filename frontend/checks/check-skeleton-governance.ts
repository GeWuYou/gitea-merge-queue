import fs from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import ts from 'typescript'

export type SkeletonRuleId = 'no-adhoc-animate-pulse' | 'skeleton-slot-contract'

export interface SkeletonViolation {
  rule: SkeletonRuleId
  file: string
  line?: number
  message: string
}

function collectSourceFiles(dir: string): string[] {
  const out: string[] = []
  if (!fs.existsSync(dir)) return out
  for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
    const abs = path.join(dir, entry.name)
    if (entry.isDirectory()) out.push(...collectSourceFiles(abs))
    else if (entry.isFile() && /\.(ts|tsx)$/.test(entry.name)) out.push(abs)
  }
  return out.sort()
}

export function checkSkeletonFile(relPath: string, content: string): SkeletonViolation[] {
  if (/\.(test|spec)\.(ts|tsx)$/.test(relPath) || relPath.startsWith('src/test/')) return []
  if (relPath.startsWith('src/api/generated/')) return []

  const violations: SkeletonViolation[] = []
  const kind = relPath.endsWith('.tsx') ? ts.ScriptKind.TSX : ts.ScriptKind.TS
  const sf = ts.createSourceFile(relPath, content, ts.ScriptTarget.Latest, true, kind)

  if (relPath === 'src/components/ui/controls.tsx') {
    let foundSkeletonSlot = false
    function inspectControls(node: ts.Node) {
      if (ts.isJsxAttribute(node) && ts.isIdentifier(node.name) && node.name.text === 'data-slot') {
        if (node.initializer && ts.isStringLiteral(node.initializer) && node.initializer.text === 'skeleton') {
          foundSkeletonSlot = true
        }
      }
      ts.forEachChild(node, inspectControls)
    }
    inspectControls(sf)
    if (!foundSkeletonSlot) {
      violations.push({
        rule: 'skeleton-slot-contract',
        file: relPath,
        message: 'Shared <Skeleton /> in src/components/ui/controls.tsx must preserve data-slot="skeleton"',
      })
    }
    return violations
  }

  if (relPath.startsWith('src/components/ui/')) return []

  function inspectLiterals(node: ts.Node) {
    if (
      ts.isStringLiteral(node) ||
      ts.isNoSubstitutionTemplateLiteral(node) ||
      ts.isTemplateHead(node) ||
      ts.isTemplateMiddle(node) ||
      ts.isTemplateTail(node)
    ) {
      if (/\banimate-pulse\b/.test(node.text)) {
        const line = sf.getLineAndCharacterOfPosition(node.getStart(sf)).line + 1
        violations.push({
          rule: 'no-adhoc-animate-pulse',
          file: relPath,
          line,
          message:
            'Ad-hoc "animate-pulse" placeholder forbidden outside src/components/ui/; use shared <Skeleton /> (data-slot="skeleton")',
        })
      }
    }
    ts.forEachChild(node, inspectLiterals)
  }

  inspectLiterals(sf)
  return violations
}

export function checkSkeletonGovernance(frontendRoot: string): SkeletonViolation[] {
  const srcDir = path.join(frontendRoot, 'src')
  const violations: SkeletonViolation[] = []
  const controlsPath = path.join(srcDir, 'components/ui/controls.tsx')
  if (!fs.existsSync(controlsPath)) {
    violations.push({
      rule: 'skeleton-slot-contract',
      file: 'src/components/ui/controls.tsx',
      message: 'Missing src/components/ui/controls.tsx defining shared <Skeleton />',
    })
  }
  for (const abs of collectSourceFiles(srcDir)) {
    const rel = path.relative(frontendRoot, abs).split(path.sep).join('/')
    const content = fs.readFileSync(abs, 'utf8')
    violations.push(...checkSkeletonFile(rel, content))
  }
  return violations
}

const isMain =
  typeof process !== 'undefined' &&
  Boolean(process.argv[1]) &&
  path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)

if (isMain) {
  const frontendRoot = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..')
  const violations = checkSkeletonGovernance(frontendRoot)
  if (violations.length === 0) {
    console.log('✓ Skeleton governance passed (shared <Skeleton /> with data-slot="skeleton", 0 violations)')
    process.exit(0)
  }
  console.error(`✗ Skeleton governance failed with ${violations.length} violation(s):`)
  for (const v of violations) {
    const loc = v.line ? `${v.file}:${v.line}` : v.file
    console.error(`  [${v.rule}] ${loc} — ${v.message}`)
  }
  process.exit(1)
}
