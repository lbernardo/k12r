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
import { t } from '@/i18n'

const links = (xs: string[] | undefined, base: string) =>
  xs?.length ? (
    <span className="flex flex-wrap gap-x-3 gap-y-1">
      {xs.map((x) => (
        <Link key={x} to={`${base}/${enc(x)}`} className="font-mono text-accent hover:underline">{x}</Link>
      ))}
    </span>
  ) : (
    t('None')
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
        back={{ to: '/groups', label: t('Groups') }}
        title={<span className="font-mono">{g.metadata.name}</span>}
        context={g.spec.displayName}
        actions={
          isAdmin(me) && (
            <>
              <Link to={`/groups/${enc(name)}/edit`} className={buttonClass()}>{t('Edit')}</Link>
              <Button variant="danger" onClick={() => setDeleting(true)}>{t('Delete')}</Button>
            </>
          )
        }
      />
      <PageBody>
        <Properties
          items={[
            [t('Members'), links(g.spec.members, '/users')],
            [t('Identity provider groups'), g.spec.oidcGroups?.length ? <span className="flex flex-wrap gap-1">{g.spec.oidcGroups.map((x) => <Tag key={x}>{x}</Tag>)}</span> : t('None')],
            [t('Permissions'), links(g.spec.rolePermissions, '/permissions')],
          ]}
        />
      </PageBody>
      <ConfirmDialog
        open={deleting}
        onOpenChange={setDeleting}
        title={t('Delete group {name}', { name })}
        body={t('Members lose the permissions they get through this group. The users themselves are kept.')}
        confirmText={name}
        actionLabel={t('Delete group')}
        onConfirm={async () => {
          await remove.mutateAsync(name)
          toast({ tone: 'ok', text: t('Deleted group {name}', { name }) })
          navigate('/groups', { replace: true })
        }}
      />
    </>
  )
}
