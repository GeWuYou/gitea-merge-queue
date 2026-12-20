import { extractRequestId } from '@/platform/diagnosticId'

export interface ApiErrorDetail {
  readonly location: 'path' | 'query' | 'header' | 'body'
  readonly path: string
  readonly code: string
  readonly message: string
  readonly messageKey: string | null
}

export class ApiError extends Error {
  readonly status: number
  readonly code: string
  readonly requestId: string | null
  readonly messageKey: string | null
  readonly details: readonly ApiErrorDetail[]

  constructor(
    status: number,
    code: string,
    message: string,
    requestId: string | null = null,
    messageKey: string | null = null,
    details: readonly ApiErrorDetail[] = [],
  ) {
    super(message)
    this.name = 'ApiError'
    this.status = status
    this.code = code
    this.requestId = requestId
    this.messageKey = messageKey
    this.details = details
  }
}

function parseErrorDetails(raw: unknown): ApiErrorDetail[] {
  if (!Array.isArray(raw)) return []
  const out: ApiErrorDetail[] = []
  for (const item of raw) {
    if (!item || typeof item !== 'object') continue
    const rec = item as Record<string, unknown>
    const loc = rec.location
    if (loc !== 'path' && loc !== 'query' && loc !== 'header' && loc !== 'body') continue
    if (typeof rec.code !== 'string' || typeof rec.message !== 'string') continue
    out.push({
      location: loc,
      path: typeof rec.path === 'string' ? rec.path : '',
      code: rec.code,
      message: rec.message,
      messageKey: typeof rec.message_key === 'string' && rec.message_key ? rec.message_key : null,
    })
  }
  return out
}

export function resolveApiErrorMessage(err: unknown, catalog: Readonly<Record<string, string>>): string {
  if (err instanceof ApiError) {
    if (err.messageKey && catalog[err.messageKey]) {
      return catalog[err.messageKey]
    }
    const codeKey = `error.${err.code}`
    if (catalog[codeKey]) {
      return catalog[codeKey]
    }
    return err.message
  }
  if (err instanceof Error) return err.message
  return String(err)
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
    const messageKey = typeof parsed?.message_key === 'string' && parsed.message_key ? parsed.message_key : null
    const details = parseErrorDetails(parsed?.details)
    throw new ApiError(res.status, code, message, requestId, messageKey, details)
  }
  return parsed as T
}
