import { BUSINESS_ID_SOURCE } from './businessId'

/**
 * Canonical lowercase UUIDv7 diagnostic / request identifier validation and extraction.
 * Matches RFC 9562 UUIDv7 values emitted by the Go backend (`backend/internal/diagnostics`).
 */
export const DIAGNOSTIC_ID_PATTERN = new RegExp(BUSINESS_ID_SOURCE)

export function isDiagnosticId(v: unknown): v is string {
  return typeof v === 'string' && DIAGNOSTIC_ID_PATTERN.test(v)
}

export function extractRequestId(bodyId: unknown, headerId: string | null): string | null {
  if (typeof bodyId === 'string') {
    const trimmed = bodyId.trim()
    if (isDiagnosticId(trimmed)) return trimmed
  }
  if (typeof headerId === 'string') {
    const trimmed = headerId.trim()
    if (isDiagnosticId(trimmed)) return trimmed
  }
  return null
}
