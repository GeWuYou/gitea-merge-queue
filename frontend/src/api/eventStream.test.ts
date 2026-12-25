import { afterEach, describe, expect, it, vi } from 'vitest'
import * as client from './client'
import { connectEventStream, type RealtimeConnectionStatus, type RealtimeTopic } from './eventStream'

function makeStreamResponse(chunks: string[], status = 200): Response {
  const encoder = new TextEncoder()
  const stream = new ReadableStream<Uint8Array>({
    start(controller) {
      for (const chunk of chunks) {
        controller.enqueue(encoder.encode(chunk))
      }
      controller.close()
    },
  })
  return new Response(stream, {
    status,
    headers: { 'Content-Type': 'text/event-stream; charset=utf-8' },
  })
}

describe('connectEventStream', () => {
  afterEach(() => {
    vi.restoreAllMocks()
    client.setAccessToken(null)
  })

  it('attaches Bearer token and parses chunked SSE connected and invalidate frames', async () => {
    client.setAccessToken('jwt-test-token')
    const fetchMock = vi
      .spyOn(globalThis, 'fetch')
      .mockResolvedValueOnce(
        makeStreamResponse([
          'event: conne',
          'cted\ndata: {"topics":["overview","queues"]}\n\n',
          'event: heartbeat\ndata: {"ts":"2026-12-20T00:00:00Z"}\n\n',
          'event: invalidate\ndata: {"topics":["queues","events","audit","access","update","unknown"]}\n\n',
        ]),
      )

    const statuses: RealtimeConnectionStatus[] = []
    const connectedTopics: RealtimeTopic[][] = []
    const invalidated: RealtimeTopic[][] = []

    const stop = connectEventStream({
      onStatus: (s) => statuses.push(s),
      onConnected: (t) => connectedTopics.push(t),
      onInvalidate: (t) => invalidated.push(t),
      initialRetryMs: 60_000,
    })

    await vi.waitFor(() => {
      expect(invalidated).toEqual([['queues', 'events', 'audit', 'access', 'update']])
    })
    stop()

    expect(connectedTopics).toEqual([['overview', 'queues']])
    expect(statuses).toContain('connected')
    const [, init] = fetchMock.mock.calls[0]
    expect((init?.headers as Record<string, string>).Authorization).toBe('Bearer jwt-test-token')
  })

  it('stops reconnecting and transitions to unavailable on 403', async () => {
    const fetchMock = vi.spyOn(globalThis, 'fetch').mockResolvedValueOnce(new Response('{}', { status: 403 }))
    const statuses: RealtimeConnectionStatus[] = []

    const stop = connectEventStream({
      onStatus: (s) => statuses.push(s),
      onInvalidate: () => {},
      initialRetryMs: 50,
    })

    await vi.waitFor(() => {
      expect(statuses).toContain('unavailable')
    })
    stop()
    expect(fetchMock).toHaveBeenCalledTimes(1)
  })

  it('refreshes session once and reconnects on 401', async () => {
    vi.spyOn(client, 'refreshSessionOnce').mockImplementation(async () => {
      client.setAccessToken('refreshed-jwt')
      return {
        authenticated: true,
        auth_required: true,
        access_token: 'refreshed-jwt',
        token_type: 'Bearer',
        expires_in: 900,
      }
    })
    const fetchMock = vi
      .spyOn(globalThis, 'fetch')
      .mockResolvedValueOnce(new Response('{}', { status: 401 }))
      .mockResolvedValueOnce(makeStreamResponse(['event: connected\ndata: {"topics":["overview"]}\n\n']))

    const statuses: RealtimeConnectionStatus[] = []
    const stop = connectEventStream({
      onStatus: (s) => statuses.push(s),
      onInvalidate: () => {},
      initialRetryMs: 60_000,
    })

    await vi.waitFor(() => {
      expect(statuses).toContain('connected')
    })
    stop()
    expect(fetchMock).toHaveBeenCalledTimes(2)
    const [, secondInit] = fetchMock.mock.calls[1]
    expect((secondInit?.headers as Record<string, string>).Authorization).toBe('Bearer refreshed-jwt')
  })

  it('proactively refreshes expiring token via ensureFreshAccessToken before opening SSE stream', async () => {
    const ensureSpy = vi.spyOn(client, 'ensureFreshAccessToken').mockResolvedValue('proactive-fresh-jwt')
    const fetchMock = vi
      .spyOn(globalThis, 'fetch')
      .mockResolvedValueOnce(makeStreamResponse(['event: connected\ndata: {"topics":["overview"]}\n\n']))

    const statuses: RealtimeConnectionStatus[] = []
    const stop = connectEventStream({
      onStatus: (s) => statuses.push(s),
      onInvalidate: () => {},
      initialRetryMs: 60_000,
    })

    await vi.waitFor(() => {
      expect(statuses).toContain('connected')
    })
    stop()
    expect(ensureSpy).toHaveBeenCalledTimes(1)
    expect(fetchMock).toHaveBeenCalledTimes(1)
    const [, firstInit] = fetchMock.mock.calls[0]
    expect((firstInit?.headers as Record<string, string>).Authorization).toBe('Bearer proactive-fresh-jwt')
  })
})
