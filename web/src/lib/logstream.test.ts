import { appendLines, streamLog } from './logstream'

test('appendLines keeps a partial last line for the next chunk', () => {
  let r = appendLines([], 'one\ntwo\nthr', '', 100)
  expect(r).toEqual({ lines: ['one', 'two'], carry: 'thr' })
  r = appendLines(r.lines, 'ee\nfour\n', r.carry, 100)
  expect(r).toEqual({ lines: ['one', 'two', 'three', 'four'], carry: '' })
})

test('appendLines keeps only the last max lines', () => {
  const r = appendLines(['a', 'b'], 'c\nd\n', '', 3)
  expect(r.lines).toEqual(['b', 'c', 'd'])
})

test('streamLog delivers chunks and ends with the body', async () => {
  const enc = new TextEncoder()
  const body = new ReadableStream({ start(c) { c.enqueue(enc.encode('hello\n')); c.enqueue(enc.encode('world\n')); c.close() } })
  vi.stubGlobal('fetch', vi.fn(async () => new Response(body, { status: 200 })))
  const got: string[] = []
  await streamLog('/x', { signal: new AbortController().signal, onText: (t) => got.push(t) })
  expect(got.join('')).toBe('hello\nworld\n')
})

test('streamLog turns a Status body into an ApiError', async () => {
  vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify({ kind: 'Status', code: 403, reason: 'Forbidden', message: 'pods/log is forbidden' }), { status: 403 })))
  await expect(streamLog('/x', { signal: new AbortController().signal, onText: () => {} })).rejects.toMatchObject({ status: 403, message: 'pods/log is forbidden' })
})

test('streamLog resolves quietly when aborted', async () => {
  const ctl = new AbortController()
  vi.stubGlobal('fetch', vi.fn(async (_u: string, init: RequestInit) => {
    await new Promise((_, rej) => init.signal?.addEventListener('abort', () => rej(new DOMException('aborted', 'AbortError'))))
  }))
  const p = streamLog('/x', { signal: ctl.signal, onText: () => {} })
  ctl.abort()
  await expect(p).resolves.toBeUndefined()
})

test('streamLog sends no Accept header, which the API server rejects for logs', async () => {
  const f = vi.fn(async () => new Response('x\n', { status: 200 }))
  vi.stubGlobal('fetch', f)
  await streamLog('/x', { signal: new AbortController().signal, onText: () => {} })
  const init = (f.mock.calls[0] as unknown as [string, RequestInit])[1]
  expect(new Headers(init.headers).has('accept')).toBe(false)
})
