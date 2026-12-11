import { useMemo } from 'react'
import { Link, useSearchParams } from 'react-router'
import { enc } from '@/lib/api'
import { kinds, kindById } from '@/lib/kinds'
import { useKubeList, useNamespaces, type KubeObject } from '@/lib/kube'
import { buttonClass } from '@/ui/Button'
import { DataTable, type Column } from '@/ui/DataTable'
import { EmptyState } from '@/ui/EmptyState'
import { ErrorBanner } from '@/ui/ErrorBanner'
import { Input, Select } from '@/ui/Field'
import { Loading } from '@/ui/Loading'
import { ObjectDrawer } from './ObjectDrawer'
import { t } from '@/i18n'

const objKey = (o: KubeObject, withNs: boolean) => (withNs ? `${o.metadata.namespace}/${o.metadata.name}` : o.metadata.name)

export function ResourcesPanel({ cluster }: { cluster: string }) {
  const [params, setParams] = useSearchParams()
  const kind = kinds.find((k) => k.id === params.get('kind')) ?? kindById('pods')
  const ns = params.has('ns') ? (params.get('ns') ?? '') : 'default'
  const q = params.get('q') ?? ''
  const obj = params.get('obj') ?? ''
  const allNs = kind.namespaced && ns === ''

  const update = (patch: Record<string, string>) => {
    const next = new URLSearchParams(params)
    for (const [k, v] of Object.entries(patch)) {
      if (k === 'ns' ? v === 'default' : v === '' || (k === 'kind' && v === 'pods')) next.delete(k)
      else next.set(k, v)
    }
    setParams(next, { replace: true })
  }

  const namespaces = useNamespaces(cluster, kind.namespaced)
  const list = useKubeList(cluster, kind, ns)

  const rows = useMemo(() => {
    const needle = q.toLowerCase()
    return (list.data ?? [])
      .filter((o) => o.metadata.name.toLowerCase().includes(needle))
      .sort((a, b) => objKey(a, allNs).localeCompare(objKey(b, allNs)))
  }, [list.data, q, allNs])
  const selected = obj ? (list.data ?? []).find((o) => objKey(o, allNs) === obj) : undefined

  const columns: Column<KubeObject>[] = kind.columns.map((c, i) => ({
    key: c.header,
    header: c.header,
    cell: (o) =>
      i === 0 ? (
        <button type="button" className="font-mono text-accent hover:underline" onClick={() => update({ obj: objKey(o, allNs) })}>
          {c.cell(o)}
        </button>
      ) : (
        c.cell(o)
      ),
  }))
  if (allNs) columns.splice(1, 0, { key: 'namespace', header: t('Namespace'), cell: (o) => o.metadata.namespace ?? '' })
  if (kind.id === 'pods') {
    columns.push({
      key: 'actions',
      header: '',
      className: 'text-right',
      cell: (o) => {
        const base = `/clusters/${enc(cluster)}`
        const at = `${enc(o.metadata.namespace ?? '')}/${enc(o.metadata.name)}`
        return (
          <span className="inline-flex gap-1">
            <Link to={`${base}/logs/${at}`} className={buttonClass('ghost', 'sm')}>
              {t('Logs')}
            </Link>
            <a href={`${base}/terminal/${at}`} target="_blank" rel="noreferrer" className={buttonClass('ghost', 'sm')}>
              {t('Terminal')}
            </a>
          </span>
        )
      },
    })
  }

  return (
    <div className="flex flex-col gap-4">
      <div className="flex flex-wrap items-center gap-2">
        <Select aria-label={t('Kind')} value={kind.id} onChange={(e) => update({ kind: e.target.value, obj: '' })} className="w-44">
          {kinds.map((k) => (
            <option key={k.id} value={k.id}>
              {k.label}
            </option>
          ))}
        </Select>
        {kind.namespaced &&
          (namespaces.isError ? (
            <Input aria-label={t('Namespace')} value={ns} onChange={(e) => update({ ns: e.target.value, obj: '' })} placeholder={t('Namespace')} className="w-44" />
          ) : (
            <Select aria-label={t('Namespace')} value={ns} onChange={(e) => update({ ns: e.target.value, obj: '' })} className="w-52">
              <option value="">{t('All namespaces')}</option>
              {[...new Set([ns, ...(namespaces.data ?? [])])]
                .filter(Boolean)
                .sort()
                .map((n) => (
                  <option key={n} value={n}>
                    {n}
                  </option>
                ))}
            </Select>
          ))}
        <Input aria-label={t('Filter by name')} value={q} onChange={(e) => update({ q: e.target.value })} placeholder={t('Filter by name')} className="w-56" />
      </div>
      {list.isPending ? (
        <Loading />
      ) : list.isError ? (
        <ErrorBanner error={list.error} onRetry={() => void list.refetch()} />
      ) : (
        <DataTable
          caption={kind.label}
          columns={columns}
          rows={rows}
          rowKey={(o) => objKey(o, true)}
          empty={
            <EmptyState
              title={t('No {kind} in {where}', { kind: kind.label, where: kind.namespaced ? (ns || t('any namespace')) : t('this cluster') })}
              body={kind.namespaced ? t('Try another namespace or clear the filter.') : t('Clear the filter to see everything.')}
            />
          }
        />
      )}
      <ObjectDrawer cluster={cluster} kind={kind} object={selected} onClose={() => update({ obj: '' })} />
    </div>
  )
}
