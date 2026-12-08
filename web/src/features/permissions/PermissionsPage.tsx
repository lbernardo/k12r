import { Link } from 'react-router'
import { enc } from '@/lib/api'
import { isAdmin, useCurrentUser } from '@/lib/auth'
import { labelTags } from '@/lib/labels'
import { useList } from '@/lib/resources'
import type { RolePermission } from '@/lib/types'
import { buttonClass } from '@/ui/Button'
import { DataTable } from '@/ui/DataTable'
import { EmptyState } from '@/ui/EmptyState'
import { ErrorBanner } from '@/ui/ErrorBanner'
import { Loading } from '@/ui/Loading'
import { PageBody, PageHeader } from '@/ui/PageHeader'
import { Tag } from '@/ui/Status'

export function PermissionsPage() {
  const me = useCurrentUser()
  const perms = useList<RolePermission>('rolepermissions')
  return (
    <>
      <PageHeader
        title="Permissions"
        context="Each permission turns into Kubernetes RBAC in the clusters it selects."
        actions={isAdmin(me) && <Link to="/permissions/new" className={buttonClass('primary')}>New permission</Link>}
      />
      <PageBody>
        {perms.isPending && <Loading />}
        {perms.isError && <ErrorBanner error={perms.error} onRetry={() => void perms.refetch()} />}
        {perms.data && (
          <DataTable
            caption="Permissions"
            columns={[
              {
                key: 'name',
                header: 'Permission',
                cell: (p) => (
                  <span className="flex flex-col leading-tight">
                    <span className="font-mono">{p.metadata.name}</span>
                    {p.spec.description && <span className="text-xs text-muted">{p.spec.description}</span>}
                  </span>
                ),
              },
              {
                key: 'clusters',
                header: 'Clusters',
                cell: (p) => (
                  <span className="flex flex-wrap gap-1">
                    {[...(p.spec.clusters.names ?? []), ...labelTags(p.spec.clusters.selector?.matchLabels)].map((c) => <Tag key={c}>{c}</Tag>)}
                  </span>
                ),
              },
              {
                key: 'ns',
                header: 'Namespaces',
                cell: (p) => (p.spec.namespaces[0] === '*' ? 'All' : <span className="font-mono text-xs">{p.spec.namespaces.join(', ')}</span>),
              },
              {
                key: 'grants',
                header: 'Grants',
                cell: (p) =>
                  p.spec.clusterRoleRef ? (
                    <span className="font-mono text-xs">{p.spec.clusterRoleRef}</span>
                  ) : (
                    `${p.spec.rules?.length ?? 0} ${p.spec.rules?.length === 1 ? 'rule' : 'rules'}`
                  ),
              },
              { key: 'matched', header: 'Matched', cell: (p) => `${p.status?.matchedClusters?.length ?? 0} clusters` },
            ]}
            rows={perms.data}
            rowKey={(p) => p.metadata.name}
            rowHref={(p) => `/permissions/${enc(p.metadata.name)}`}
            empty={
              <EmptyState
                title="No permissions yet"
                body="A permission says what someone can do, in which clusters and namespaces. Give it to users or groups after creating it."
              />
            }
          />
        )}
      </PageBody>
    </>
  )
}
