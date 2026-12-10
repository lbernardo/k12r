import { kubePath } from './kube'

const PROTOCOL = 'v4.channel.k8s.io'
const STDIN = 0, STDOUT = 1, STDERR = 2, ERROR = 3, RESIZE = 4

export function execUrl(loc: { protocol: string; host: string }, cluster: string, ns: string, pod: string, container: string, command: string[]): string {
  const q = new URLSearchParams()
  for (const c of command) q.append('command', c)
  if (container) q.set('container', container)
  q.set('stdin', 'true')
  q.set('stdout', 'true')
  q.set('tty', 'true')
  const scheme = loc.protocol === 'https:' ? 'wss' : 'ws'
  const path = kubePath(cluster, `/api/v1/namespaces/${encodeURIComponent(ns)}/pods/${encodeURIComponent(pod)}/exec`)
  return `${scheme}://${loc.host}${path}?${q}`
}

function frame(channel: number, payload: Uint8Array): Uint8Array {
  const out = new Uint8Array(payload.length + 1)
  out[0] = channel
  out.set(payload, 1)
  return out
}

export const encodeInput = (text: string) => frame(STDIN, new TextEncoder().encode(text))
export const encodeResize = (cols: number, rows: number) => frame(RESIZE, new TextEncoder().encode(JSON.stringify({ Width: cols, Height: rows })))

export function decodeFrame(data: ArrayBuffer): { channel: number; text: string; bytes: Uint8Array } {
  const all = new Uint8Array(data)
  const bytes = all.slice(1)
  return { channel: all[0] ?? -1, text: new TextDecoder().decode(bytes), bytes }
}

export interface ExecHandlers {
  onOutput(bytes: Uint8Array): void
  onStatus(text: string, ok: boolean): void
  onClose(reason: 'exit' | 'closed' | 'error'): void
}

export class ExecSession {
  private ws: WebSocket
  private finished = false
  private ended = false

  constructor(url: string, private h: ExecHandlers, wsFactory: (url: string, protocols: string[]) => WebSocket = (u, p) => new WebSocket(u, p)) {
    this.ws = wsFactory(url, [PROTOCOL])
    this.ws.binaryType = 'arraybuffer'
    this.ws.onmessage = (e) => {
      const f = decodeFrame(e.data as ArrayBuffer)
      if (f.channel === STDOUT || f.channel === STDERR) this.h.onOutput(f.bytes)
      else if (f.channel === ERROR) this.status(f.text)
    }
    this.ws.onerror = () => this.end('error')
    this.ws.onclose = () => this.end(this.finished ? 'exit' : 'closed')
  }

  /** onOpen runs once the socket is open (used to send the initial size). */
  set onOpen(fn: () => void) { this.ws.onopen = fn }

  private status(text: string) {
    this.finished = true
    try {
      const s = JSON.parse(text) as { status?: string; message?: string }
      this.h.onStatus(s.status === 'Success' ? '' : (s.message ?? 'The command failed.'), s.status === 'Success')
    } catch {
      this.h.onStatus(text, false)
    }
  }

  private end(reason: 'exit' | 'closed' | 'error') {
    if (this.ended) return
    this.ended = true
    this.h.onClose(reason)
  }

  private send(b: Uint8Array) {
    if (this.ws.readyState === 1) this.ws.send(b) // OPEN
  }

  sendInput(text: string) { this.send(encodeInput(text)) }
  resize(cols: number, rows: number) { this.send(encodeResize(cols, rows)) }
  close() { this.ws.close() }
}
