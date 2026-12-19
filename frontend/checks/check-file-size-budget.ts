import fs from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'

export interface FileSizeBaseline {
  defaultMaxLines: number
  ratchetOverrides: Record<string, number>
}

export interface FileSizeViolation {
  file: string
  lines: number
  limit: number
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

export function checkFileSizeBudget(
  frontendRoot: string,
  baselinePath = path.join(frontendRoot, 'checks/file-size-baseline.json'),
): FileSizeViolation[] {
  const baseline = JSON.parse(fs.readFileSync(baselinePath, 'utf8')) as FileSizeBaseline
  const srcDir = path.join(frontendRoot, 'src')
  const violations: FileSizeViolation[] = []

  for (const abs of collectSourceFiles(srcDir)) {
    const rel = path.relative(frontendRoot, abs).split(path.sep).join('/')
    if (/\.(test|spec)\.(ts|tsx)$/.test(rel) || rel.startsWith('src/test/')) continue
    if (rel.startsWith('src/locales/') || rel.startsWith('src/api/generated/')) continue

    const lines = fs.readFileSync(abs, 'utf8').split('\n').length
    const limit = baseline.ratchetOverrides[rel] ?? baseline.defaultMaxLines
    if (lines > limit) {
      violations.push({
        file: rel,
        lines,
        limit,
        message: `${rel} has ${lines} lines (limit ${limit}); split cohesive helpers or subcomponents instead of growing monoliths`,
      })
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
  const violations = checkFileSizeBudget(frontendRoot)
  if (violations.length === 0) {
    console.log('✓ File size budget passed (0 violations)')
    process.exit(0)
  }
  console.error(`✗ File size budget failed with ${violations.length} violation(s):`)
  for (const v of violations) {
    console.error(`  [file-size-budget] ${v.file}: ${v.lines} > ${v.limit} — ${v.message}`)
  }
  process.exit(1)
}
