import { FitAddon } from '@xterm/addon-fit'
import { Terminal } from '@xterm/xterm'
import '@xterm/xterm/css/xterm.css'
import { useQuery } from '@tanstack/react-query'
import { useEffect, useMemo, useRef, useState } from 'react'
import { useParams, useSearchParams } from 'react-router'
import { api, enc } from '@/lib/api'
import { ExecSession, execUrl } from '@/lib/exec'
import { kubePath, type KubeObject } from '@/lib/kube'
import { Button } from '@/ui/Button'
import { ErrorBanner } from '@/ui/ErrorBanner'
import { Select } from '@/ui/Field'
import { Loading } from '@/ui/Loading'
import { PageHeader } from '@/ui/PageHeader'
import { t } from '@/i18n'

type Phase = 'idle' | 'connecting' | 'connected' | 'ended'

export function TerminalPage() {
  const { name = '', ns = '', pod = '' } = useParams()
  const [search, setSearch] = useSearchParams()
  const podQuery = useQuery({
    queryKey: ['kube', name, 'pod', ns, pod],
    queryFn: ({ signal }) => api.get<KubeObject>(kubePath(name, `/api/v1/namespaces/${enc(ns)}/pods/${enc(pod)}`), signal),
    retry: false,
  })
  const containers = useMemo(() => {
    const spec = (podQuery.data?.spec ?? {}) as { containers?: { name: string }[] }
    return (spec.containers ?? []).map((c) => c.name)
  }, [podQuery.data])
  const container = search.get('container') ?? containers[0] ?? ''
  const [shell, setShell] = useState('/bin/sh')
  const [phase, setPhase] = useState<Phase>('idle')
  const [message, setMessage] = useState('')
  const hostRef = useRef<HTMLDivElement>(null)
  const cleanup = useRef<(() => void) | null>(null)
  const sessionRef = useRef<ExecSession | null>(null)

  const stop = () => {
    cleanup.current?.()
    cleanup.current = null
    sessionRef.current = null
  }
  useEffect(() => stop, [])

  const connect = () => {
    const host = hostRef.current
    if (!host) return
    stop()
    host.textContent = ''
    setPhase('connecting')
    setMessage('')
    const term = new Terminal({ cursorBlink: true, fontFamily: 'IBM Plex Mono, monospace', fontSize: 13, theme: { background: '#0b0d10' } })
    const fit = new FitAddon()
    term.loadAddon(fit)
    term.open(host)
    fit.fit()
    let failure = ''
    let closing = false
    const session = new ExecSession(execUrl(window.location, name, ns, pod, container, [shell]), {
      onOutput: (b) => term.write(b),
      onStatus: (text, ok) => { if (!ok) failure = text },
      onClose: (reason) => {
        if (closing) { setPhase('ended'); setMessage('Session ended.'); return }
        setPhase('ended')
        if (reason === 'error') setMessage('Could not open the terminal. You may lack permission to run commands in this pod (get and create on pods/exec), or the pod is not running.')
        else if (reason === 'exit') setMessage(failure ? t('Session ended. {failure}', { failure }) : t('Session ended.'))
        else setMessage('The connection closed.')
      },
    })
    session.onOpen = () => {
      setPhase('connected')
      session.resize(term.cols, term.rows)
    }
    sessionRef.current = session
    const d1 = term.onData((s) => session.sendInput(s))
    const d2 = term.onResize(({ cols, rows }) => session.resize(cols, rows))
    const ro = typeof ResizeObserver === 'undefined' ? null : new ResizeObserver(() => fit.fit())
    ro?.observe(host)
    cleanup.current = () => {
      closing = true
      ro?.disconnect()
      d1.dispose()
      d2.dispose()
      session.close()
      term.dispose()
    }
  }

  const disconnect = () => {
    stop()
    setPhase('ended')
    setMessage('Session ended.')
  }

  const status = phase === 'connecting' ? t('Connecting…') : phase === 'connected' ? t('Connected') : message

  return (
    <>
      <PageHeader title={pod} context={`${ns} · terminal`} back={{ to: `/clusters/${enc(name)}?tab=resources`, label: name }} />
      <div className="flex flex-col gap-3 px-6 py-5">
        {podQuery.isPending && <Loading />}
        {podQuery.isError && <ErrorBanner error={podQuery.error} onRetry={() => podQuery.refetch()} />}
        {podQuery.data && (
          <div className="flex flex-wrap items-end gap-3">
            <div className="flex flex-col gap-1">
              <label htmlFor="term-container" className="text-xs font-medium text-muted">{t('Container')}</label>
              <Select id="term-container" value={container} disabled={phase === 'connecting' || phase === 'connected'} onChange={(e) => {
                const next = new URLSearchParams(search)
                next.set('container', e.target.value)
                setSearch(next, { replace: true })
              }}>
                {containers.map((c) => <option key={c} value={c}>{c}</option>)}
              </Select>
            </div>
            <div className="flex flex-col gap-1">
              <label htmlFor="term-shell" className="text-xs font-medium text-muted">{t('Shell')}</label>
              <Select id="term-shell" value={shell} disabled={phase === 'connecting' || phase === 'connected'} onChange={(e) => setShell(e.target.value)}>
                <option value="/bin/sh">{t('/bin/sh')}</option>
                <option value="/bin/bash">{t('/bin/bash')}</option>
              </Select>
            </div>
            {phase === 'connecting' || phase === 'connected' ? (
              <Button onClick={disconnect}>{t('Disconnect')}</Button>
            ) : (
              <Button onClick={connect}>{phase === 'ended' ? t('Reconnect') : t('Connect')}</Button>
            )}
            <span role="status" className="pb-2 text-xs text-muted">{status}</span>
          </div>
        )}
        <div ref={hostRef} className="h-[calc(100vh-12rem)] bg-black p-2" />
      </div>
    </>
  )
}
