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
import { t } from '@/i18n'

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
    : mine.length === 1 ? t('You can reach 1 cluster.') : t('You can reach {n} clusters.', { n: mine.length })

  return (
    <>
      <PageHeader title={t('Hello, {v1}', { v1: me.displayName || me.username })} context={clusters.data ? context : undefined} />
      <PageBody>
        {toReview.data && toReview.data.length > 0 && (
          <Section
            title={t('Waiting for your review')}
            description={t('Requests for the permissions you approve.')}
            actions={<Link to="/access?tab=review" className="text-sm font-medium text-accent hover:underline">{t('Open all')}</Link>}
          >
            <DataTable
              caption={t('Requests waiting for your review')}
              columns={[
                { key: 'user', header: t('Requested by'), cell: (r) => <span className="font-mono">{r.user}</span> },
                { key: 'permission', header: t('Permission'), cell: (r) => <span className="font-mono">{r.rolePermission}</span> },
                { key: 'duration', header: t('For'), cell: (r) => prettyDuration(r.duration) },
                { key: 'reason', header: t('Reason'), cell: (r) => <span className="block max-w-xs truncate" title={r.reason}>{r.reason}</span> },
                { key: 'asked', header: t('Requested'), cell: (r) => formatRelative(r.createdAt) },
              ]}
              rows={toReview.data.slice(0, 5)}
              rowKey={(r) => r.name}
              rowHref={(r) => `/access/${enc(r.name)}`}
            />
          </Section>
        )}
        <Section title={t('Your clusters')} description={t('Clusters you can reach with kubectl right now.')} actions={<KubeconfigButton clusters={all} />}>
          {clusters.isPending && <Loading />}
          {clusters.isError && <ErrorBanner error={clusters.error} onRetry={() => void clusters.refetch()} />}
          {clusters.data && (
            <DataTable
              caption={t('Your clusters')}
              columns={[
                { key: 'name', header: t('Name'), cell: (c) => <span className="font-mono">{c.name}</span> },
                { key: 'status', header: t('Status'), cell: (c) => <StatusBadge tone={phaseTone(c.phase)}>{c.phase || t('Unknown')}</StatusBadge> },
                { key: 'use', header: t('Use it'), cell: (c) => <code className="font-mono text-xs text-muted">k12r use {c.name}</code> },
              ]}
              rows={mine}
              rowKey={(c) => c.name}
              rowHref={(c) => `/clusters/${enc(c.name)}`}
              empty={
                <EmptyState
                  title={t('No clusters for you yet')}
                  body={t('Request temporary access to a permission, or ask an administrator to give you one.')}
                  action={<Link to="/access/new" className={buttonClass('secondary')}>{t('Request access')}</Link>}
                />
              }
            />
          )}
        </Section>
        <Section title={t('Connect from a terminal')} description={t('Sign in once with the CLI; it renews your certificate when needed.')}>
          <CodeBlock copy={`k12r login --server ${window.location.origin}`}>
            {`k12r login --server ${window.location.origin}\nk12r clusters\nk12r use <cluster>`}
          </CodeBlock>
        </Section>
        <Section
          title={reader ? t('Recent activity') : t('Your recent activity')}
          actions={<Link to="/audit" className="text-sm font-medium text-accent hover:underline">{t('Open the audit log')}</Link>}
        >
          {recent.isPending && <Loading />}
          {recent.isError && <ErrorBanner error={recent.error} />}
          {recent.data && (
            <DataTable
              caption={t('Recent activity')}
              columns={[
                { key: 'when', header: t('When'), cell: (e) => formatRelative(e.time) },
                { key: 'who', header: t('User'), cell: (e) => <span className="font-mono">{e.username}</span> },
                { key: 'what', header: t('Event'), cell: (e) => <span className="font-mono">{e.type}</span> },
                {
                  key: 'request',
                  header: t('Request'),
                  cell: (e) => <span className="font-mono text-xs">{[e.cluster, e.verb, e.resource, e.namespace, e.name].filter(Boolean).join(' ')}</span>,
                },
                { key: 'status', header: t('Status'), cell: (e) => <StatusBadge tone={httpTone(e.statusCode)}>{e.statusCode}</StatusBadge> },
              ]}
              rows={recent.data.items}
              rowKey={(e) => String(e.id)}
              rowHref={(e) => `/audit?event=${e.id}`}
              empty={<EmptyState title={t('Nothing recorded yet')} />}
            />
          )}
        </Section>
      </PageBody>
    </>
  )
}
