import type { ReactNode } from 'react'
import { Link, useParams } from 'react-router'
import { enc } from '@/lib/api'
import { isAdmin, useCurrentUser } from '@/lib/auth'
import { useObject } from '@/lib/resources'
import { formatRelative, formatTimestamp } from '@/lib/time'
import type { User } from '@/lib/types'
import { AccessPath, grantPath } from '@/ui/AccessPath'
import { buttonClass } from '@/ui/Button'
import { DataTable } from '@/ui/DataTable'
import { EmptyState } from '@/ui/EmptyState'
import { ErrorBanner } from '@/ui/ErrorBanner'
import { Loading } from '@/ui/Loading'
import { PageBody, PageHeader } from '@/ui/PageHeader'
import { Properties, Section } from '@/ui/Section'
import { StatusBadge, Tag } from '@/ui/Status'
import { AccountActions } from './AccountActions'
import { providerLabel } from './UsersPage'

export function UserDetailPage() {
  const { name = '' } = useParams()
  const me = useCurrentUser()
  const user = useObject<User>('users', name)
  if (user.isPending) return <Loading />
  if (user.isError) return <PageBody><ErrorBanner error={user.error} onRetry={() => void user.refetch()} /></PageBody>
  const u = user.data
  const st = u.status ?? {}

  return (
    <>
      <PageHeader
        back={{ to: '/users', label: 'Users' }}
        title={<span className="font-mono">{u.metadata.name}</span>}
        context={
          <span className="flex flex-wrap items-center gap-3">
            <span>{u.spec.displayName ? `${u.spec.displayName} · ${u.spec.email}` : u.spec.email}</span>
            {u.spec.disabled ? <StatusBadge tone="idle">Disabled</StatusBadge> : <StatusBadge tone="ok">Active</StatusBadge>}
          </span>
        }
        actions={isAdmin(me) && <Link to={`/users/${enc(name)}/edit`} className={buttonClass()}>Edit</Link>}
      />
      <PageBody>
        <Properties
          items={[
            ['Sign-in', providerLabel(u.spec.authProvider)],
            ['Two-factor', st.mfaEnabled ? <StatusBadge tone="ok">On</StatusBadge> : <StatusBadge tone="idle">Off</StatusBadge>],
            ['Roles', u.spec.roles?.length ? <span className="flex gap-1">{u.spec.roles.map((r) => <Tag key={r}>{r}</Tag>)}</span> : 'None'],
            [
              'Groups',
              st.groups?.length ? (
                <span className="flex flex-wrap gap-2">
                  {st.groups.map((g) => (
                    <Link key={g} to={`/groups/${enc(g)}`} className="font-mono text-accent hover:underline">{g}</Link>
                  ))}
                </span>
              ) : 'None',
            ],
            ...(st.idpGroups?.length ? ([['Identity provider groups', <span className="flex flex-wrap gap-1">{st.idpGroups.map((g) => <Tag key={g}>{g}</Tag>)}</span>]] as [string, ReactNode][]) : []),
            ['Last sign-in', <time title={formatTimestamp(st.lastLogin)}>{formatRelative(st.lastLogin)}</time>],
          ]}
        />
        <Section title="Effective permissions" description="Everything this user can do in the clusters, and where it comes from.">
          <DataTable
            caption="Effective permissions"
            columns={[
              { key: 'path', header: 'Access', cell: (p) => <AccessPath segments={grantPath(p)} /> },
              { key: 'expires', header: 'Expires', cell: (p) => (p.expiresAt ? formatRelative(p.expiresAt) : 'Never') },
            ]}
            rows={st.effectivePermissions ?? []}
            rowKey={(p) => `${p.cluster}/${p.rolePermission}/${p.source}`}
            empty={<EmptyState title="No access to any cluster" body="Give this user a permission, or add them to a group that has one." />}
          />
        </Section>
        {isAdmin(me) && <AccountActions user={u} self={me.username === u.metadata.name} />}
      </PageBody>
    </>
  )
}
