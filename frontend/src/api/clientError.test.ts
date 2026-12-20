import { afterEach, describe, expect, it, vi } from 'vitest'
import { api, ApiError } from './client'
import { parseResponse, resolveApiErrorMessage } from './clientError'

const BODY_UUID_V7 = '01955e3c-1111-7aaa-8bbb-0123456789ab'
const HEADER_UUID_V7 = '01955e3c-2222-7ccc-9ddd-fedcba987654'

describe('ApiError requestId extraction', () => {
  afterEach(() => {
    vi.restoreAllMocks()
  })

  it('extracts valid UUIDv7 request_id from JSON error body', async () => {
    const res = new Response(
      JSON.stringify({ code: 'bad_request', message: 'Invalid payload', request_id: BODY_UUID_V7 }),
      {
        status: 400,
        headers: { 'Content-Type': 'application/json', 'X-Request-ID': HEADER_UUID_V7 },
      },
    )

    await expect(parseResponse(res)).rejects.toMatchObject({
      name: 'ApiError',
      status: 400,
      code: 'bad_request',
      message: 'Invalid payload',
      requestId: BODY_UUID_V7,
    })
  })

  it('falls back to X-Request-ID header when body omits request_id', async () => {
    vi.spyOn(globalThis, 'fetch').mockResolvedValueOnce(
      new Response(JSON.stringify({ code: 'internal_error', message: 'Boom' }), {
        status: 500,
        headers: { 'Content-Type': 'application/json', 'X-Request-Id': HEADER_UUID_V7 },
      }),
    )

    try {
      await api.getHealth()
      expect.unreachable('Expected api.getHealth to reject')
    } catch (err) {
      expect(err).toBeInstanceOf(ApiError)
      const apiErr = err as ApiError
      expect(apiErr.status).toBe(500)
      expect(apiErr.code).toBe('internal_error')
      expect(apiErr.requestId).toBe(HEADER_UUID_V7)
    }
  })

  it('rejects invalid or non-UUIDv7 header and body request IDs as null', async () => {
    const res = new Response(
      JSON.stringify({ code: 'forbidden', message: 'Denied', request_id: 'not-a-valid-uuidv7' }),
      {
        status: 403,
        headers: {
          'Content-Type': 'application/json',
          'X-Request-ID': '01955e3c-1234-4abc-8def-0123456789ab', // UUIDv4, not v7
        },
      },
    )

    try {
      await parseResponse(res)
      expect.unreachable('Expected parseResponse to reject')
    } catch (err) {
      expect(err).toBeInstanceOf(ApiError)
      expect((err as ApiError).requestId).toBeNull()
    }
  })

  it('extracts message_key and structured details and resolves localized fallback messages', async () => {
    const res = new Response(
      JSON.stringify({
        code: 'cursor_filter_mismatch',
        message: 'pagination cursor does not match the active query filters',
        message_key: 'error.cursor_filter_mismatch',
        request_id: BODY_UUID_V7,
        details: [
          {
            location: 'query',
            path: 'cursor',
            code: 'cursor_filter_mismatch',
            message: 'pagination cursor does not match the active query filters',
            message_key: 'error.cursor_filter_mismatch',
          },
        ],
      }),
      {
        status: 400,
        headers: { 'Content-Type': 'application/json' },
      },
    )

    try {
      await parseResponse(res)
      expect.unreachable('Expected parseResponse to reject')
    } catch (err) {
      expect(err).toBeInstanceOf(ApiError)
      const apiErr = err as ApiError
      expect(apiErr.messageKey).toBe('error.cursor_filter_mismatch')
      expect(apiErr.details).toEqual([
        {
          location: 'query',
          path: 'cursor',
          code: 'cursor_filter_mismatch',
          message: 'pagination cursor does not match the active query filters',
          messageKey: 'error.cursor_filter_mismatch',
        },
      ])
      expect(
        resolveApiErrorMessage(apiErr, {
          'error.cursor_filter_mismatch': 'Pagination cursor does not match active filters.',
        }),
      ).toBe('Pagination cursor does not match active filters.')
      expect(resolveApiErrorMessage(apiErr, {})).toBe('pagination cursor does not match the active query filters')
    }
  })
})
