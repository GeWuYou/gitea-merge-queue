/**
 * Canonical lowercase RFC 9562 UUIDv7 business identifier validation.
 * Matches backend `internal/identifier` and OpenAPI `components.schemas.ResourceID`.
 */
export const BUSINESS_ID_SOURCE = '^[0-9a-f]{8}-[0-9a-f]{4}-7[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$'

const BUSINESS_ID_PATTERN = new RegExp(BUSINESS_ID_SOURCE)

export function isBusinessId(value: unknown): value is string {
  return typeof value === 'string' && BUSINESS_ID_PATTERN.test(value)
}
