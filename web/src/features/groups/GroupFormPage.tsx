import { useId, useState, type FormEvent } from 'react'
import { Link, useNavigate, useParams } from 'react-router'
import { ApiError, enc } from '@/lib/api'
import { nameError } from '@/lib/names'
import { useList, useObject, useSave } from '@/lib/resources'
import type { Group, RolePermission, User } from '@/lib/types'
import { Button, buttonClass } from '@/ui/Button'
import { ErrorBanner } from '@/ui/ErrorBanner'
import { Field, Input } from '@/ui/Field'
import { Loading } from '@/ui/Loading'
import { PageBody, PageHeader } from '@/ui/PageHeader'
import { TagInput } from '@/ui/TagInput'
import { useToast } from '@/ui/Toast'
import { t } from '@/i18n'

export function GroupFormPage() {
  const { name } = useParams()
  const existing = useObject<Group>('groups', name ?? '', name !== undefined)
  if (name !== undefined && existing.isPending) return <Loading />
  if (existing.isError) return <PageBody><ErrorBanner error={existing.error} /></PageBody>
  return <GroupForm key={existing.data?.metadata.resourceVersion ?? 'new'} initial={existing.data} />
}

const orUndefined = (xs: string[]) => (xs.length ? xs : undefined)

function GroupForm({ initial }: { initial?: Group }) {
  const id = useId()
  const navigate = useNavigate()
  const toast = useToast()
  const save = useSave<Group>('groups')
  const users = useList<User>('users')
  const perms = useList<RolePermission>('rolepermissions')
  const [name, setName] = useState(initial?.metadata.name ?? '')
  const [displayName, setDisplayName] = useState(initial?.spec.displayName ?? '')
  const [members, setMembers] = useState(initial?.spec.members ?? [])
  const [oidcGroups, setOidcGroups] = useState(initial?.spec.oidcGroups ?? [])
  const [permissions, setPermissions] = useState(initial?.spec.rolePermissions ?? [])
  const [nameErr, setNameErr] = useState<string | null>(null)
  const apiErr = save.error instanceof ApiError ? save.error : null
  const back = initial ? `/groups/${enc(initial.metadata.name)}` : '/groups'

  const submit = (e: FormEvent) => {
    e.preventDefault()
    const err = initial ? null : nameError(name)
    setNameErr(err)
    if (err) return
    save
      .mutateAsync({
        metadata: { name, resourceVersion: initial?.metadata.resourceVersion },
        spec: {
          displayName: displayName.trim() || undefined,
          members: orUndefined(members),
          oidcGroups: orUndefined(oidcGroups),
          rolePermissions: orUndefined(permissions),
        },
      })
      .then((saved) => {
        toast({ tone: 'ok', text: `${initial ? 'Saved' : 'Added'} group ${saved.metadata.name}` })
        navigate(`/groups/${enc(saved.metadata.name)}`)
      }, () => undefined)
  }

  return (
    <>
      <PageHeader back={{ to: back, label: initial ? initial.metadata.name : t('Groups') }} title={initial ? t('Edit group') : t('Add group')} />
      <PageBody>
        <form onSubmit={submit} noValidate className="flex max-w-xl flex-col gap-4">
          <Field id={`${id}-name`} label={t('Name')} error={nameErr ?? apiErr?.field('metadata.name')}>
            <Input id={`${id}-name`} mono autoFocus={!initial} disabled={!!initial} value={name} onChange={(e) => setName(e.target.value)} />
          </Field>
          <Field id={`${id}-display`} label={t('Display name')}>
            <Input id={`${id}-display`} value={displayName} onChange={(e) => setDisplayName(e.target.value)} />
          </Field>
          <Field id={`${id}-members`} label={t('Members')} hint={t('k12r usernames.')}>
            <TagInput id={`${id}-members`} value={members} onChange={setMembers} suggestions={(users.data ?? []).map((u) => u.metadata.name)} warnUnknown="user" />
          </Field>
          <Field id={`${id}-idp`} label={t('Identity provider groups')} hint={t('Users signing in with single sign-on join this group when their identity provider puts them in one of these groups.')}>
            <TagInput id={`${id}-idp`} value={oidcGroups} onChange={setOidcGroups} suggestions={[...new Set((users.data ?? []).flatMap((u) => u.status?.idpGroups ?? []))].sort()} placeholder={t('acme:eng')} />
          </Field>
          <Field id={`${id}-perms`} label={t('Permissions')}>
            <TagInput id={`${id}-perms`} value={permissions} onChange={setPermissions} suggestions={(perms.data ?? []).map((p) => p.metadata.name)} warnUnknown="permission" />
          </Field>
          {save.isError && !apiErr?.causes.length && <ErrorBanner error={save.error} />}
          <div className="flex gap-2">
            <Button type="submit" variant="primary" disabled={save.isPending}>
              {save.isPending ? t('Saving…') : initial ? t('Save group') : t('Add group')}
            </Button>
            <Link to={back} className={buttonClass('ghost')}>{t('Cancel')}</Link>
          </div>
        </form>
      </PageBody>
    </>
  )
}
