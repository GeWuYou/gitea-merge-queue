import fs from 'node:fs'
import path from 'node:path'
import zlib from 'node:zlib'
import { fileURLToPath } from 'node:url'

export interface ManifestEntry {
  file: string
  src?: string
  isEntry?: boolean
  imports?: string[]
  dynamicImports?: string[]
  css?: string[]
}

export interface PerformanceBudgetConfig {
  maxEntryJsGzipKb: number
  maxEntryCssGzipKb: number
  maxAsyncChunkGzipKb: number
  forbiddenEntryChunkFragments: readonly string[]
  forbiddenEntryCodeTokens: readonly string[]
}

export interface PerformanceBudgetResult {
  entryJsGzipKb: number
  entryCssGzipKb: number
  largestAsyncChunkGzipKb: number
  violations: string[]
}

export const DEFAULT_PERFORMANCE_BUDGET: PerformanceBudgetConfig = {
  maxEntryJsGzipKb: 250,
  maxEntryCssGzipKb: 18,
  maxAsyncChunkGzipKb: 165,
  forbiddenEntryChunkFragments: ['AuthParticleStage', 'three', 'echarts'],
  forbiddenEntryCodeTokens: ['WebGLRenderer'],
}

function gzipKb(filePath: string): number {
  const buf = fs.readFileSync(filePath)
  return zlib.gzipSync(buf).length / 1024
}

export function checkPerformanceBudget(
  frontendRoot: string,
  config: PerformanceBudgetConfig = DEFAULT_PERFORMANCE_BUDGET,
): PerformanceBudgetResult {
  const distDir = path.join(frontendRoot, 'dist')
  const manifestPath = path.join(distDir, '.vite', 'manifest.json')
  if (!fs.existsSync(manifestPath)) {
    return {
      entryJsGzipKb: 0,
      entryCssGzipKb: 0,
      largestAsyncChunkGzipKb: 0,
      violations: [`Missing Vite build manifest at ${manifestPath}; run "bun run build" first`],
    }
  }

  const manifest = JSON.parse(fs.readFileSync(manifestPath, 'utf8')) as Record<string, ManifestEntry>
  const entries = Object.values(manifest).filter((m) => m.isEntry)
  const violations: string[] = []

  if (entries.length === 0) {
    violations.push('Vite manifest contains no entry chunks')
  }

  const entryClosureFiles = new Set<string>()
  const entryCssFiles = new Set<string>()
  const stack: ManifestEntry[] = [...entries]

  while (stack.length > 0) {
    const cur = stack.pop()
    if (!cur || entryClosureFiles.has(cur.file)) continue
    entryClosureFiles.add(cur.file)
    for (const cssFile of cur.css ?? []) {
      entryCssFiles.add(cssFile)
    }
    for (const impKey of cur.imports ?? []) {
      const target = manifest[impKey]
      if (target) stack.push(target)
    }
  }

  let entryJsGzipKb = 0
  for (const file of entryClosureFiles) {
    const abs = path.join(distDir, file)
    if (!fs.existsSync(abs)) {
      violations.push(`Missing built entry JS asset: ${file}`)
      continue
    }
    entryJsGzipKb += gzipKb(abs)

    for (const frag of config.forbiddenEntryChunkFragments) {
      if (file.toLowerCase().includes(frag.toLowerCase())) {
        violations.push(`Entry JS closure must not include "${frag}" chunk (found ${file})`)
      }
    }

    const jsContent = fs.readFileSync(abs, 'utf8')
    for (const token of config.forbiddenEntryCodeTokens) {
      if (jsContent.includes(token)) {
        violations.push(`Entry JS chunk ${file} leaked forbidden token "${token}" (must stay lazy-loaded)`)
      }
    }
  }

  let entryCssGzipKb = 0
  for (const cssFile of entryCssFiles) {
    const abs = path.join(distDir, cssFile)
    if (!fs.existsSync(abs)) {
      violations.push(`Missing built entry CSS asset: ${cssFile}`)
      continue
    }
    entryCssGzipKb += gzipKb(abs)
  }

  let largestAsyncChunkGzipKb = 0
  for (const entry of Object.values(manifest)) {
    if (!entry.file.endsWith('.js') || entryClosureFiles.has(entry.file)) continue
    const abs = path.join(distDir, entry.file)
    if (!fs.existsSync(abs)) continue
    const kb = gzipKb(abs)
    if (kb > largestAsyncChunkGzipKb) largestAsyncChunkGzipKb = kb
    if (kb > config.maxAsyncChunkGzipKb) {
      violations.push(
        `Async chunk ${entry.file} is ${kb.toFixed(2)} KB gzip (budget ${config.maxAsyncChunkGzipKb} KB)`,
      )
    }
  }

  if (entryJsGzipKb > config.maxEntryJsGzipKb) {
    violations.push(
      `Entry JS gzip size is ${entryJsGzipKb.toFixed(2)} KB (budget ${config.maxEntryJsGzipKb} KB)`,
    )
  }
  if (entryCssGzipKb > config.maxEntryCssGzipKb) {
    violations.push(
      `Entry CSS gzip size is ${entryCssGzipKb.toFixed(2)} KB (budget ${config.maxEntryCssGzipKb} KB)`,
    )
  }

  return {
    entryJsGzipKb,
    entryCssGzipKb,
    largestAsyncChunkGzipKb,
    violations,
  }
}

const isMain =
  typeof process !== 'undefined' &&
  Boolean(process.argv[1]) &&
  path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)

if (isMain) {
  const frontendRoot = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..')
  const result = checkPerformanceBudget(frontendRoot)
  if (result.violations.length === 0) {
    console.log(
      `✓ Performance budget passed (entry JS ${result.entryJsGzipKb.toFixed(1)} KB gz, entry CSS ${result.entryCssGzipKb.toFixed(1)} KB gz, max async ${result.largestAsyncChunkGzipKb.toFixed(1)} KB gz)`,
    )
    process.exit(0)
  }
  console.error(`✗ Performance budget failed with ${result.violations.length} violation(s):`)
  for (const msg of result.violations) {
    console.error(`  [performance-budget] ${msg}`)
  }
  process.exit(1)
}
