import { describe, expect, it } from 'vitest'
import { DIAGNOSTIC_ID_PATTERN, extractRequestId, isDiagnosticId } from './diagnosticId'

const VALID_UUID_V7_A = '01955e3c-1234-7abc-8def-0123456789ab'
const VALID_UUID_V7_B = '01955e3c-9999-7000-b123-abcdef012345'

describe('diagnosticId', () => {
  it('validates canonical lowercase UUIDv7 strings', () => {
    expect(DIAGNOSTIC_ID_PATTERN.test(VALID_UUID_V7_A)).toBe(true)
    expect(isDiagnosticId(VALID_UUID_V7_A)).toBe(true)
    expect(isDiagnosticId(VALID_UUID_V7_B)).toBe(true)
  })

  it('rejects non-UUIDv7, uppercase, malformed, or non-string values', () => {
    expect(isDiagnosticId(VALID_UUID_V7_A.toUpperCase())).toBe(false)
    expect(isDiagnosticId('01955e3c-1234-4abc-8def-0123456789ab')).toBe(false) // UUIDv4
    expect(isDiagnosticId('01955e3c-1234-7abc-7def-0123456789ab')).toBe(false) // invalid variant
    expect(isDiagnosticId('trace-abc-123')).toBe(false)
    expect(isDiagnosticId('')).toBe(false)
    expect(isDiagnosticId(null)).toBe(false)
    expect(isDiagnosticId(undefined)).toBe(false)
    expect(isDiagnosticId(42)).toBe(false)
  })

  it('prefers valid body request_id and falls back to valid X-Request-ID header', () => {
    expect(extractRequestId(VALID_UUID_V7_A, VALID_UUID_V7_B)).toBe(VALID_UUID_V7_A)
    expect(extractRequestId(undefined, VALID_UUID_V7_B)).toBe(VALID_UUID_V7_B)
    expect(extractRequestId('invalid-body-id', `  ${VALID_UUID_V7_B}  `)).toBe(VALID_UUID_V7_B)
    expect(extractRequestId('invalid-body-id', 'invalid-header-id')).toBeNull()
    expect(extractRequestId(null, null)).toBeNull()
  })
})
