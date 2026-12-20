import path from 'node:path'
import { fileURLToPath } from 'node:url'
import { describe, expect, it } from 'vitest'
import { BUSINESS_ID_SOURCE } from '../src/platform/businessId'
import { inspectOpenAPIContract, inspectTypeScriptSource, runIdentifierChecks } from './check-identifiers'

describe('check-identifiers (ID101-ID104)', () => {
  it('passes against the live repository OpenAPI spec, frontend/src, and tests/e2e', () => {
    const repoRoot = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '../..')
    expect(runIdentifierChecks(repoRoot)).toEqual([])
  })

  it('flags missing ResourceID/DiagnosticID, unannotated *_id fields, and invalid pagination bounds (ID101)', () => {
    const findings = inspectOpenAPIContract({
      components: {
        schemas: {
          ResourceID: { type: 'string', format: 'uuid', pattern: BUSINESS_ID_SOURCE },
          // Missing DiagnosticID
          Widget: {
            type: 'object',
            properties: {
              id: { type: 'integer' },
              external_id: { type: 'string', 'x-identifier-kind': 'third-party' }, // missing reason
            },
          },
        },
      },
      paths: {
        '/api/v1/widgets': {
          get: {
            parameters: [
              { name: 'limit', in: 'query', schema: { type: 'integer' } },
              { name: 'offset', in: 'query', schema: { type: 'integer', minimum: -1 } },
            ],
          },
        },
      },
    })

    const subjects = findings.map((f) => `${f.rule}:${f.subject}`)
    expect(subjects).toContain('ID101:components.schemas.DiagnosticID')
    expect(subjects).toContain('ID101:components.schemas.Widget.id')
    expect(subjects).toContain('ID101:components.schemas.Widget.external_id')
    expect(subjects).toContain('ID101:GET /api/v1/widgets.param(limit)')
    expect(subjects).toContain('ID101:GET /api/v1/widgets.param(offset)')
  })

  it('flags client ID generation (ID102), duplicated UUID regex/len36 (ID103), and E2E violations (ID104)', () => {
    const badFrontend = `
import { v4 } from 'uuid'
export const localId = crypto.randomUUID()
export function createOrderId() { return String(Date.now()) }
export const dup = /^[0-9a-f]{8}-[0-9a-f]{4}-7[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/
export const ok = (s: string) => s.length === 36
export const unused = v4
`
    const feFindings = inspectTypeScriptSource('frontend/src/sample.ts', badFrontend, 'frontend')
    expect(feFindings.some((f) => f.rule === 'ID102')).toBe(true)
    expect(feFindings.some((f) => f.rule === 'ID103')).toBe(true)

    const badE2E = `
export const payload = { attempt_id: crypto.randomUUID() }
export const dup = /[0-9a-f]{8}-[0-9a-f]{4}-7[0-9a-f]{3}/
`
    const e2eFindings = inspectTypeScriptSource('tests/e2e/bad.spec.ts', badE2E, 'e2e')
    expect(e2eFindings.filter((f) => f.rule === 'ID104').length).toBe(2)
  })
})
