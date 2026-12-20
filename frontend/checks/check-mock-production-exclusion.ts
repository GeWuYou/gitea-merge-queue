import fs from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import ts from 'typescript'

export type MockExclusionRuleId =
  | 'no-mock-file-in-runtime-src'
  | 'no-mock-import-in-runtime-src'
  | 'missing-dist-manifest'
  | 'no-mock-chunk-in-dist'
  | 'no-mock-token-in-dist'

export interface MockExclusionViolation {
  rule: MockExclusionRuleId
  file: string
  line?: number
  message: string
}

interface ManifestEntry {
  file: string
  src?: string
}

const RUNTIME_MOCK_FILE_RE = /(?:^|\/)(?:__mocks__|mocks?|fixtures?)\/|\.(?:mock|fixture)\.(?:ts|tsx)$/
const FORBIDDEN_IMPORT_PATTERNS: readonly RegExp[] = [
  /(?:^|\/)(?:__mocks__|mocks?|fixtures?)(?:\/|$)/,
  /\.(?:mock|fixture)(?:\.(?:ts|tsx|js|mjs))?$/,
  /^(?:@\/test\/|(?:\.\.?\/)+test\/)/,
  /^(?:vitest|@testing-library\/|msw(?:\/|$)|happy-dom(?:\/|$))/,
]

const FORBIDDEN_DIST_PATH_RE =
  /(?:__mocks__|\/mocks?\/|\/fixtures?\/|\.(?:mock|fixture|test|spec)\.|src\/test\/|(?:^|\/)(?:vitest|msw|@testing-library|happy-dom))/i

const FORBIDDEN_DIST_TOKENS: readonly string[] = [
  '@testing-library/',
  '__vitest_',
  'mockServiceWorker',
  'msw/browser',
  'setupWorker',
]

function collectFiles(dir: string, matcher: (name: string) => boolean): string[] {
  const out: string[] = []
  if (!fs.existsSync(dir)) return out
  for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
    const abs = path.join(dir, entry.name)
    if (entry.isDirectory()) out.push(...collectFiles(abs, matcher))
    else if (entry.isFile() && matcher(entry.name)) out.push(abs)
  }
  return out.sort()
}

export function checkMockSourceFile(relPath: string, content: string): MockExclusionViolation[] {
  if (/\.(test|spec)\.(ts|tsx)$/.test(relPath) || relPath.startsWith('src/test/')) return []
  if (relPath.startsWith('src/api/generated/')) return []

  const violations: MockExclusionViolation[] = []
  if (RUNTIME_MOCK_FILE_RE.test(relPath)) {
    violations.push({
      rule: 'no-mock-file-in-runtime-src',
      file: relPath,
      message: 'Mock or fixture module must live under src/test/ or *.test.* files, not runtime src/',
    })
  }

  const kind = relPath.endsWith('.tsx') ? ts.ScriptKind.TSX : ts.ScriptKind.TS
  const sf = ts.createSourceFile(relPath, content, ts.ScriptTarget.Latest, true, kind)

  const checkSpecifier = (specifier: string, node: ts.Node) => {
    if (FORBIDDEN_IMPORT_PATTERNS.some((re) => re.test(specifier))) {
      const line = sf.getLineAndCharacterOfPosition(node.getStart(sf)).line + 1
      violations.push({
        rule: 'no-mock-import-in-runtime-src',
        file: relPath,
        line,
        message: `Runtime source must not import test/mock module "${specifier}"`,
      })
    }
  }

  function visit(node: ts.Node) {
    if (ts.isImportDeclaration(node) && ts.isStringLiteral(node.moduleSpecifier)) {
      checkSpecifier(node.moduleSpecifier.text, node.moduleSpecifier)
    } else if (ts.isExportDeclaration(node) && node.moduleSpecifier && ts.isStringLiteral(node.moduleSpecifier)) {
      checkSpecifier(node.moduleSpecifier.text, node.moduleSpecifier)
    } else if (
      ts.isCallExpression(node) &&
      node.expression.kind === ts.SyntaxKind.ImportKeyword &&
      node.arguments.length === 1 &&
      ts.isStringLiteral(node.arguments[0])
    ) {
      checkSpecifier(node.arguments[0].text, node.arguments[0])
    }
    ts.forEachChild(node, visit)
  }

  visit(sf)
  return violations
}

export function checkMockDistOutput(
  frontendRoot: string,
  options: { requireDist?: boolean } = {},
): MockExclusionViolation[] {
  const distDir = path.join(frontendRoot, 'dist')
  const manifestPath = path.join(distDir, '.vite', 'manifest.json')
  const violations: MockExclusionViolation[] = []

  if (!fs.existsSync(manifestPath)) {
    if (options.requireDist) {
      violations.push({
        rule: 'missing-dist-manifest',
        file: 'dist/.vite/manifest.json',
        message: 'Missing Vite build manifest; run "bun run build" before mock production exclusion check',
      })
    }
    return violations
  }

  const manifest = JSON.parse(fs.readFileSync(manifestPath, 'utf8')) as Record<string, ManifestEntry>
  for (const [key, entry] of Object.entries(manifest)) {
    const candidates = [key, entry.src ?? '', entry.file]
    for (const candidate of candidates) {
      if (candidate && FORBIDDEN_DIST_PATH_RE.test(candidate)) {
        violations.push({
          rule: 'no-mock-chunk-in-dist',
          file: entry.file || key,
          message: `Built Vite manifest references dev/test mock or fixture path "${candidate}"`,
        })
        break
      }
    }
  }

  const assetsDir = path.join(distDir, 'assets')
  for (const abs of collectFiles(assetsDir, (name) => name.endsWith('.js'))) {
    const rel = path.relative(frontendRoot, abs).split(path.sep).join('/')
    const js = fs.readFileSync(abs, 'utf8')
    for (const token of FORBIDDEN_DIST_TOKENS) {
      if (js.includes(token)) {
        violations.push({
          rule: 'no-mock-token-in-dist',
          file: rel,
          message: `Built production bundle leaked forbidden test/mock token "${token}"`,
        })
      }
    }
  }

  return violations
}

export function checkMockProductionExclusion(
  frontendRoot: string,
  options: { requireDist?: boolean } = {},
): MockExclusionViolation[] {
  const srcDir = path.join(frontendRoot, 'src')
  const violations: MockExclusionViolation[] = []
  for (const abs of collectFiles(srcDir, (name) => /\.(ts|tsx)$/.test(name))) {
    const rel = path.relative(frontendRoot, abs).split(path.sep).join('/')
    const content = fs.readFileSync(abs, 'utf8')
    violations.push(...checkMockSourceFile(rel, content))
  }
  violations.push(...checkMockDistOutput(frontendRoot, options))
  return violations
}

const isMain =
  typeof process !== 'undefined' &&
  Boolean(process.argv[1]) &&
  path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)

if (isMain) {
  const frontendRoot = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..')
  const violations = checkMockProductionExclusion(frontendRoot, { requireDist: true })
  if (violations.length === 0) {
    console.log('✓ Mock production exclusion passed (src/ and dist/ clean, 0 violations)')
    process.exit(0)
  }
  console.error(`✗ Mock production exclusion failed with ${violations.length} violation(s):`)
  for (const v of violations) {
    const loc = v.line ? `${v.file}:${v.line}` : v.file
    console.error(`  [${v.rule}] ${loc} — ${v.message}`)
  }
  process.exit(1)
}
