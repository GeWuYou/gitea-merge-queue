import fs from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'

export type BoundaryRuleId =
  | 'ui-layer-no-modules-or-api'
  | 'data-layer-no-modules-or-api'
  | 'lib-layer-no-modules'
  | 'three-lazy-only'
  | 'no-cross-module-deep-import'

export interface BoundaryViolation {
  rule: BoundaryRuleId
  file: string
  line: number
  specifier: string
  message: string
}

const STATIC_IMPORT_RE =
  /^\s*import\s+(?:type\s+)?(?:[\s\S]*?\s+from\s+)?['"]([^'"]+)['"]|^\s*export\s+(?:type\s+)?(?:[\s\S]*?\s+from\s+)['"]([^'"]+)['"]/gm

function lineNumberAt(content: string, index: number): number {
  let line = 1
  for (let i = 0; i < index && i < content.length; i += 1) {
    if (content.charCodeAt(i) === 10) line += 1
  }
  return line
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

function resolveImportToSrcRel(relFile: string, specifier: string): string | null {
  if (specifier.startsWith('@/')) {
    return `src/${specifier.slice(2)}`
  }
  if (specifier.startsWith('.')) {
    const joined = path.posix.normalize(path.posix.join(path.posix.dirname(relFile), specifier))
    return joined
  }
  return null
}

export function checkModuleBoundariesFile(relPath: string, content: string): BoundaryViolation[] {
  if (/\.(test|spec)\.(ts|tsx)$/.test(relPath) || relPath.startsWith('src/test/')) return []
  if (relPath.startsWith('src/api/generated/')) return []

  const violations: BoundaryViolation[] = []
  STATIC_IMPORT_RE.lastIndex = 0
  let m: RegExpExecArray | null

  while ((m = STATIC_IMPORT_RE.exec(content)) !== null) {
    const specifier = m[1] ?? m[2]
    if (!specifier) continue
    const line = lineNumberAt(content, m.index)
    const resolved = resolveImportToSrcRel(relPath, specifier)

    // 1. three.js may only be statically imported inside AuthParticleStage.tsx
    if (
      (specifier === 'three' || specifier.startsWith('three/')) &&
      relPath !== 'src/components/layout/AuthParticleStage.tsx'
    ) {
      violations.push({
        rule: 'three-lazy-only',
        file: relPath,
        line,
        specifier,
        message: 'Static import of "three" is restricted to lazy-loaded AuthParticleStage.tsx',
      })
    }

    // 2. AuthParticleStage must never be statically imported (must remain React.lazy)
    if (resolved && resolved.endsWith('components/layout/AuthParticleStage')) {
      violations.push({
        rule: 'three-lazy-only',
        file: relPath,
        line,
        specifier,
        message: 'AuthParticleStage must only be loaded via React.lazy(() => import("./AuthParticleStage"))',
      })
    }

    if (!resolved) continue

    // 3. components/ui cannot import modules/* or api/*
    if (relPath.startsWith('src/components/ui/')) {
      if (resolved.startsWith('src/modules/') || resolved.startsWith('src/api/')) {
        violations.push({
          rule: 'ui-layer-no-modules-or-api',
          file: relPath,
          line,
          specifier,
          message: 'Primitive UI components in src/components/ui/ cannot depend on src/modules/ or src/api/',
        })
      }
    }

    // 4. components/data cannot import modules/* or api/*
    if (relPath.startsWith('src/components/data/')) {
      if (resolved.startsWith('src/modules/') || resolved.startsWith('src/api/')) {
        violations.push({
          rule: 'data-layer-no-modules-or-api',
          file: relPath,
          line,
          specifier,
          message: 'Generic data components in src/components/data/ cannot depend on src/modules/ or src/api/',
        })
      }
    }

    // 5. lib/* cannot import modules/*
    if (relPath.startsWith('src/lib/') && resolved.startsWith('src/modules/')) {
      violations.push({
        rule: 'lib-layer-no-modules',
        file: relPath,
        line,
        specifier,
        message: 'Shared utilities in src/lib/ cannot depend on src/modules/',
      })
    }

    // 6. Cross-module imports: modules/A should not deep-import modules/B internals
    const selfModMatch = relPath.match(/^src\/modules\/([^/]+)\//)
    const targetModMatch = resolved.match(/^src\/modules\/([^/]+)\/(.+)$/)
    if (selfModMatch && targetModMatch && selfModMatch[1] !== targetModMatch[1]) {
      // Allow explicit documented cross-module shared widgets
      const allowedCrossWidgets = new Set([
        'src/modules/queues/QueueDiagnosticButton',
        'src/modules/dashboard/StateStepper',
      ])
      if (!allowedCrossWidgets.has(resolved)) {
        violations.push({
          rule: 'no-cross-module-deep-import',
          file: relPath,
          line,
          specifier,
          message: `Cross-module import from "${selfModMatch[1]}" into "${resolved}" is forbidden; promote shared code to src/components/ or src/lib/`,
        })
      }
    }
  }

  return violations
}

export function checkModuleBoundaries(frontendRoot: string): BoundaryViolation[] {
  const srcDir = path.join(frontendRoot, 'src')
  const violations: BoundaryViolation[] = []
  for (const abs of collectSourceFiles(srcDir)) {
    const rel = path.relative(frontendRoot, abs).split(path.sep).join('/')
    const content = fs.readFileSync(abs, 'utf8')
    violations.push(...checkModuleBoundariesFile(rel, content))
  }
  return violations
}

const isMain =
  typeof process !== 'undefined' &&
  Boolean(process.argv[1]) &&
  path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)

if (isMain) {
  const frontendRoot = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..')
  const violations = checkModuleBoundaries(frontendRoot)
  if (violations.length === 0) {
    console.log('✓ Module boundary governance passed (0 violations)')
    process.exit(0)
  }
  console.error(`✗ Module boundary governance failed with ${violations.length} violation(s):`)
  for (const v of violations) {
    console.error(`  [${v.rule}] ${v.file}:${v.line} (${v.specifier}) — ${v.message}`)
  }
  process.exit(1)
}
