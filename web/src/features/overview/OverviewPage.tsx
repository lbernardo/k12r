import { useQuery } from '@tanstack/react-query'
import { Link } from 'react-router'
import { api, enc } from '@/lib/api'
import { useAccessRequests } from '@/lib/accessrequests'
import { canRead, useCurrentUser } from '@/lib/auth'
import { prettyDuration } from '@/lib/duration'
import { useClusters, useList } from '@/lib/resources'
import { formatRelative } from '@/lib/time'
import type { AuditPage, Group, RolePermission, User } from '@/lib/types'
import { buttonClass } from '@/ui/Button'
import { DataTable } from '@/ui/DataTable'
import { CodeBlock } from '@/ui/CodeBlock'
import { EmptyState } from '@/ui/EmptyState'
import { ErrorBanner } from '@/ui/ErrorBanner'
import { Loading } from '@/ui/Loading'
import { PageBody, PageHeader } from '@/ui/PageHeader'
import { Section } from '@/ui/Section'
import { httpTone, phaseTone, StatusBadge } from '@/ui/Status'
import { KubeconfigButton } from '@/features/kubeconfig/KubeconfigButton'

export function OverviewPage() {
  const me = useCurrentUser()
  const reader = canRead(me)
  const clusters = useClusters()
  const users = useList<User>('users', reader)
  const groups = useList<Group>('groups', reader)
  const perms = useList<RolePermission>('rolepermissions', reader)
  const recent = useQuery({
    queryKey: ['audit', 'recent'],
    queryFn: ({ signal }) => api.get<AuditPage>('/api/v1/audit?limit=8', signal),
  })

  const toReview = useAccessRequests('review', { state: 'Pending', refetchInterval: 30_000 })

  const all = clusters.data ?? []
  const mine = all.filter((c) => c.accessible)
  const connected = all.filter((c) => c.phase === 'Connected').length
  const context = reader
    ? [
        `${all.length} clusters`,
        `${connected} connected`,
        users.data && `${users.data.length} users`,
        groups.data && `${groups.data.length} groups`,
        perms.data && `${perms.data.length} permissions`,
      ]
        .filter(Boolean)
        .join(' · ')
    : `You can reach ${mine.length} ${mine.length === 1 ? 'cluster' : 'clusters'}.`

  return (
    <>
      <PageHeader title={`Hello, ${me.displayName || me.username}`} context={clusters.data ? context : undefined} />
      <PageBody>
        {toReview.data && toReview.data.length > 0 && (
          <Section
            title="Waiting for your review"
            description="Requests for the permissions you approve."
            actions={<Link to="/access?tab=review" className="text-sm font-medium text-accent hover:underline">Open all</Link>}
          >
            <DataTable
              caption="Requests waiting for your review"
              columns={[
                { key: 'user', header: 'Requested by', cell: (r) => <span className="font-mono">{r.user}</span> },
                { key: 'permission', header: 'Permission', cell: (r) => <span className="font-mono">{r.rolePermission}</span> },
                { key: 'duration', header: 'For', cell: (r) => prettyDuration(r.duration) },
                { key: 'reason', header: 'Reason', cell: (r) => <span className="block max-w-xs truncate" title={r.reason}>{r.reason}</span> },
                { key: 'asked', header: 'Requested', cell: (r) => formatRelative(r.createdAt) },
              ]}
              rows={toReview.data.slice(0, 5)}
              rowKey={(r) => r.name}
              rowHref={(r) => `/access/${enc(r.name)}`}
            />
          </Section>
        )}
        <Section title="Your clusters" description="Clusters you can reach with kubectl right now." actions={<KubeconfigButton clusters={all} />}>
          {clusters.isPending && <Loading />}
          {clusters.isError && <ErrorBanner error={clusters.error} onRetry={() => void clusters.refetch()} />}
          {clusters.data && (
            <DataTable
              caption="Your clusters"
              columns={[
                { key: 'name', header: 'Name', cell: (c) => <span className="font-mono">{c.name}</span> },
                { key: 'status', header: 'Status', cell: (c) => <StatusBadge tone={phaseTone(c.phase)}>{c.phase || 'Unknown'}</StatusBadge> },
                { key: 'use', header: 'Use it', cell: (c) => <code className="font-mono text-xs text-muted">k12r use {c.name}</code> },
              ]}
              rows={mine}
              rowKey={(c) => c.name}
              rowHref={(c) => `/clusters/${enc(c.name)}`}
              empty={
                <EmptyState
                  title="No clusters for you yet"
                  body="Request temporary access to a permission, or ask an administrator to give you one."
                  action={<Link to="/access/new" className={buttonClass('secondary')}>Request access</Link>}
                />
              }
            />
          )}
        </Section>
        <Section title="Connect from a terminal" description="Sign in once with the CLI; it renews your certificate when needed.">
          <CodeBlock copy={`k12r login --server ${window.location.origin}`}>
            {`k12r login --server ${window.location.origin}\nk12r clusters\nk12r use <cluster>`}
          </CodeBlock>
        </Section>
        <Section
          title={reader ? 'Recent activity' : 'Your recent activity'}
          actions={<Link to="/audit" className="text-sm font-medium text-accent hover:underline">Open the audit log</Link>}
        >
          {recent.isPending && <Loading />}
          {recent.isError && <ErrorBanner error={recent.error} />}
          {recent.data && (
            <DataTable
              caption="Recent activity"
              columns={[
                { key: 'when', header: 'When', cell: (e) => formatRelative(e.time) },
                { key: 'who', header: 'User', cell: (e) => <span className="font-mono">{e.username}</span> },
                { key: 'what', header: 'Event', cell: (e) => <span className="font-mono">{e.type}</span> },
                {
                  key: 'request',
                  header: 'Request',
                  cell: (e) => <span className="font-mono text-xs">{[e.cluster, e.verb, e.resource, e.namespace, e.name].filter(Boolean).join(' ')}</span>,
                },
                { key: 'status', header: 'Status', cell: (e) => <StatusBadge tone={httpTone(e.statusCode)}>{e.statusCode}</StatusBadge> },
              ]}
              rows={recent.data.items}
              rowKey={(e) => String(e.id)}
              rowHref={(e) => `/audit?event=${e.id}`}
              empty={<EmptyState title="Nothing recorded yet" />}
            />
          )}
        </Section>
      </PageBody>
    </>
  )
}
