import { decodeFrame, encodeInput, encodeResize, execUrl, ExecSession } from './exec'

class FakeSocket {
  static last: FakeSocket
  binaryType = ''
  readyState = 0
  sent: Uint8Array[] = []
  onopen: (() => void) | null = null
  onmessage: ((e: { data: ArrayBuffer }) => void) | null = null
  onclose: ((e: { code: number }) => void) | null = null
  onerror: (() => void) | null = null
  constructor(public url: string, public protocols: string[]) { FakeSocket.last = this }
  send(d: Uint8Array) { this.sent.push(d) }
  close() { this.readyState = 3; this.onclose?.({ code: 1000 }) }
}
const frame = (channel: number, text: string) => { const b = new TextEncoder().encode(text); const o = new Uint8Array(b.length + 1); o[0] = channel; o.set(b, 1); return o.buffer }
const factory = (u: string, p: string[]) => new FakeSocket(u, p) as unknown as WebSocket

test('execUrl asks for a tty shell on the console route', () => {
  const u = new URL(execUrl({ protocol: 'https:', host: 'k12r.test' }, 'dev', 'a', 'web-1', 'app', ['/bin/sh']))
  expect(u.protocol).toBe('wss:')
  expect(u.host).toBe('k12r.test')
  expect(u.pathname).toBe('/api/v1/clusters/dev/kube/api/v1/namespaces/a/pods/web-1/exec')
  expect(u.searchParams.getAll('command')).toEqual(['/bin/sh'])
  expect(u.searchParams.get('container')).toBe('app')
  for (const k of ['stdin', 'stdout', 'tty']) expect(u.searchParams.get(k)).toBe('true')
  expect(u.searchParams.get('stderr')).toBeNull()
  expect(new URL(execUrl({ protocol: 'http:', host: 'x' }, 'dev', 'a', 'p', '', ['sh'])).protocol).toBe('ws:')
})

test('frames carry the channel in the first byte', () => {
  expect([...encodeInput('ls')]).toEqual([0, 108, 115])
  const r = encodeResize(80, 24)
  expect(r[0]).toBe(4)
  expect(JSON.parse(new TextDecoder().decode(r.slice(1)))).toEqual({ Width: 80, Height: 24 })
  expect(decodeFrame(frame(1, 'hi'))).toMatchObject({ channel: 1, text: 'hi' })
})

test('ExecSession wires output, input, resize and the exit status', () => {
  const out: string[] = [], status: [string, boolean][] = [], closed: string[] = []
  const s = new ExecSession('wss://x/exec', {
    onOutput: (b) => out.push(new TextDecoder().decode(b)),
    onStatus: (t, ok) => status.push([t, ok]),
    onClose: (r) => closed.push(r),
  }, factory)
  const ws = FakeSocket.last
  expect(ws.protocols).toEqual(['v4.channel.k8s.io'])
  expect(ws.binaryType).toBe('arraybuffer')
  ws.readyState = 1
  ws.onopen?.()
  s.sendInput('ls\n')
  s.resize(100, 30)
  expect(ws.sent.some((m) => m[0] === 0)).toBe(true)
  expect(ws.sent.some((m) => m[0] === 4)).toBe(true)
  ws.onmessage?.({ data: frame(1, 'out') })
  ws.onmessage?.({ data: frame(3, JSON.stringify({ status: 'Success' })) })
  expect(out).toEqual(['out'])
  expect(status).toEqual([['', true]])
  ws.close()
  expect(closed).toEqual(['exit'])
})

test('a failure status is reported with its message and closes as an error', () => {
  const status: [string, boolean][] = [], closed: string[] = []
  new ExecSession('wss://x/exec', { onOutput: () => {}, onStatus: (t, ok) => status.push([t, ok]), onClose: (r) => closed.push(r) }, factory)
  const ws = FakeSocket.last
  ws.onmessage?.({ data: frame(3, JSON.stringify({ status: 'Failure', message: 'command terminated with exit code 1' })) })
  ws.close()
  expect(status).toEqual([['command terminated with exit code 1', false]])
  expect(closed).toEqual(['exit'])
})

test('a socket that closes before any status is "closed"; an error event is "error"', () => {
  const closed: string[] = []
  new ExecSession('wss://x/exec', { onOutput: () => {}, onStatus: () => {}, onClose: (r) => closed.push(r) }, factory)
  FakeSocket.last.close()
  new ExecSession('wss://x/exec', { onOutput: () => {}, onStatus: () => {}, onClose: (r) => closed.push(r) }, factory)
  FakeSocket.last.onerror?.()
  expect(closed).toEqual(['closed', 'error'])
})
