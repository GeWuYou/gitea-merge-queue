import fs from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import ts from 'typescript'

export type A11yRuleId =
  | 'icon-only-button-label'
  | 'no-nested-interactive'
  | 'no-clickable-non-interactive'

export interface A11yViolation {
  rule: A11yRuleId
  file: string
  line: number
  message: string
}

const BUTTON_TAGS = new Set(['button', 'Button'])
const INTERACTIVE_TAGS = new Set(['button', 'Button', 'a', 'Link', 'NavLink'])
const CLICKABLE_NON_INTERACTIVE_TAGS = new Set(['div', 'span', 'tr', 'li'])

function collectTsxFiles(dir: string): string[] {
  const out: string[] = []
  if (!fs.existsSync(dir)) return out
  for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
    const abs = path.join(dir, entry.name)
    if (entry.isDirectory()) out.push(...collectTsxFiles(abs))
    else if (entry.isFile() && entry.name.endsWith('.tsx')) out.push(abs)
  }
  return out.sort()
}

function getTagName(tag: ts.JsxTagNameExpression): string {
  if (ts.isIdentifier(tag)) return tag.text
  if (ts.isPropertyAccessExpression(tag)) return tag.getText()
  return ''
}

function getJsxAttribute(
  attributes: ts.JsxAttributes,
  name: string,
): ts.JsxAttribute | undefined {
  for (const prop of attributes.properties) {
    if (ts.isJsxAttribute(prop) && ts.isIdentifier(prop.name) && prop.name.text === name) {
      return prop
    }
  }
  return undefined
}

function hasSpreadAttribute(attributes: ts.JsxAttributes): boolean {
  return attributes.properties.some((prop) => ts.isJsxSpreadAttribute(prop))
}

function hasNonEmptyAttribute(attributes: ts.JsxAttributes, name: string): boolean {
  const attr = getJsxAttribute(attributes, name)
  if (!attr) return false
  if (!attr.initializer) return false
  if (ts.isStringLiteral(attr.initializer)) {
    return attr.initializer.text.trim().length > 0
  }
  if (ts.isJsxExpression(attr.initializer)) {
    return Boolean(attr.initializer.expression)
  }
  return false
}

function hasSrOnlyClass(attributes: ts.JsxAttributes): boolean {
  const classAttr = getJsxAttribute(attributes, 'className')
  if (!classAttr?.initializer) return false
  if (ts.isStringLiteral(classAttr.initializer)) {
    return /\bsr-only\b/.test(classAttr.initializer.text)
  }
  if (ts.isJsxExpression(classAttr.initializer) && classAttr.initializer.expression) {
    return /\bsr-only\b/.test(classAttr.initializer.expression.getText())
  }
  return false
}

function isTruthyBooleanProp(attributes: ts.JsxAttributes, name: string): boolean {
  const attr = getJsxAttribute(attributes, name)
  if (!attr) return false
  if (!attr.initializer) return true
  if (ts.isJsxExpression(attr.initializer) && attr.initializer.expression) {
    return attr.initializer.expression.kind !== ts.SyntaxKind.FalseKeyword
  }
  return true
}

function expressionHasAccessibleText(expr: ts.Expression): boolean {
  if (ts.isParenthesizedExpression(expr)) {
    return expressionHasAccessibleText(expr.expression)
  }
  if (
    expr.kind === ts.SyntaxKind.NullKeyword ||
    expr.kind === ts.SyntaxKind.UndefinedKeyword ||
    expr.kind === ts.SyntaxKind.FalseKeyword ||
    expr.kind === ts.SyntaxKind.TrueKeyword
  ) {
    return false
  }
  if (ts.isStringLiteral(expr) || ts.isNoSubstitutionTemplateLiteral(expr)) {
    return expr.text.trim().length > 0
  }
  if (ts.isNumericLiteral(expr) || ts.isTemplateExpression(expr)) {
    return true
  }
  if (ts.isConditionalExpression(expr)) {
    return (
      expressionHasAccessibleText(expr.whenTrue) ||
      expressionHasAccessibleText(expr.whenFalse)
    )
  }
  if (ts.isBinaryExpression(expr)) {
    if (expr.operatorToken.kind === ts.SyntaxKind.AmpersandAmpersandToken) {
      return expressionHasAccessibleText(expr.right)
    }
    if (
      expr.operatorToken.kind === ts.SyntaxKind.BarBarToken ||
      expr.operatorToken.kind === ts.SyntaxKind.QuestionQuestionToken
    ) {
      return expressionHasAccessibleText(expr.left) || expressionHasAccessibleText(expr.right)
    }
  }
  if (ts.isJsxElement(expr)) {
    return jsxElementHasAccessibleText(expr)
  }
  if (ts.isJsxSelfClosingElement(expr)) {
    return jsxSelfClosingHasAccessibleText(expr)
  }
  if (ts.isJsxFragment(expr)) {
    return jsxChildrenHaveAccessibleText(expr.children)
  }
  return true
}

function jsxSelfClosingHasAccessibleText(node: ts.JsxSelfClosingElement): boolean {
  const tag = getTagName(node.tagName)
  if (tag === 'img') {
    return hasNonEmptyAttribute(node.attributes, 'alt')
  }
  if (hasNonEmptyAttribute(node.attributes, 'aria-label')) {
    return true
  }
  if (hasNonEmptyAttribute(node.attributes, 'label') || hasNonEmptyAttribute(node.attributes, 'text')) {
    return true
  }
  return false
}

function jsxElementHasAccessibleText(node: ts.JsxElement): boolean {
  const tag = getTagName(node.openingElement.tagName)
  if (tag === 'svg') return false
  if (hasSrOnlyClass(node.openingElement.attributes)) {
    return jsxChildrenHaveAccessibleText(node.children)
  }
  if (isTruthyBooleanProp(node.openingElement.attributes, 'aria-hidden')) {
    return false
  }
  return jsxChildrenHaveAccessibleText(node.children)
}

function jsxChildrenHaveAccessibleText(children: ts.NodeArray<ts.JsxChild>): boolean {
  for (const child of children) {
    if (ts.isJsxText(child)) {
      if (child.text.trim().length > 0) return true
    } else if (ts.isJsxElement(child)) {
      if (jsxElementHasAccessibleText(child)) return true
    } else if (ts.isJsxSelfClosingElement(child)) {
      if (jsxSelfClosingHasAccessibleText(child)) return true
    } else if (ts.isJsxFragment(child)) {
      if (jsxChildrenHaveAccessibleText(child.children)) return true
    } else if (ts.isJsxExpression(child) && child.expression) {
      if (expressionHasAccessibleText(child.expression)) return true
    }
  }
  return false
}

export function checkA11yFile(relPath: string, content: string): A11yViolation[] {
  if (!relPath.endsWith('.tsx')) return []
  if (/\.(test|spec)\.tsx$/.test(relPath) || relPath.startsWith('src/test/')) return []
  if (relPath.startsWith('src/api/generated/')) return []

  const sf = ts.createSourceFile(relPath, content, ts.ScriptTarget.Latest, true, ts.ScriptKind.TSX)
  const violations: A11yViolation[] = []

  const lineOf = (node: ts.Node): number =>
    sf.getLineAndCharacterOfPosition(node.getStart(sf)).line + 1

  function checkElement(
    node: ts.JsxElement | ts.JsxSelfClosingElement,
    tag: string,
    attributes: ts.JsxAttributes,
    interactiveAncestors: string[],
  ) {
    // Rule (a): icon-only <Button> / <button> must have aria-label, aria-labelledby, or sr-only/visible text
    if (BUTTON_TAGS.has(tag)) {
      const hasLabel =
        hasNonEmptyAttribute(attributes, 'aria-label') ||
        hasNonEmptyAttribute(attributes, 'aria-labelledby') ||
        hasSpreadAttribute(attributes)
      if (!hasLabel) {
        const hasText = ts.isJsxElement(node) && jsxChildrenHaveAccessibleText(node.children)
        if (!hasText) {
          violations.push({
            rule: 'icon-only-button-label',
            file: relPath,
            line: lineOf(node),
            message: `Icon-only <${tag}> must provide aria-label, aria-labelledby, or sr-only text`,
          })
        }
      }
    }

    // Rule (b): forbid nested interactive elements (<button>/<Button> inside <a>/<Link>/<button>/<Button>)
    if (INTERACTIVE_TAGS.has(tag) && interactiveAncestors.length > 0) {
      const parentTag = interactiveAncestors[interactiveAncestors.length - 1]
      violations.push({
        rule: 'no-nested-interactive',
        file: relPath,
        line: lineOf(node),
        message: `Nested interactive element <${tag}> inside <${parentTag}> is forbidden`,
      })
    }

    // Rule (c): forbid clickable non-interactive elements without explicit role + keyboard handler
    if (CLICKABLE_NON_INTERACTIVE_TAGS.has(tag) && getJsxAttribute(attributes, 'onClick')) {
      const hasRole = hasNonEmptyAttribute(attributes, 'role')
      const hasKeyboard = Boolean(
        getJsxAttribute(attributes, 'onKeyDown') || getJsxAttribute(attributes, 'onKeyUp'),
      )
      if (!hasRole || !hasKeyboard) {
        violations.push({
          rule: 'no-clickable-non-interactive',
          file: relPath,
          line: lineOf(node),
          message: `Clickable <${tag}> must declare explicit role and keyboard handler (onKeyDown/onKeyUp), or use <button>`,
        })
      }
    }
  }

  function visit(node: ts.Node, interactiveAncestors: string[]) {
    if (ts.isJsxElement(node)) {
      const tag = getTagName(node.openingElement.tagName)
      const attrs = node.openingElement.attributes
      checkElement(node, tag, attrs, interactiveAncestors)

      const pushesInteractive =
        INTERACTIVE_TAGS.has(tag) && !(tag === 'Button' && isTruthyBooleanProp(attrs, 'asChild'))
      const nextAncestors = pushesInteractive ? [...interactiveAncestors, tag] : interactiveAncestors

      ts.forEachChild(node.openingElement, (child) => visit(child, interactiveAncestors))
      for (const child of node.children) {
        visit(child, nextAncestors)
      }
      return
    }

    if (ts.isJsxSelfClosingElement(node)) {
      const tag = getTagName(node.tagName)
      checkElement(node, tag, node.attributes, interactiveAncestors)
      ts.forEachChild(node, (child) => visit(child, interactiveAncestors))
      return
    }

    ts.forEachChild(node, (child) => visit(child, interactiveAncestors))
  }

  visit(sf, [])
  return violations
}

export function checkA11yGovernance(frontendRoot: string): A11yViolation[] {
  const srcDir = path.join(frontendRoot, 'src')
  const violations: A11yViolation[] = []
  for (const abs of collectTsxFiles(srcDir)) {
    const rel = path.relative(frontendRoot, abs).split(path.sep).join('/')
    const content = fs.readFileSync(abs, 'utf8')
    violations.push(...checkA11yFile(rel, content))
  }
  return violations
}

const isMain =
  typeof process !== 'undefined' &&
  Boolean(process.argv[1]) &&
  path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)

if (isMain) {
  const frontendRoot = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..')
  const violations = checkA11yGovernance(frontendRoot)
  if (violations.length === 0) {
    console.log('✓ A11y AST governance passed (0 violations)')
    process.exit(0)
  }
  console.error(`✗ A11y AST governance failed with ${violations.length} violation(s):`)
  for (const v of violations) {
    console.error(`  [${v.rule}] ${v.file}:${v.line} — ${v.message}`)
  }
  process.exit(1)
}
