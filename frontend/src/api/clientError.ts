import { extractRequestId } from '@/platform/diagnosticId'

export class ApiError extends Error {
  readonly status: number
  readonly code: string
  readonly requestId: string | null

  constructor(status: number, code: string, message: string, requestId: string | null = null) {
    super(message)
    this.name = 'ApiError'
    this.status = status
    this.code = code
    this.requestId = requestId
  }
}

export async function parseResponse<T>(res: Response): Promise<T> {
  const text = await res.text()
  let parsed: Record<string, unknown> | null = null
  if (text) {
    try {
      parsed = JSON.parse(text) as Record<string, unknown>
    } catch {
      if (!res.ok) {
        const requestId = extractRequestId(undefined, res.headers.get('X-Request-ID'))
        throw new ApiError(res.status, 'http_error', res.statusText || text, requestId)
      }
      throw new SyntaxError('Unexpected non-JSON response')
    }
  }
  if (!res.ok) {
    const code = typeof parsed?.code === 'string' ? parsed.code : 'http_error'
    const message = typeof parsed?.message === 'string' ? parsed.message : res.statusText
    const requestId = extractRequestId(parsed?.request_id, res.headers.get('X-Request-ID'))
    throw new ApiError(res.status, code, message, requestId)
  }
  return parsed as T
}
