import { useState } from 'react'
import { Link, useNavigate, useParams } from 'react-router'
import { enc } from '@/lib/api'
import { isAdmin, useCurrentUser } from '@/lib/auth'
import { useObject, useRemove } from '@/lib/resources'
import type { Group } from '@/lib/types'
import { Button, buttonClass } from '@/ui/Button'
import { ConfirmDialog } from '@/ui/ConfirmDialog'
import { ErrorBanner } from '@/ui/ErrorBanner'
import { Loading } from '@/ui/Loading'
import { PageBody, PageHeader } from '@/ui/PageHeader'
import { Properties } from '@/ui/Section'
import { Tag } from '@/ui/Status'
import { useToast } from '@/ui/Toast'

const links = (xs: string[] | undefined, base: string) =>
  xs?.length ? (
    <span className="flex flex-wrap gap-x-3 gap-y-1">
      {xs.map((x) => (
        <Link key={x} to={`${base}/${enc(x)}`} className="font-mono text-accent hover:underline">{x}</Link>
      ))}
    </span>
  ) : (
    'None'
  )

export function GroupDetailPage() {
  const { name = '' } = useParams()
  const me = useCurrentUser()
  const group = useObject<Group>('groups', name)
  const remove = useRemove('groups')
  const [deleting, setDeleting] = useState(false)
  const navigate = useNavigate()
  const toast = useToast()
  if (group.isPending) return <Loading />
  if (group.isError) return <PageBody><ErrorBanner error={group.error} onRetry={() => void group.refetch()} /></PageBody>
  const g = group.data

  return (
    <>
      <PageHeader
        back={{ to: '/groups', label: 'Groups' }}
        title={<span className="font-mono">{g.metadata.name}</span>}
        context={g.spec.displayName}
        actions={
          isAdmin(me) && (
            <>
              <Link to={`/groups/${enc(name)}/edit`} className={buttonClass()}>Edit</Link>
              <Button variant="danger" onClick={() => setDeleting(true)}>Delete</Button>
            </>
          )
        }
      />
      <PageBody>
        <Properties
          items={[
            ['Members', links(g.spec.members, '/users')],
            ['Identity provider groups', g.spec.oidcGroups?.length ? <span className="flex flex-wrap gap-1">{g.spec.oidcGroups.map((x) => <Tag key={x}>{x}</Tag>)}</span> : 'None'],
            ['Permissions', links(g.spec.rolePermissions, '/permissions')],
          ]}
        />
      </PageBody>
      <ConfirmDialog
        open={deleting}
        onOpenChange={setDeleting}
        title={`Delete group ${name}`}
        body="Members lose the permissions they get through this group. The users themselves are kept."
        confirmText={name}
        actionLabel="Delete group"
        onConfirm={async () => {
          await remove.mutateAsync(name)
          toast({ tone: 'ok', text: `Deleted group ${name}` })
          navigate('/groups', { replace: true })
        }}
      />
    </>
  )
}
