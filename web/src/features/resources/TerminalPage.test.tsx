import { screen, waitFor } from '@testing-library/react'
import { RequireAuth } from '@/lib/auth'
import { plain } from '@/test/fixtures'
import { mockApi } from '@/test/mockApi'
import { renderRoutes } from '@/test/render'
import { TerminalPage } from './TerminalPage'

const h = vi.hoisted(() => ({
  term: null as null | {
    write: ReturnType<typeof vi.fn>
    dispose: ReturnType<typeof vi.fn>
    data: ((s: string) => void) | null
    resized: ((d: { cols: number; rows: number }) => void) | null
  },
  sessions: [] as { url: string; handlers: { onOutput(b: Uint8Array): void; onStatus(t: string, ok: boolean): void; onClose(r: string): void }; sendInput: ReturnType<typeof vi.fn>; resize: ReturnType<typeof vi.fn>; close: ReturnType<typeof vi.fn> }[],
}))

vi.mock('@xterm/xterm/css/xterm.css', () => ({}))
vi.mock('@xterm/xterm', () => ({
  Terminal: class {
    cols = 80
    rows = 24
    write = vi.fn()
    dispose = vi.fn()
    loadAddon = vi.fn()
    open = vi.fn()
    data: ((s: string) => void) | null = null
    resized: ((d: { cols: number; rows: number }) => void) | null = null
    constructor() { h.term = this as never }
    onData(f: (s: string) => void) { this.data = f; return { dispose() {} } }
    onResize(f: (d: { cols: number; rows: number }) => void) { this.resized = f; return { dispose() {} } }
  },
}))
vi.mock('@xterm/addon-fit', () => ({
  FitAddon: class { fit = vi.fn(); proposeDimensions = vi.fn() },
}))
vi.mock('@/lib/exec', async (orig) => {
  const real = await orig<typeof import('@/lib/exec')>()
  class ExecSession {
    sendInput = vi.fn()
    resize = vi.fn()
    close = vi.fn()
    constructor(public url: string, public handlers: never) { h.sessions.push(this as never) }
  }
  return { ...real, ExecSession }
})

const routes = [{ path: '/clusters/:name/terminal/:ns/:pod', element: <RequireAuth><TerminalPage /></RequireAuth> }]
const podPath = '/api/v1/clusters/dev/kube/api/v1/namespaces/a/pods/web-1'
const pod = { metadata: { name: 'web-1', namespace: 'a' }, spec: { containers: [{ name: 'app' }, { name: 'sidecar' }] } }

beforeEach(() => { h.sessions.length = 0; h.term = null })

async function connect() {
  mockApi({ 'GET /api/v1/me': plain, [`GET ${podPath}`]: pod })
  const r = renderRoutes(routes, '/clusters/dev/terminal/a/web-1')
  await r.user.click(await screen.findByRole('button', { name: 'Connect' }))
  return r
}

test('offers container and shell pickers and connects with the right URL', async () => {
  await connect()
  expect(screen.getByLabelText('Container')).toHaveValue('app')
  expect(screen.getByLabelText('Shell')).toHaveValue('/bin/sh')
  const u = new URL(h.sessions[0]!.url)
  expect(u.pathname).toBe(`${podPath}/exec`)
  expect(u.searchParams.get('container')).toBe('app')
  expect(u.searchParams.getAll('command')).toEqual(['/bin/sh'])
})

test('session output is written to the terminal and typing is sent', async () => {
  await connect()
  h.sessions[0]!.handlers.onOutput(new Uint8Array([104, 105]))
  expect(h.term!.write).toHaveBeenCalledWith(new Uint8Array([104, 105]))
  h.term!.data!('ls\r')
  expect(h.sessions[0]!.sendInput).toHaveBeenCalledWith('ls\r')
  h.term!.resized!({ cols: 100, rows: 30 })
  expect(h.sessions[0]!.resize).toHaveBeenCalledWith(100, 30)
})

test('Disconnect closes the session', async () => {
  const { user } = await connect()
  await user.click(screen.getByRole('button', { name: 'Disconnect' }))
  expect(h.sessions[0]!.close).toHaveBeenCalled()
})

test('an error close mentions pods/exec and offers Reconnect', async () => {
  await connect()
  h.sessions[0]!.handlers.onClose('error')
  expect(await screen.findByText(/pods\/exec/)).toBeInTheDocument()
  await waitFor(() => expect(screen.getByRole('button', { name: 'Reconnect' })).toBeInTheDocument())
})
