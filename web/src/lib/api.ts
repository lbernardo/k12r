import { t } from '@/i18n'
export interface Cause {
  field: string
  message: string
}

export class ApiError extends Error {
  readonly status: number
  readonly code: string
  readonly causes: Cause[]

  constructor(status: number, code: string, message: string, causes: Cause[] = []) {
    super(message)
    this.name = 'ApiError'
    this.status = status
    this.code = code
    this.causes = causes
  }

  // field returns the server's message for a form field; "email" also
  // matches the API's "spec.email".
  field(name: string): string | undefined {
    return this.causes.find((c) => c.field === name || c.field.endsWith(`.${name}`))?.message
  }
}

let csrfToken = ''

export function setCsrfToken(token: string) {
  csrfToken = token
}

export const enc = encodeURIComponent

export async function request<T>(method: string, path: string, body?: unknown, signal?: AbortSignal): Promise<T> {
  const headers: Record<string, string> = { Accept: 'application/json' }
  if (body !== undefined) headers['Content-Type'] = 'application/json'
  if (method !== 'GET' && method !== 'HEAD' && csrfToken) headers['X-CSRF-Token'] = csrfToken

  let res: Response
  try {
    res = await fetch(path, {
      method,
      headers,
      credentials: 'same-origin',
      signal,
      body: body === undefined ? undefined : JSON.stringify(body),
    })
  } catch (e) {
    if (e instanceof DOMException && e.name === 'AbortError') throw e
    throw new ApiError(0, 'network', 'Could not reach the k12r server. Check your connection and try again.')
  }

  const text = await res.text()
  let data: unknown
  if (text) {
    try {
      data = JSON.parse(text)
    } catch {
      data = undefined
    }
  }
  if (!res.ok) {
    const err = (data ?? {}) as { code?: unknown; reason?: string; message?: string; details?: { causes?: Cause[] } }
    const code = typeof err.code === 'string' ? err.code : (err.reason ?? `http_${res.status}`)
    throw new ApiError(res.status, code, err.message ?? t('The server answered {status} {statusText}.', { status: res.status, statusText: res.statusText }), err.details?.causes ?? [])
  }
  return data as T
}

export const api = {
  get: <T>(path: string, signal?: AbortSignal) => request<T>('GET', path, undefined, signal),
  post: <T = void>(path: string, body: unknown = {}) => request<T>('POST', path, body),
  put: <T>(path: string, body: unknown) => request<T>('PUT', path, body),
  del: <T = void>(path: string) => request<T>('DELETE', path),
}
