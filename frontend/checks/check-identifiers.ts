import { execFileSync } from 'node:child_process'
import fs from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import ts from 'typescript'
import { BUSINESS_ID_SOURCE } from '../src/platform/businessId'

export type IdentifierRule = 'ID101' | 'ID102' | 'ID103' | 'ID104'

export interface IdentifierFinding {
  rule: IdentifierRule
  subject: string
  message: string
}

const VALID_IDENTIFIER_KINDS = new Set([
  'natural',
  'security',
  'idempotency',
  'client',
  'diagnostic',
  'historical',
  'third-party',
])

const RESOURCE_ID_REFS = new Set(['#/components/schemas/ResourceID', '#/components/schemas/DiagnosticID'])

const FORBIDDEN_ID_MODULES = new Set(['uuid', 'ulid', 'nanoid', 'cuid', 'cuid2', '@paralleldrive/cuid2', 'ksuid', 'shortid'])

const UUID_PATTERN_HINTS = [/\[0-9a-f\]\{8\}-\[0-9a-f\]\{4\}/i, /7\[0-9a-f\]/i, /\[89ab\]\[0-9a-f\]/i]

const ID_FACTORY_NAME_RE = /^(new|gen|generate|next|make|create|build)[A-Za-z0-9_]*Id$/
const ID_FIELD_NAME_RE = /^(id|.*_id|.*Id)$/

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value)
}

function isIdFieldName(name: string): boolean {
  return name === 'id' || name.endsWith('_id')
}

function hasAllowedIdRef(schema: Record<string, unknown>): boolean {
  if (typeof schema.$ref === 'string' && RESOURCE_ID_REFS.has(schema.$ref)) {
    return true
  }
  for (const key of ['allOf', 'oneOf', 'anyOf'] as const) {
    const branch = schema[key]
    if (Array.isArray(branch) && branch.some((entry) => isRecord(entry) && hasAllowedIdRef(entry))) {
      return true
    }
  }
  return false
}

function inspectIdSchemaObject(subject: string, schema: Record<string, unknown>, findings: IdentifierFinding[]): void {
  if (hasAllowedIdRef(schema)) return
  const kind = schema['x-identifier-kind']
  const reason = schema['x-identifier-reason']
  if (typeof kind !== 'string' || !VALID_IDENTIFIER_KINDS.has(kind)) {
    findings.push({
      rule: 'ID101',
      subject,
      message:
        'identifier field/parameter must $ref ResourceID/DiagnosticID or declare valid x-identifier-kind (natural|security|idempotency|client|diagnostic|historical|third-party)',
    })
    return
  }
  if (typeof reason !== 'string' || reason.trim().length === 0) {
    findings.push({
      rule: 'ID101',
      subject,
      message: `x-identifier-kind=${kind} must also declare a non-empty x-identifier-reason`,
    })
  }
}

function inspectSchemaNode(subject: string, node: unknown, findings: IdentifierFinding[]): void {
  if (!isRecord(node)) return

  if (isRecord(node.properties)) {
    for (const [propName, propVal] of Object.entries(node.properties)) {
      const propPath = `${subject}.${propName}`
      if (isIdFieldName(propName) && isRecord(propVal)) {
        inspectIdSchemaObject(propPath, propVal, findings)
      }
      inspectSchemaNode(propPath, propVal, findings)
    }
  }
  if (isRecord(node.items)) {
    inspectSchemaNode(`${subject}[]`, node.items, findings)
  }
  for (const key of ['allOf', 'oneOf', 'anyOf'] as const) {
    const arr = node[key]
    if (Array.isArray(arr)) {
      arr.forEach((item, idx) => inspectSchemaNode(`${subject}.${key}[${idx}]`, item, findings))
    }
  }
}

export function inspectOpenAPIContract(doc: unknown): IdentifierFinding[] {
  const findings: IdentifierFinding[] = []
  if (!isRecord(doc)) {
    return [{ rule: 'ID101', subject: 'openapi', message: 'OpenAPI document must be a YAML object' }]
  }

  const components = isRecord(doc.components) ? doc.components : {}
  const schemas = isRecord(components.schemas) ? components.schemas : {}

  for (const schemaName of ['ResourceID', 'DiagnosticID'] as const) {
    const def = schemas[schemaName]
    if (!isRecord(def)) {
      findings.push({
        rule: 'ID101',
        subject: `components.schemas.${schemaName}`,
        message: `missing canonical ${schemaName} schema definition`,
      })
      continue
    }
    if (def.type !== 'string' || def.format !== 'uuid' || def.pattern !== BUSINESS_ID_SOURCE) {
      findings.push({
        rule: 'ID101',
        subject: `components.schemas.${schemaName}`,
        message: `${schemaName} must define type=string, format=uuid, and pattern=${BUSINESS_ID_SOURCE}`,
      })
    }
  }

  for (const [name, schema] of Object.entries(schemas)) {
    if (name === 'ResourceID' || name === 'DiagnosticID') continue
    inspectSchemaNode(`components.schemas.${name}`, schema, findings)
  }

  const paths = isRecord(doc.paths) ? doc.paths : {}
  const httpMethods = new Set(['get', 'post', 'put', 'patch', 'delete', 'head', 'options'])

  const checkParameters = (owner: string, params: unknown) => {
    if (!Array.isArray(params)) return
    for (const p of params) {
      if (!isRecord(p) || typeof p.name !== 'string') continue
      const schema = isRecord(p.schema) ? p.schema : null
      if (!schema) continue
      if (isIdFieldName(p.name)) {
        inspectIdSchemaObject(`${owner}.param(${p.name})`, schema, findings)
      }
      if (p.in === 'query' && p.name === 'limit') {
        if (typeof schema.minimum !== 'number' || schema.minimum < 1) {
          findings.push({
            rule: 'ID101',
            subject: `${owner}.param(limit)`,
            message: 'paginated query parameter limit must declare minimum >= 1',
          })
        }
      }
      if (p.in === 'query' && p.name === 'offset') {
        if (typeof schema.minimum !== 'number' || schema.minimum < 0) {
          findings.push({
            rule: 'ID101',
            subject: `${owner}.param(offset)`,
            message: 'paginated query parameter offset must declare minimum >= 0',
          })
        }
      }
    }
  }

  for (const [routePath, pathItem] of Object.entries(paths)) {
    if (!isRecord(pathItem)) continue
    checkParameters(`paths[${routePath}]`, pathItem.parameters)
    for (const [method, op] of Object.entries(pathItem)) {
      if (!httpMethods.has(method) || !isRecord(op)) continue
      const opSubject = `${method.toUpperCase()} ${routePath}`
      checkParameters(opSubject, op.parameters)
      if (isRecord(op.requestBody) && isRecord(op.requestBody.content)) {
        for (const [media, mediaObj] of Object.entries(op.requestBody.content)) {
          if (isRecord(mediaObj) && isRecord(mediaObj.schema)) {
            inspectSchemaNode(`${opSubject}.requestBody[${media}]`, mediaObj.schema, findings)
          }
        }
      }
      if (isRecord(op.responses)) {
        for (const [status, respObj] of Object.entries(op.responses)) {
          if (isRecord(respObj) && isRecord(respObj.content)) {
            for (const [media, mediaObj] of Object.entries(respObj.content)) {
              if (isRecord(mediaObj) && isRecord(mediaObj.schema)) {
                inspectSchemaNode(`${opSubject}.responses[${status}][${media}]`, mediaObj.schema, findings)
              }
            }
          }
        }
      }
    }
  }

  return findings
}

function getLine(sf: ts.SourceFile, pos: number): number {
  return sf.getLineAndCharacterOfPosition(pos).line + 1
}

function isCryptoRandomUUIDCall(node: ts.CallExpression): boolean {
  if (!ts.isPropertyAccessExpression(node.expression)) return false
  if (node.expression.name.text !== 'randomUUID') return false
  const recv = node.expression.expression.getText()
  return recv === 'crypto' || recv === 'globalThis.crypto' || recv === 'window.crypto' || recv === 'self.crypto'
}

function isLen36Comparison(node: ts.BinaryExpression): boolean {
  const op = node.operatorToken.kind
  if (
    op !== ts.SyntaxKind.EqualsEqualsEqualsToken &&
    op !== ts.SyntaxKind.ExclamationEqualsEqualsToken &&
    op !== ts.SyntaxKind.EqualsEqualsToken &&
    op !== ts.SyntaxKind.ExclamationEqualsToken
  ) {
    return false
  }
  const isLengthAccess = (expr: ts.Expression) =>
    ts.isPropertyAccessExpression(expr) && expr.name.text === 'length'
  const is36 = (expr: ts.Expression) => ts.isNumericLiteral(expr) && expr.text === '36'
  return (isLengthAccess(node.left) && is36(node.right)) || (isLengthAccess(node.right) && is36(node.left))
}

function containsAdHocIdSynthesis(node: ts.Node): boolean {
  let found = false
  const walk = (cur: ts.Node) => {
    if (found) return
    if (ts.isCallExpression(cur)) {
      if (isCryptoRandomUUIDCall(cur)) {
        found = true
        return
      }
      if (ts.isPropertyAccessExpression(cur.expression)) {
        const text = cur.expression.getText()
        if (text === 'Math.random' || text === 'Date.now' || text === 'crypto.getRandomValues') {
          found = true
          return
        }
      }
    }
    ts.forEachChild(cur, walk)
  }
  walk(node)
  return found
}

export function inspectTypeScriptSource(
  relPath: string,
  sourceText: string,
  mode: 'frontend' | 'e2e',
): IdentifierFinding[] {
  const findings: IdentifierFinding[] = []
  const ruleGen: IdentifierRule = mode === 'e2e' ? 'ID104' : 'ID102'
  const ruleRegex: IdentifierRule = mode === 'e2e' ? 'ID104' : 'ID103'

  const sf = ts.createSourceFile(
    relPath,
    sourceText,
    ts.ScriptTarget.Latest,
    true,
    relPath.endsWith('.tsx') ? ts.ScriptKind.TSX : ts.ScriptKind.TS,
  )

  const visit = (node: ts.Node) => {
    // Forbidden client-side UUID/ID generator imports.
    if (ts.isImportDeclaration(node) && ts.isStringLiteral(node.moduleSpecifier)) {
      const mod = node.moduleSpecifier.text
      if (FORBIDDEN_ID_MODULES.has(mod)) {
        findings.push({
          rule: ruleGen,
          subject: `${relPath}:${getLine(sf, node.getStart())}`,
          message: `forbidden client-side ID generator import "${mod}"`,
        })
      }
    }

    // Direct crypto.randomUUID() calls in frontend production code or assigned to entity ID fields in E2E.
    if (ts.isCallExpression(node) && isCryptoRandomUUIDCall(node)) {
      if (mode === 'frontend') {
        findings.push({
          rule: 'ID102',
          subject: `${relPath}:${getLine(sf, node.getStart())}`,
          message: 'crypto.randomUUID() is forbidden in frontend production code; backend owns business/diagnostic IDs',
        })
      } else {
        const parent = node.parent
        const assignedToId =
          (ts.isPropertyAssignment(parent) && ts.isIdentifier(parent.name) && ID_FIELD_NAME_RE.test(parent.name.text)) ||
          (ts.isVariableDeclaration(parent) && ts.isIdentifier(parent.name) && ID_FIELD_NAME_RE.test(parent.name.text))
        if (assignedToId) {
          findings.push({
            rule: 'ID104',
            subject: `${relPath}:${getLine(sf, node.getStart())}`,
            message: 'E2E tests must not synthesize entity IDs with crypto.randomUUID()',
          })
        }
      }
    }

    // Local ID factory functions in frontend production code.
    if (mode === 'frontend' && ts.isFunctionDeclaration(node) && node.name && node.body) {
      if (ID_FACTORY_NAME_RE.test(node.name.text) && containsAdHocIdSynthesis(node.body)) {
        findings.push({
          rule: 'ID102',
          subject: `${relPath}:${getLine(sf, node.getStart())}`,
          message: `local ID factory ${node.name.text} synthesizes client-side IDs`,
        })
      }
    }

    // Duplicated UUIDv7 regex literals or string patterns.
    if (ts.isRegularExpressionLiteral(node) || ts.isNoSubstitutionTemplateLiteral(node) || ts.isStringLiteral(node)) {
      const raw = ts.isRegularExpressionLiteral(node) ? node.text : node.text
      if (UUID_PATTERN_HINTS.some((re) => re.test(raw))) {
        findings.push({
          rule: ruleRegex,
          subject: `${relPath}:${getLine(sf, node.getStart())}`,
          message: 'duplicated UUIDv7 regex/pattern; reuse isBusinessId or isDiagnosticId from @/platform/*',
        })
      }
    }

    // Manual .length === 36 checks.
    if (ts.isBinaryExpression(node) && isLen36Comparison(node)) {
      findings.push({
        rule: ruleRegex,
        subject: `${relPath}:${getLine(sf, node.getStart())}`,
        message: 'manual length === 36 UUID validation is forbidden; reuse isBusinessId or isDiagnosticId',
      })
    }

    ts.forEachChild(node, visit)
  }

  visit(sf)
  return findings
}

function collectTsFiles(dir: string): string[] {
  const out: string[] = []
  if (!fs.existsSync(dir)) return out
  for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
    const abs = path.join(dir, entry.name)
    if (entry.isDirectory()) {
      if (entry.name === 'node_modules' || entry.name === 'dist') continue
      out.push(...collectTsFiles(abs))
    } else if (entry.isFile() && /\.(ts|tsx)$/.test(entry.name)) {
      out.push(abs)
    }
  }
  return out.sort()
}

export function parseYamlFile(filePath: string): unknown {
  const raw = fs.readFileSync(filePath, 'utf8')
  const bunRuntime = (globalThis as { Bun?: { YAML?: { parse: (s: string) => unknown } } }).Bun
  if (bunRuntime?.YAML?.parse) {
    return bunRuntime.YAML.parse(raw)
  }
  const jsonText = execFileSync(
    'bun',
    ['-e', 'const fs=require("node:fs"); console.log(JSON.stringify(Bun.YAML.parse(fs.readFileSync(process.argv[1],"utf8"))))', filePath],
    { encoding: 'utf8', maxBuffer: 16 * 1024 * 1024 },
  )
  return JSON.parse(jsonText) as unknown
}

export function runIdentifierChecks(repoRoot: string): IdentifierFinding[] {
  const findings: IdentifierFinding[] = []

  const openapiPath = path.join(repoRoot, 'openapi/openapi.yaml')
  findings.push(...inspectOpenAPIContract(parseYamlFile(openapiPath)))

  const frontendSrcDir = path.join(repoRoot, 'frontend/src')
  for (const abs of collectTsFiles(frontendSrcDir)) {
    const rel = path.relative(repoRoot, abs).split(path.sep).join('/')
    if (
      /\.(test|spec)\.(ts|tsx)$/.test(rel) ||
      rel.startsWith('frontend/src/api/generated/') ||
      rel === 'frontend/src/platform/businessId.ts' ||
      rel === 'frontend/src/platform/diagnosticId.ts'
    ) {
      continue
    }
    findings.push(...inspectTypeScriptSource(rel, fs.readFileSync(abs, 'utf8'), 'frontend'))
  }

  const e2eDir = path.join(repoRoot, 'tests/e2e')
  for (const abs of collectTsFiles(e2eDir)) {
    const rel = path.relative(repoRoot, abs).split(path.sep).join('/')
    findings.push(...inspectTypeScriptSource(rel, fs.readFileSync(abs, 'utf8'), 'e2e'))
  }

  return findings
}

const isMain =
  typeof process !== 'undefined' &&
  Boolean(process.argv[1]) &&
  path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)

if (isMain) {
  const repoRoot = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '../..')
  const findings = runIdentifierChecks(repoRoot)
  if (findings.length === 0) {
    console.log('✓ Identifier governance passed (ID101-ID104, 0 violations)')
    process.exit(0)
  }
  console.error(`✗ Identifier governance failed with ${findings.length} violation(s):`)
  for (const f of findings) {
    console.error(`  [${f.rule}] ${f.subject}: ${f.message}`)
  }
  process.exit(1)
}
