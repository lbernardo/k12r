import { Link } from 'react-router'
import { enc } from '@/lib/api'
import { isAdmin, useCurrentUser } from '@/lib/auth'
import { useList } from '@/lib/resources'
import type { Group } from '@/lib/types'
import { buttonClass } from '@/ui/Button'
import { DataTable } from '@/ui/DataTable'
import { EmptyState } from '@/ui/EmptyState'
import { ErrorBanner } from '@/ui/ErrorBanner'
import { Loading } from '@/ui/Loading'
import { PageBody, PageHeader } from '@/ui/PageHeader'
import { Tag } from '@/ui/Status'
import { t } from '@/i18n'

const tags = (xs?: string[]) =>
  xs?.length ? <span className="flex flex-wrap gap-1">{xs.map((x) => <Tag key={x}>{x}</Tag>)}</span> : <span className="text-muted">—</span>

export function GroupsPage() {
  const me = useCurrentUser()
  const groups = useList<Group>('groups')
  return (
    <>
      <PageHeader
        title={t('Groups')}
        context={t('Groups give permissions to many users at once, including users from your identity provider.')}
        actions={isAdmin(me) && <Link to="/groups/new" className={buttonClass('primary')}>{t('Add group')}</Link>}
      />
      <PageBody>
        {groups.isPending && <Loading />}
        {groups.isError && <ErrorBanner error={groups.error} onRetry={() => void groups.refetch()} />}
        {groups.data && (
          <DataTable
            caption={t('Groups')}
            columns={[
              {
                key: 'name',
                header: t('Group'),
                cell: (g) => (
                  <span className="flex flex-col leading-tight">
                    <span className="font-mono">{g.metadata.name}</span>
                    {g.spec.displayName && <span className="text-xs text-muted">{g.spec.displayName}</span>}
                  </span>
                ),
              },
              { key: 'members', header: t('Members'), cell: (g) => g.spec.members?.length ?? 0 },
              { key: 'idp', header: t('Identity provider groups'), cell: (g) => tags(g.spec.oidcGroups) },
              { key: 'perms', header: t('Permissions'), cell: (g) => tags(g.spec.rolePermissions) },
            ]}
            rows={groups.data}
            rowKey={(g) => g.metadata.name}
            rowHref={(g) => `/groups/${enc(g.metadata.name)}`}
            empty={<EmptyState title={t('No groups yet')} body={t('Create a group to give the same permissions to several people.')} />}
          />
        )}
      </PageBody>
    </>
  )
}
