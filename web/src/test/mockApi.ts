// mockApi replaces fetch with a table of "METHOD /path" handlers. A handler is
// a JSON body (answered with 200) or a function returning a body or a Response.

export interface Call {
  method: string
  path: string
  body: unknown
  headers: Headers
}

type Handler = unknown | ((body: unknown, url: URL) => unknown)

export function reply(status: number, body?: unknown): Response {
  return new Response(body === undefined ? null : JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  })
}

export function mockApi(routes: Record<string, Handler>) {
  const calls: Call[] = []
  const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = new URL(String(input), 'http://localhost')
    const method = (init?.method ?? 'GET').toUpperCase()
    const body = typeof init?.body === 'string' ? JSON.parse(init.body) : undefined
    calls.push({ method, path: url.pathname + url.search, body, headers: new Headers(init?.headers) })
    const key = `${method} ${url.pathname}`
    if (!(key in routes)) return reply(404, { code: 'not_found', message: `unmocked ${key}` })
    const route = routes[key]
    const out = typeof route === 'function' ? (route as (b: unknown, u: URL) => unknown)(body, url) : route
    return out instanceof Response ? out : reply(200, out)
  })
  vi.stubGlobal('fetch', fetchMock)
  return { calls }
}
