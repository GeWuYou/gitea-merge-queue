import { describe, expect, it } from 'vitest'
import { isBusinessId } from './businessId'

describe('businessId', () => {
  it('accepts canonical lowercase UUIDv7 strings', () => {
    expect(isBusinessId('0195b4e2-3d9a-7000-8000-000000000001')).toBe(true)
    expect(isBusinessId('01960c9e-1a2b-7c3d-9e4f-5a6b7c8d9e0f')).toBe(true)
    expect(isBusinessId('01960c9e-1a2b-7c3d-be4f-5a6b7c8d9e0f')).toBe(true)
  })

  it('rejects uppercase, UUIDv4, invalid variant, and non-strings', () => {
    expect(isBusinessId('0195B4E2-3D9A-7000-8000-000000000001')).toBe(false)
    expect(isBusinessId('550e8400-e29b-41d4-a716-446655440000')).toBe(false)
    expect(isBusinessId('01960c9e-1a2b-7c3d-ce4f-5a6b7c8d9e0f')).toBe(false)
    expect(isBusinessId('')).toBe(false)
    expect(isBusinessId(42)).toBe(false)
    expect(isBusinessId(null)).toBe(false)
  })
})
