import fs from 'node:fs'
import path from 'node:path'
import { fileURLToPath, pathToFileURL } from 'node:url'

export interface ScrollbarViolation {
  rule: 'root-viewport-lock' | 'no-raw-overflow-scroll' | 'no-native-scrollbar-css' | 'no-window-scroll-api'
  file: string
  line: number
  message: string
}

const SKIP_DIRS = new Set(['node_modules', 'dist', 'generated'])

function walkFiles(dir: string, out: string[] = []): string[] {
  for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
    if (SKIP_DIRS.has(entry.name)) continue
    const full = path.join(dir, entry.name)
    if (entry.isDirectory()) {
      walkFiles(full, out)
    } else if (/\.(ts|tsx|css)$/.test(entry.name) && !/\.test\.(ts|tsx)$/.test(entry.name)) {
      out.push(full)
    }
  }
  return out
}

function stripComments(source: string): string {
  return source
    .replace(/\/\*[\s\S]*?\*\//g, (m) => m.replace(/[^\n]/g, ' '))
    .replace(/(^|[^:])\/\/.*$/gm, '$1')
}

export function auditIndexCssRootLock(css: string, fileLabel = 'src/index.css'): ScrollbarViolation[] {
  const violations: ScrollbarViolation[] = []
  const cleaned = stripComments(css)

  const rootRuleMatch = cleaned.match(/html\s*,\s*body\s*,\s*#root\s*\{([^}]*)\}/m)
  if (!rootRuleMatch || !/overflow\s*:\s*hidden\b/.test(rootRuleMatch[1])) {
    violations.push({
      rule: 'root-viewport-lock',
      file: fileLabel,
      line: 1,
      message: 'src/index.css must lock "html, body, #root" with "overflow: hidden" to prevent dual scrollbars.',
    })
  }

  const lines = cleaned.split('\n')
  lines.forEach((line, idx) => {
    if (/\.app-scroll\b/.test(line)) {
      violations.push({
        rule: 'no-native-scrollbar-css',
        file: fileLabel,
        line: idx + 1,
        message: 'Legacy ".app-scroll" class is forbidden; use <AppScrollArea> instead.',
      })
    }
    if (/::-webkit-scrollbar|\bscrollbar-(width|color|gutter)\s*:/.test(line)) {
      violations.push({
        rule: 'no-native-scrollbar-css',
        file: fileLabel,
        line: idx + 1,
        message: 'Native scrollbar CSS rules are forbidden; use <AppScrollArea>.',
      })
    }
  })

  return violations
}

export function auditScrollbarSource(content: string, relPath: string): ScrollbarViolation[] {
  const normalized = relPath.replace(/\\/g, '/')
  if (normalized.endsWith('components/ui/scroll-area.tsx')) {
    return []
  }

  const violations: ScrollbarViolation[] = []
  const cleaned = stripComments(content)
  const lines = cleaned.split('\n')

  lines.forEach((line, idx) => {
    const lineNo = idx + 1
    if (/(?:^|[\s"'`:])overflow(?:-[xy])?-(auto|scroll)\b/.test(line)) {
      violations.push({
        rule: 'no-raw-overflow-scroll',
        file: normalized,
        line: lineNo,
        message: 'Raw Tailwind overflow auto/scroll class is forbidden; use <AppScrollArea>.',
      })
    }
    if (/overflow(?:-[xy])?\s*:\s*(auto|scroll)\b/.test(line) && /\.css$/.test(normalized)) {
      violations.push({
        rule: 'no-raw-overflow-scroll',
        file: normalized,
        line: lineNo,
        message: 'Raw CSS overflow auto/scroll is forbidden; use <AppScrollArea>.',
      })
    }
    if (/\bapp-scroll\b|\[scrollbar-[^\]]+\]|::-webkit-scrollbar/.test(line)) {
      violations.push({
        rule: 'no-native-scrollbar-css',
        file: normalized,
        line: lineNo,
        message: 'Legacy scrollbar class or ::-webkit-scrollbar override is forbidden; use <AppScrollArea>.',
      })
    }
    if (
      /\bwindow\.(scrollTo|scrollBy|scroll)\s*\(/.test(line) ||
      /\bdocument\.scrollingElement\b|\bdocument\.(documentElement|body)\.scrollTop\b/.test(line)
    ) {
      violations.push({
        rule: 'no-window-scroll-api',
        file: normalized,
        line: lineNo,
        message: 'Document/window scroll APIs are forbidden under root overflow lock; scroll the <AppScrollArea> viewportRef.',
      })
    }
  })

  return violations
}

export function runScrollbarGovernance(frontendRoot: string): ScrollbarViolation[] {
  const srcDir = path.join(frontendRoot, 'src')
  const indexCssPath = path.join(srcDir, 'index.css')
  const violations: ScrollbarViolation[] = []

  if (fs.existsSync(indexCssPath)) {
    violations.push(...auditIndexCssRootLock(fs.readFileSync(indexCssPath, 'utf8'), 'src/index.css'))
  } else {
    violations.push({
      rule: 'root-viewport-lock',
      file: 'src/index.css',
      line: 1,
      message: 'Missing src/index.css.',
    })
  }

  for (const file of walkFiles(srcDir)) {
    const rel = path.relative(frontendRoot, file).replace(/\\/g, '/')
    violations.push(...auditScrollbarSource(fs.readFileSync(file, 'utf8'), rel))
  }
  return violations
}

if (import.meta.url === pathToFileURL(process.argv[1] ?? '').href) {
  const frontendRoot = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..')
  const violations = runScrollbarGovernance(frontendRoot)
  if (violations.length > 0) {
    console.error(`Scrollbar governance failed (${violations.length} violation(s)):`)
    for (const v of violations) {
      console.error(`  [${v.rule}] ${v.file}:${v.line} — ${v.message}`)
    }
    process.exit(1)
  }
  console.log('✓ Scrollbar governance passed (root locked, all scroll areas unified on <AppScrollArea>).')
}
