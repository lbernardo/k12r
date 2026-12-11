import { useQuery } from '@tanstack/react-query'
import { useState, type ReactNode } from 'react'
import { Link, useNavigate, useParams, useSearchParams } from 'react-router'
import { api, enc } from '@/lib/api'
import { canRead, isAdmin, useCurrentUser } from '@/lib/auth'
import { useClusters, useObject, useRemove } from '@/lib/resources'
import { formatRelative, formatTimestamp } from '@/lib/time'
import type { ClusterAccess, ClusterObject, List } from '@/lib/types'
import { AccessPath, grantPath } from '@/ui/AccessPath'
import { Button, buttonClass } from '@/ui/Button'
import { CodeBlock } from '@/ui/CodeBlock'
import { ConfirmDialog } from '@/ui/ConfirmDialog'
import { DataTable } from '@/ui/DataTable'
import { EmptyState } from '@/ui/EmptyState'
import { ErrorBanner } from '@/ui/ErrorBanner'
import { Loading } from '@/ui/Loading'
import { PageBody, PageHeader } from '@/ui/PageHeader'
import { Properties, Section } from '@/ui/Section'
import { phaseTone, StatusBadge, Tag } from '@/ui/Status'
import { Tab, TabList, TabPanel, Tabs } from '@/ui/Tabs'
import { useToast } from '@/ui/Toast'
import { ResourcesPanel } from '@/features/resources/ResourcesPanel'
import { AgentInstall } from './AgentInstall'
import { t } from '@/i18n'

export function ClusterDetailPage() {
  const { name = '' } = useParams()
  const me = useCurrentUser()
  const reader = canRead(me)
  const admin = isAdmin(me)
  const clusters = useClusters()
  const obj = useObject<ClusterObject>('clusters', name, reader)
  const [params, setParams] = useSearchParams()
  const tab = params.get('tab') ?? 'overview'
  const [deleting, setDeleting] = useState(false)
  const remove = useRemove('clusters')
  const navigate = useNavigate()
  const toast = useToast()

  const summary = clusters.data?.find((c) => c.name === name)
  if (clusters.isPending || (reader && obj.isPending)) return <Loading />
  if (!summary && !obj.data) {
    return (
      <PageBody>
        {clusters.isError ? (
          <ErrorBanner error={clusters.error} />
        ) : (
          <EmptyState title={t('Cluster not found')} body={t("There is no cluster named {name}, or you can't see it.", { name })} />
        )}
      </PageBody>
    )
  }
  const phase = obj.data?.status?.phase ?? summary?.phase ?? ''
  const status = obj.data?.status
  const sync = status?.rbacSync

  return (
    <>
      <PageHeader
        back={{ to: '/clusters', label: t('Clusters') }}
        title={<span className="font-mono">{name}</span>}
        context={
          <span className="flex items-center gap-3">
            <StatusBadge tone={phaseTone(phase)}>{phase || t('Unknown')}</StatusBadge>
            {(obj.data?.spec.displayName ?? summary?.displayName) && <span>{obj.data?.spec.displayName ?? summary?.displayName}</span>}
          </span>
        }
        actions={
          admin && (
            <>
              <Link to={`/clusters/${enc(name)}/edit`} className={buttonClass()}>
                {t('Edit')}
              </Link>
              <Button variant="danger" onClick={() => setDeleting(true)}>
                {t('Delete')}
              </Button>
            </>
          )
        }
      />
      <PageBody>
        <Tabs value={tab} onValueChange={(v) => setParams(v === 'overview' ? {} : { tab: v }, { replace: true })}>
          <TabList label={t('Cluster sections')}>
            <Tab value="overview">{t('Overview')}</Tab>
            {reader && <Tab value="access">{t('Access')}</Tab>}
            {summary?.accessible && <Tab value="resources">{t('Resources')}</Tab>}
            {admin && <Tab value="agent">{t('Agent')}</Tab>}
          </TabList>
          <TabPanel value="overview">
            <div className="flex flex-col gap-6">
              <Properties
                items={[
                  [t('Description'), obj.data?.spec.description ?? summary?.description],
                  [
                    t('Labels'),
                    Object.keys(summary?.labels ?? obj.data?.metadata.labels ?? {}).length ? (
                      <span className="flex flex-wrap gap-1">
                        {Object.entries(summary?.labels ?? obj.data?.metadata.labels ?? {}).map(([k, v]) => (
                          <Tag key={k}>{`${k}=${v}`}</Tag>
                        ))}
                      </span>
                    ) : undefined,
                  ],
                  [t('Kubernetes'), <span className="font-mono">{status?.kubernetesVersion ?? summary?.kubernetesVersion ?? '—'}</span>],
                  [t('Agent'), <span className="font-mono">{status?.agentVersion ?? summary?.agentVersion ?? '—'}</span>],
                  [
                    t('Last heartbeat'),
                    <time title={formatTimestamp(status?.lastHeartbeat ?? summary?.lastHeartbeat)}>
                      {formatRelative(status?.lastHeartbeat ?? summary?.lastHeartbeat)}
                    </time>,
                  ],
                  ...(sync
                    ? ([
                        [t('RBAC sync'), sync.error ? <span className="text-danger">{sync.error}</span> : `${sync.appliedObjects ?? 0} objects, ${formatRelative(sync.lastSyncTime)}`],
                      ] as [string, ReactNode][])
                    : []),
                ]}
              />
              {summary?.accessible && (
                <Section title={t('Connect with kubectl')} description={t('Download a kubeconfig from your profile, or use the CLI:')}>
                  <CodeBlock copy={`k12r use ${name}`}>{`k12r use ${name}`}</CodeBlock>
                </Section>
              )}
            </div>
          </TabPanel>
          {reader && (
            <TabPanel value="access">
              <ClusterAccessTable cluster={name} />
            </TabPanel>
          )}
          {summary?.accessible && (
            <TabPanel value="resources">
              <ResourcesPanel cluster={name} />
            </TabPanel>
          )}
          {admin && (
            <TabPanel value="agent">
              <AgentInstall cluster={name} />
            </TabPanel>
          )}
        </Tabs>
      </PageBody>
      <ConfirmDialog
        open={deleting}
        onOpenChange={setDeleting}
        title={t('Delete cluster {name}', { name })}
        body={t('Everyone loses access to this cluster through k12r, and its agent can no longer connect. The cluster itself is not changed.')}
        confirmText={name}
        actionLabel={t('Delete cluster')}
        onConfirm={async () => {
          await remove.mutateAsync(name)
          toast({ tone: 'ok', text: t('Deleted cluster {name}', { name }) })
          navigate('/clusters', { replace: true })
        }}
      />
    </>
  )
}

function ClusterAccessTable({ cluster }: { cluster: string }) {
  const access = useQuery({
    queryKey: ['cluster-access', cluster],
    queryFn: ({ signal }) => api.get<List<ClusterAccess>>(`/api/v1/clusters/${enc(cluster)}/access`, signal).then((l) => l.items),
  })
  if (access.isPending) return <Loading />
  if (access.isError) return <ErrorBanner error={access.error} onRetry={() => void access.refetch()} />
  return (
    <DataTable
      caption={t('Who can access {cluster}', { cluster })}
      columns={[
        { key: 'path', header: t('Access'), cell: (a) => <AccessPath segments={grantPath({ ...a, cluster })} /> },
        { key: 'expires', header: t('Expires'), cell: (a) => (a.expiresAt ? formatRelative(a.expiresAt) : t('Never')) },
      ]}
      rows={access.data}
      rowKey={(a) => `${a.user}/${a.rolePermission}/${a.source}`}
      empty={<EmptyState title={t('Nobody has access yet')} body={t('Create a permission that selects this cluster and give it to users or groups.')} />}
    />
  )
}
