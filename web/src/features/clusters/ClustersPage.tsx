import { Link, useSearchParams } from 'react-router'
import { enc } from '@/lib/api'
import { isAdmin, useCurrentUser } from '@/lib/auth'
import { useClusters } from '@/lib/resources'
import { formatRelative, formatTimestamp } from '@/lib/time'
import type { ClusterSummary } from '@/lib/types'
import { buttonClass } from '@/ui/Button'
import { DataTable, type Column } from '@/ui/DataTable'
import { EmptyState } from '@/ui/EmptyState'
import { ErrorBanner } from '@/ui/ErrorBanner'
import { Input } from '@/ui/Field'
import { Loading } from '@/ui/Loading'
import { PageBody, PageHeader } from '@/ui/PageHeader'
import { phaseTone, StatusBadge } from '@/ui/Status'

const columns: Column<ClusterSummary>[] = [
  {
    key: 'name',
    header: 'Name',
    cell: (c) => (
      <span className="flex flex-col leading-tight">
        <span className="font-mono">{c.name}</span>
        {c.displayName && <span className="text-xs text-muted">{c.displayName}</span>}
      </span>
    ),
  },
  { key: 'status', header: 'Status', cell: (c) => <StatusBadge tone={phaseTone(c.phase)}>{c.phase || 'Unknown'}</StatusBadge> },
  { key: 'k8s', header: 'Kubernetes', cell: (c) => <span className="font-mono">{c.kubernetesVersion ?? '—'}</span> },
  { key: 'agent', header: 'Agent', cell: (c) => <span className="font-mono">{c.agentVersion ?? '—'}</span> },
  {
    key: 'heartbeat',
    header: 'Heartbeat',
    cell: (c) => <time title={formatTimestamp(c.lastHeartbeat)}>{formatRelative(c.lastHeartbeat)}</time>,
  },
  {
    key: 'access',
    header: 'Your access',
    cell: (c) => (c.accessible ? <StatusBadge tone="ok">Granted</StatusBadge> : <span className="text-muted">None</span>),
  },
]

export function matchesCluster(c: ClusterSummary, q: string): boolean {
  const needle = q.trim().toLowerCase()
  if (!needle) return true
  const hay = [c.name, c.displayName ?? '', ...Object.entries(c.labels ?? {}).map(([k, v]) => `${k}=${v}`)]
  return hay.some((h) => h.toLowerCase().includes(needle))
}

export function ClustersPage() {
  const me = useCurrentUser()
  const clusters = useClusters()
  const [params, setParams] = useSearchParams()
  const q = params.get('q') ?? ''
  const all = clusters.data ?? []
  const rows = all.filter((c) => matchesCluster(c, q))
  const connected = all.filter((c) => c.phase === 'Connected').length

  return (
    <>
      <PageHeader
        title="Clusters"
        context={clusters.data ? `${all.length} clusters · ${connected} connected` : undefined}
        actions={
          isAdmin(me) && (
            <Link to="/clusters/new" className={buttonClass('primary')}>
              Add cluster
            </Link>
          )
        }
      />
      <PageBody>
        <Input
          type="search"
          aria-label="Filter clusters"
          placeholder="Filter by name or label (env=prod)"
          value={q}
          onChange={(e) => setParams(e.target.value ? { q: e.target.value } : {}, { replace: true })}
          className="max-w-sm"
        />
        {clusters.isPending && <Loading />}
        {clusters.isError && <ErrorBanner error={clusters.error} onRetry={() => void clusters.refetch()} />}
        {clusters.data && (
          <DataTable
            caption="Clusters"
            columns={columns}
            rows={rows}
            rowKey={(c) => c.name}
            rowHref={(c) => `/clusters/${enc(c.name)}`}
            empty={
              q ? (
                <EmptyState title={`No clusters match “${q}”`} body="Try another name, or a label such as env=prod." />
              ) : isAdmin(me) ? (
                <EmptyState
                  title="No clusters yet"
                  body="Add a cluster, then install the agent in it. The agent connects out to k12r, so the cluster needs no inbound access."
                  action={<Link to="/clusters/new" className={buttonClass('primary')}>Add cluster</Link>}
                />
              ) : (
                <EmptyState title="No clusters for you yet" body="You don't have access to any cluster. Ask an administrator for a permission." />
              )
            }
          />
        )}
      </PageBody>
    </>
  )
}
