import { useInfiniteQuery } from '@tanstack/react-query'
import { useSearchParams } from 'react-router'
import { api } from '@/lib/api'
import { canRead, useCurrentUser } from '@/lib/auth'
import { formatTimestamp } from '@/lib/time'
import type { AuditPage as Page } from '@/lib/types'
import { Button } from '@/ui/Button'
import { DataTable } from '@/ui/DataTable'
import { EmptyState } from '@/ui/EmptyState'
import { ErrorBanner } from '@/ui/ErrorBanner'
import { Loading } from '@/ui/Loading'
import { PageBody, PageHeader } from '@/ui/PageHeader'
import { httpTone, StatusBadge } from '@/ui/Status'
import { AuditEventDrawer, requestLine } from './AuditEventDrawer'
import { AuditFilters } from './AuditFilters'
import { auditQuery, readFilters, writeFilters } from './filters'
import { t } from '@/i18n'

export function AuditPage() {
  const me = useCurrentUser()
  const reader = canRead(me)
  const [params, setParams] = useSearchParams()
  const filters = readFilters(params)
  const eventId = params.get('event')

  const events = useInfiniteQuery({
    queryKey: ['audit', 'list', filters],
    queryFn: ({ pageParam, signal }) => api.get<Page>(auditQuery(filters, pageParam), signal),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (last) => last.next || undefined,
  })
  const rows = events.data?.pages.flatMap((p) => p.items) ?? []
  const withEvent = (id?: number) => writeFilters(filters, id === undefined ? null : String(id))

  return (
    <>
      <PageHeader
        title={t('Audit log')}
        context={reader ? t('Every sign-in, kubectl request and change made through k12r.') : t('Your sign-ins and kubectl requests.')}
      />
      <PageBody>
        <AuditFilters key={writeFilters(filters).toString()} value={filters} onApply={(f) => setParams(writeFilters(f))} showUser={reader} />
        {events.isPending && <Loading />}
        {events.isError && <ErrorBanner error={events.error} onRetry={() => void events.refetch()} />}
        {events.data && (
          <DataTable
            caption={t('Audit events')}
            columns={[
              { key: 'time', header: t('Time'), cell: (e) => <span className="font-mono text-xs whitespace-nowrap">{formatTimestamp(e.time)}</span> },
              { key: 'user', header: t('User'), cell: (e) => <span className="font-mono">{e.username || '—'}</span> },
              { key: 'type', header: t('Event'), cell: (e) => <span className="font-mono text-xs">{e.type}</span> },
              { key: 'cluster', header: t('Cluster'), cell: (e) => <span className="font-mono">{e.cluster ?? '—'}</span> },
              { key: 'request', header: t('Request'), cell: (e) => <span className="font-mono text-xs">{requestLine(e) || '—'}</span> },
              { key: 'status', header: t('Status'), cell: (e) => <StatusBadge tone={httpTone(e.statusCode)}>{e.statusCode}</StatusBadge> },
              { key: 'latency', header: t('Latency'), cell: (e) => `${e.latencyMs} ms`, className: 'text-right' },
            ]}
            rows={rows}
            rowKey={(e) => String(e.id)}
            rowHref={(e) => `?${withEvent(e.id)}`}
            empty={<EmptyState title={t('No events match these filters')} body={t('Widen the time range or clear some filters.')} />}
          />
        )}
        {events.hasNextPage && (
          <div>
            <Button onClick={() => void events.fetchNextPage()} disabled={events.isFetchingNextPage}>
              {events.isFetchingNextPage ? t('Loading…') : t('Load older events')}
            </Button>
          </div>
        )}
      </PageBody>
      <AuditEventDrawer id={eventId} onClose={() => setParams(withEvent(), { replace: true })} />
    </>
  )
}
