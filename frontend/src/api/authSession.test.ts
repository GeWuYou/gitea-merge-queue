import { afterEach, describe, expect, it, vi } from 'vitest'
import { ensureFreshAccessToken, getAccessToken, request, setAccessToken } from './authSession'

describe('authSession token freshness and single-refresh 401 retry', () => {
  afterEach(() => {
    vi.restoreAllMocks()
    setAccessToken(null)
  })

  it('proactively refreshes an expiring token in ensureFreshAccessToken', async () => {
    setAccessToken('expiring-jwt', 10)
    const fetchMock = vi.spyOn(globalThis, 'fetch').mockResolvedValueOnce(
      new Response(
        JSON.stringify({
          authenticated: true,
          auth_required: true,
          access_token: 'fresh-jwt',
          token_type: 'Bearer',
          expires_in: 900,
        }),
        { status: 200, headers: { 'Content-Type': 'application/json' } },
      ),
    )

    const token = await ensureFreshAccessToken()
    expect(token).toBe('fresh-jwt')
    expect(getAccessToken()).toBe('fresh-jwt')
    expect(fetchMock).toHaveBeenCalledTimes(1)
    expect(fetchMock.mock.calls[0][0]).toBe('/api/v1/auth/refresh')
  })

  it('retries directly without a second refresh when token already rotated during an in-flight 401', async () => {
    setAccessToken('stale-jwt', 900)
    let refreshCalls = 0
    const fetchMock = vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
      const url = String(input)
      if (url === '/api/v1/auth/refresh') {
        refreshCalls++
        return new Response(
          JSON.stringify({
            authenticated: true,
            auth_required: true,
            access_token: 'rotated-jwt',
            token_type: 'Bearer',
            expires_in: 900,
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        )
      }
      const authHeader = (init?.headers as Record<string, string> | undefined)?.Authorization
      if (authHeader === 'Bearer stale-jwt') {
        // Simulate a sibling request/tab rotating memoryAccessToken while this request returned 401.
        setAccessToken('sibling-rotated-jwt', 900)
        return new Response(JSON.stringify({ code: 'unauthorized', message: 'expired' }), {
          status: 401,
          headers: { 'Content-Type': 'application/json' },
        })
      }
      return new Response(JSON.stringify({ ok: true }), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      })
    })

    const res = await request<{ ok: boolean }>('/api/v1/overview')
    expect(res).toEqual({ ok: true })
    expect(refreshCalls).toBe(0)
    expect(fetchMock).toHaveBeenCalledTimes(2)
    const [, retryInit] = fetchMock.mock.calls[1]
    expect((retryInit?.headers as Record<string, string>).Authorization).toBe('Bearer sibling-rotated-jwt')
  })
})
