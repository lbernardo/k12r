import { useQuery } from '@tanstack/react-query'
import { api, enc } from '@/lib/api'
import { formatTimestamp } from '@/lib/time'
import type { AuditEvent } from '@/lib/types'
import { CodeBlock } from '@/ui/CodeBlock'
import { Drawer } from '@/ui/Drawer'
import { ErrorBanner } from '@/ui/ErrorBanner'
import { Loading } from '@/ui/Loading'
import { Properties, Section } from '@/ui/Section'
import { httpTone, StatusBadge, Tag } from '@/ui/Status'

export function requestLine(e: AuditEvent): string {
  const resource = e.subresource ? `${e.resource}/${e.subresource}` : e.resource
  return [e.verb, resource, e.namespace && `-n ${e.namespace}`, e.name].filter(Boolean).join(' ')
}

export function AuditEventDrawer({ id, onClose }: { id: string | null; onClose: () => void }) {
  const ev = useQuery({
    queryKey: ['audit', 'event', id],
    queryFn: ({ signal }) => api.get<AuditEvent>(`/api/v1/audit/${enc(id!)}`, signal),
    enabled: !!id,
  })
  const e = ev.data
  const mono = (v?: string) => (v ? <span className="font-mono">{v}</span> : undefined)
  return (
    <Drawer open={!!id} onOpenChange={(open) => !open && onClose()} title={e ? <span className="font-mono">{e.type}</span> : 'Audit event'}>
      {ev.isPending && <Loading />}
      {ev.isError && <ErrorBanner error={ev.error} />}
      {e && (
        <div className="flex flex-col gap-5">
          <Properties
            items={[
              ['Time', formatTimestamp(e.time)],
              ['User', mono(e.username)],
              ['Groups', e.groups.length ? <span className="flex flex-wrap gap-1">{e.groups.map((g) => <Tag key={g}>{g}</Tag>)}</span> : undefined],
              ['Cluster', mono(e.cluster)],
              ['Request', mono(requestLine(e))],
              ['Status', <StatusBadge tone={httpTone(e.statusCode)}>{e.statusCode}</StatusBadge>],
              ['Latency', `${e.latencyMs} ms`],
              ['Source IP', mono(e.sourceIP)],
              ['User agent', e.userAgent],
              ['Request ID', mono(e.requestID)],
            ]}
          />
          <Section title="Details">
            <CodeBlock copy={JSON.stringify(e.details, null, 2)}>{JSON.stringify(e.details, null, 2)}</CodeBlock>
          </Section>
        </div>
      )}
    </Drawer>
  )
}
