import { useQuery } from '@tanstack/react-query'
import { useEffect, useMemo, useRef, useState } from 'react'
import { useParams, useSearchParams } from 'react-router'
import { api, enc } from '@/lib/api'
import { downloadText } from '@/lib/download'
import { kubePath, type KubeObject } from '@/lib/kube'
import { appendLines, streamLog } from '@/lib/logstream'
import { Button } from '@/ui/Button'
import { ErrorBanner } from '@/ui/ErrorBanner'
import { Checkbox, Select } from '@/ui/Field'
import { Loading } from '@/ui/Loading'
import { PageHeader } from '@/ui/PageHeader'
import { t } from '@/i18n'

const MAX_LINES = 5000

export function LogsPage() {
  const { name = '', ns = '', pod = '' } = useParams()
  const [search, setSearch] = useSearchParams()
  const previous = search.get('previous') === '1'
  const podQuery = useQuery({
    queryKey: ['kube', name, 'pod', ns, pod],
    queryFn: ({ signal }) => api.get<KubeObject>(kubePath(name, `/api/v1/namespaces/${enc(ns)}/pods/${enc(pod)}`), signal),
    retry: false,
  })
  const containers = useMemo(() => {
    const spec = (podQuery.data?.spec ?? {}) as { containers?: { name: string }[]; initContainers?: { name: string }[] }
    return [...(spec.containers ?? []), ...(spec.initContainers ?? [])].map((c) => c.name)
  }, [podQuery.data])
  const container = search.get('container') ?? containers[0] ?? ''

  const [lines, setLines] = useState<string[]>([])
  const [paused, setPaused] = useState(false)
  const [follow, setFollow] = useState(true)
  const [ended, setEnded] = useState(false)
  const [error, setError] = useState<unknown>(null)
  const [attempt, setAttempt] = useState(0)
  const pausedRef = useRef(paused)
  pausedRef.current = paused
  const outRef = useRef<HTMLPreElement>(null)

  useEffect(() => {
    if (!container) return
    const ctl = new AbortController()
    let buf: string[] = []
    let carry = ''
    setLines([])
    setEnded(false)
    setError(null)
    const url =
      kubePath(name, `/api/v1/namespaces/${enc(ns)}/pods/${enc(pod)}/log`) +
      `?follow=true&tailLines=500&container=${enc(container)}&previous=${previous}`
    streamLog(url, {
      signal: ctl.signal,
      onText: (chunk) => {
        if (pausedRef.current) return
        const r = appendLines(buf, chunk, carry, MAX_LINES)
        buf = r.lines
        carry = r.carry
        setLines(buf)
      },
    }).then(
      () => !ctl.signal.aborted && setEnded(true),
      (e) => !ctl.signal.aborted && setError(e),
    )
    return () => ctl.abort()
  }, [name, ns, pod, container, previous, attempt])

  useEffect(() => {
    const el = outRef.current
    if (follow && el) el.scrollTop = el.scrollHeight
  }, [lines, follow])

  const update = (k: string, v: string | null) => {
    const next = new URLSearchParams(search)
    if (v === null) next.delete(k)
    else next.set(k, v)
    setSearch(next, { replace: true })
  }

  return (
    <>
      <PageHeader title={pod} context={`${ns} · logs`} back={{ to: `/clusters/${enc(name)}?tab=resources`, label: name }} />
      <div className="flex flex-col gap-3 px-6 py-5">
        {podQuery.isPending && <Loading />}
        {podQuery.isError && <ErrorBanner error={podQuery.error} onRetry={() => podQuery.refetch()} />}
        {podQuery.data && (
          <div className="flex flex-wrap items-end gap-3">
            <div className="flex flex-col gap-1">
              <label htmlFor="log-container" className="text-xs font-medium text-muted">{t('Container')}</label>
              <Select id="log-container" value={container} onChange={(e) => update('container', e.target.value)}>
                {containers.map((c) => <option key={c} value={c}>{c}</option>)}
              </Select>
            </div>
            <Checkbox label={t('Previous container')} checked={previous} onChange={(e) => update('previous', e.target.checked ? '1' : null)} />
            <Checkbox label={t('Follow')} checked={follow} onChange={(e) => setFollow(e.target.checked)} />
            <Button onClick={() => setPaused((p) => !p)}>{paused ? t('Resume') : t('Pause')}</Button>
            <Button onClick={() => downloadText(`${pod}-${container}.log`, lines.join('\n') + '\n')}>{t('Download')}</Button>
          </div>
        )}
        {paused && <p className="text-xs text-muted">{t('Paused: new lines are skipped')}</p>}
        {error != null && <ErrorBanner error={error} onRetry={() => setAttempt((n) => n + 1)} />}
        <pre
          ref={outRef}
          aria-label={t('Log output')}
          onScroll={(e) => {
            const el = e.currentTarget
            if (el.scrollHeight - el.scrollTop - el.clientHeight > 24) setFollow(false)
          }}
          className="h-[calc(100vh-14rem)] overflow-auto rounded border border-line bg-surface p-3 font-mono text-xs"
        >
          {lines.join('\n')}
        </pre>
        {ended && <p className="text-xs text-muted">{t('Stream ended')}</p>}
      </div>
    </>
  )
}
