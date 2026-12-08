import { Link, useSearchParams } from 'react-router'
import { enc } from '@/lib/api'
import { isAdmin, useCurrentUser } from '@/lib/auth'
import { useList } from '@/lib/resources'
import { formatRelative } from '@/lib/time'
import type { Provider, User } from '@/lib/types'
import { buttonClass } from '@/ui/Button'
import { DataTable, type Column } from '@/ui/DataTable'
import { EmptyState } from '@/ui/EmptyState'
import { ErrorBanner } from '@/ui/ErrorBanner'
import { Input } from '@/ui/Field'
import { Loading } from '@/ui/Loading'
import { PageBody, PageHeader } from '@/ui/PageHeader'
import { StatusBadge, Tag } from '@/ui/Status'

export const providerLabel = (p?: Provider) => (p === 'oidc' ? 'Single sign-on' : 'Password')

const columns: Column<User>[] = [
  {
    key: 'name',
    header: 'User',
    cell: (u) => (
      <span className="flex flex-col leading-tight">
        <span className="font-mono">{u.metadata.name}</span>
        {u.spec.displayName && <span className="text-xs text-muted">{u.spec.displayName}</span>}
      </span>
    ),
  },
  { key: 'email', header: 'Email', cell: (u) => u.spec.email },
  { key: 'signin', header: 'Sign-in', cell: (u) => providerLabel(u.spec.authProvider) },
  {
    key: 'roles',
    header: 'Roles',
    cell: (u) => (u.spec.roles?.length ? <span className="flex gap-1">{u.spec.roles.map((r) => <Tag key={r}>{r}</Tag>)}</span> : <span className="text-muted">—</span>),
  },
  {
    key: 'mfa',
    header: 'Two-factor',
    cell: (u) => (u.status?.mfaEnabled ? <StatusBadge tone="ok">On</StatusBadge> : <StatusBadge tone="idle">Off</StatusBadge>),
  },
  {
    key: 'state',
    header: 'Status',
    cell: (u) => (u.spec.disabled ? <StatusBadge tone="idle">Disabled</StatusBadge> : <StatusBadge tone="ok">Active</StatusBadge>),
  },
  { key: 'last', header: 'Last sign-in', cell: (u) => formatRelative(u.status?.lastLogin) },
]

export function UsersPage() {
  const me = useCurrentUser()
  const users = useList<User>('users')
  const [params, setParams] = useSearchParams()
  const q = (params.get('q') ?? '').trim().toLowerCase()
  const rows = (users.data ?? []).filter(
    (u) => !q || [u.metadata.name, u.spec.email, u.spec.displayName ?? ''].some((v) => v.toLowerCase().includes(q)),
  )
  return (
    <>
      <PageHeader
        title="Users"
        context={users.data && `${users.data.length} users · ${users.data.filter((u) => u.spec.disabled).length} disabled`}
        actions={isAdmin(me) && <Link to="/users/new" className={buttonClass('primary')}>Add user</Link>}
      />
      <PageBody>
        <Input
          type="search"
          aria-label="Filter users"
          placeholder="Filter by name or email"
          value={params.get('q') ?? ''}
          onChange={(e) => setParams(e.target.value ? { q: e.target.value } : {}, { replace: true })}
          className="max-w-sm"
        />
        {users.isPending && <Loading />}
        {users.isError && <ErrorBanner error={users.error} onRetry={() => void users.refetch()} />}
        {users.data && (
          <DataTable
            caption="Users"
            columns={columns}
            rows={rows}
            rowKey={(u) => u.metadata.name}
            rowHref={(u) => `/users/${enc(u.metadata.name)}`}
            empty={<EmptyState title={q ? `No users match “${q}”` : 'No users yet'} />}
          />
        )}
      </PageBody>
    </>
  )
}
