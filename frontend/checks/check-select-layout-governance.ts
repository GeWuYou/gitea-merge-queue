import fs from 'node:fs'
import path from 'node:path'
import { fileURLToPath, pathToFileURL } from 'node:url'
import ts from 'typescript'

export interface SelectLayoutViolation {
  rule: 'missing-or-invalid-layout' | 'unbounded-width-class' | 'unbounded-inline-style'
  file: string
  line: number
  message: string
}

const VALID_LAYOUTS = new Set(['compact', 'field', 'inline'])
const UNBOUNDED_CLASS_RE = /(?:^|\s)(?:[a-z0-9-]+:)*(w-full|max-w-none|max-w-full|flex-1|grow|basis-full|w-\[min\(100%,[^\]]+\)\])(?=\s|$)/
const SKIP_DIRS = new Set(['node_modules', 'dist', 'generated'])

function walkTsxFiles(dir: string, out: string[] = []): string[] {
  for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
    if (SKIP_DIRS.has(entry.name)) continue
    const full = path.join(dir, entry.name)
    if (entry.isDirectory()) {
      walkTsxFiles(full, out)
    } else if (/\.tsx$/.test(entry.name) && !/\.test\.tsx$/.test(entry.name)) {
      out.push(full)
    }
  }
  return out
}

function getStringAttrValue(attr: ts.JsxAttribute): string | null {
  if (!attr.initializer) return null
  if (ts.isStringLiteral(attr.initializer)) return attr.initializer.text
  if (
    ts.isJsxExpression(attr.initializer) &&
    attr.initializer.expression &&
    (ts.isStringLiteral(attr.initializer.expression) || ts.isNoSubstitutionTemplateLiteral(attr.initializer.expression))
  ) {
    return attr.initializer.expression.text
  }
  return null
}

function auditSelectElement(
  node: ts.JsxOpeningLikeElement,
  sf: ts.SourceFile,
  relPath: string,
  violations: SelectLayoutViolation[],
) {
  const line = sf.getLineAndCharacterOfPosition(node.getStart(sf)).line + 1
  let layoutValue: string | null = null

  for (const prop of node.attributes.properties) {
    if (!ts.isJsxAttribute(prop) || !ts.isIdentifier(prop.name)) continue
    const attrName = prop.name.text
    if (attrName === 'layout') {
      layoutValue = getStringAttrValue(prop)
      continue
    }
    if (attrName === 'className' || attrName === 'triggerClassName') {
      const cls = getStringAttrValue(prop)
      if (cls && UNBOUNDED_CLASS_RE.test(cls)) {
        const match = cls.match(UNBOUNDED_CLASS_RE)?.[1] ?? cls
        violations.push({
          rule: 'unbounded-width-class',
          file: relPath,
          line,
          message: `<AppSelect> ${attrName} must not use unbounded width class "${match}". Use layout="compact" | "field" | "inline".`,
        })
      }
      continue
    }
    if (attrName === 'style' && prop.initializer && ts.isJsxExpression(prop.initializer) && prop.initializer.expression) {
      const exprText = prop.initializer.expression.getText(sf)
      if (/\b(width|minWidth)\s*:\s*['"](100%|100vw)['"]/.test(exprText)) {
        violations.push({
          rule: 'unbounded-inline-style',
          file: relPath,
          line,
          message: '<AppSelect> style must not set unbounded width/minWidth to 100%.',
        })
      }
    }
  }

  if (!layoutValue || !VALID_LAYOUTS.has(layoutValue)) {
    violations.push({
      rule: 'missing-or-invalid-layout',
      file: relPath,
      line,
      message: '<AppSelect> requires an explicit layout prop ("compact" | "field" | "inline").',
    })
  }
}

export function auditSelectLayoutSource(source: string, relPath: string): SelectLayoutViolation[] {
  const sf = ts.createSourceFile(relPath, source, ts.ScriptTarget.Latest, true, ts.ScriptKind.TSX)
  const violations: SelectLayoutViolation[] = []

  function visit(node: ts.Node) {
    if (ts.isJsxOpeningElement(node) || ts.isJsxSelfClosingElement(node)) {
      const tagName = node.tagName.getText(sf)
      if (tagName === 'AppSelect') {
        auditSelectElement(node, sf, relPath.replace(/\\/g, '/'), violations)
      }
    }
    ts.forEachChild(node, visit)
  }

  visit(sf)
  return violations
}

export function runSelectLayoutGovernance(frontendRoot: string): SelectLayoutViolation[] {
  const srcDir = path.join(frontendRoot, 'src')
  const violations: SelectLayoutViolation[] = []
  for (const file of walkTsxFiles(srcDir)) {
    const rel = path.relative(frontendRoot, file).replace(/\\/g, '/')
    violations.push(...auditSelectLayoutSource(fs.readFileSync(file, 'utf8'), rel))
  }
  return violations
}

if (import.meta.url === pathToFileURL(process.argv[1] ?? '').href) {
  const frontendRoot = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..')
  const violations = runSelectLayoutGovernance(frontendRoot)
  if (violations.length > 0) {
    console.error(`Select layout governance failed (${violations.length} violation(s)):`)
    for (const v of violations) {
      console.error(`  [${v.rule}] ${v.file}:${v.line} — ${v.message}`)
    }
    process.exit(1)
  }
  console.log('✓ Select layout governance passed (all <AppSelect> sites declare bounded semantic layout).')
}
