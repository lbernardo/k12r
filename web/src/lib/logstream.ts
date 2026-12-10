import { ApiError } from './api'

export function appendLines(buffer: string[], chunk: string, carry: string, max: number): { lines: string[]; carry: string } {
  const parts = (carry + chunk).split('\n')
  const rest = parts.pop() ?? ''
  const lines = buffer.concat(parts)
  return { lines: lines.length > max ? lines.slice(lines.length - max) : lines, carry: rest }
}

export async function streamLog(url: string, opts: { signal: AbortSignal; onText: (chunk: string) => void }): Promise<void> {
  try {
    // No Accept header: the API server answers pods/log with text/plain and
    // rejects (406) a request that lists only that type.
    const res = await fetch(url, { credentials: 'same-origin', signal: opts.signal })
    if (!res.ok) {
      const text = await res.text()
      let body: { code?: unknown; reason?: string; message?: string } = {}
      try { body = JSON.parse(text) } catch { /* not JSON */ }
      throw new ApiError(res.status, typeof body.code === 'string' ? body.code : (body.reason ?? `http_${res.status}`), body.message ?? text.slice(0, 200))
    }
    if (!res.body) return
    const reader = res.body.pipeThrough(new TextDecoderStream()).getReader()
    for (;;) {
      const { done, value } = await reader.read()
      if (done) return
      opts.onText(value)
    }
  } catch (e) {
    if (e instanceof DOMException && e.name === 'AbortError') return
    throw e
  }
}
