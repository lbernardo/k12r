import { useQueryClient } from '@tanstack/react-query'
import { useId, useState, type FormEvent } from 'react'
import { Link, useNavigate, useParams } from 'react-router'
import { api, ApiError, enc } from '@/lib/api'
import { nameError } from '@/lib/names'
import { passwordProblem } from '@/lib/password'
import { useList, useObject, useSave } from '@/lib/resources'
import type { Provider, Role, RolePermission, User } from '@/lib/types'
import { Button, buttonClass } from '@/ui/Button'
import { ErrorBanner, errorMessage } from '@/ui/ErrorBanner'
import { Checkbox, Field, Input, Select } from '@/ui/Field'
import { Loading } from '@/ui/Loading'
import { PasswordInput } from '@/ui/PasswordInput'
import { PageBody, PageHeader } from '@/ui/PageHeader'
import { TagInput } from '@/ui/TagInput'
import { useToast } from '@/ui/Toast'
import { msg, t } from '@/i18n'

export function UserFormPage() {
  const { name } = useParams()
  const existing = useObject<User>('users', name ?? '', name !== undefined)
  if (name !== undefined && existing.isPending) return <Loading />
  if (existing.isError) return <PageBody><ErrorBanner error={existing.error} /></PageBody>
  return <UserForm key={existing.data?.metadata.resourceVersion ?? 'new'} initial={existing.data} />
}

const roleOptions: { value: Role; label: string; hint: string }[] = [
  { value: 'admin', label: msg('Admin'), hint: msg('Manages users, groups, permissions, clusters and settings.') },
  { value: 'viewer', label: msg('Viewer'), hint: msg('Reads everything in k12r and changes nothing.') },
]

function UserForm({ initial }: { initial?: User }) {
  const id = useId()
  const navigate = useNavigate()
  const toast = useToast()
  const qc = useQueryClient()
  const save = useSave<User>('users')
  const perms = useList<RolePermission>('rolepermissions')
  const [name, setName] = useState(initial?.metadata.name ?? '')
  const [email, setEmail] = useState(initial?.spec.email ?? '')
  const [displayName, setDisplayName] = useState(initial?.spec.displayName ?? '')
  const [provider, setProvider] = useState<Provider>(initial?.spec.authProvider ?? 'local')
  const [roles, setRoles] = useState<Role[]>(initial?.spec.roles ?? [])
  const [permissions, setPermissions] = useState(initial?.spec.rolePermissions ?? [])
  const [password, setPassword] = useState('')
  const [nameErr, setNameErr] = useState<string | null>(null)
  const apiErr = save.error instanceof ApiError ? save.error : null
  const back = initial ? `/users/${enc(initial.metadata.name)}` : '/users'

  const submit = async (e: FormEvent) => {
    e.preventDefault()
    const err = initial ? null : nameError(name)
    setNameErr(err)
    if (err) return
    if (!initial && provider === 'local' && password && passwordProblem(password, [name, (email.split('@')[0] ?? '')])) return
    let saved: User
    try {
      saved = await save.mutateAsync({
        metadata: { name, resourceVersion: initial?.metadata.resourceVersion },
        spec: {
          ...initial?.spec,
          email: email.trim(),
          displayName: displayName.trim() || undefined,
          authProvider: provider,
          roles,
          rolePermissions: permissions,
        },
      })
    } catch {
      return
    }
    const savedName = saved.metadata.name
    if (!initial && provider === 'local' && password) {
      try {
        await api.put(`/api/v1/users/${enc(savedName)}/password`, { password })
      } catch (pwErr) {
        toast({ tone: 'danger', text: t('Added user {savedName}, but the password was not set: {v1}', { savedName, v1: errorMessage(pwErr) }) })
        navigate(`/users/${enc(savedName)}`)
        return
      }
    }
    void qc.invalidateQueries({ queryKey: ['res', 'users'] })
    toast({ tone: 'ok', text: `${initial ? 'Saved' : 'Added'} user ${savedName}` })
    navigate(`/users/${enc(savedName)}`)
  }

  return (
    <>
      <PageHeader back={{ to: back, label: initial ? initial.metadata.name : t('Users') }} title={initial ? t('Edit user') : t('Add user')} />
      <PageBody>
        <form onSubmit={submit} noValidate className="flex max-w-xl flex-col gap-4">
          <Field id={`${id}-name`} label={t('Name')} error={nameErr ?? apiErr?.field('metadata.name')} hint={t('The username. Lowercase letters, digits and hyphens.')}>
            <Input id={`${id}-name`} mono autoFocus={!initial} disabled={!!initial} value={name} onChange={(e) => setName(e.target.value)} />
          </Field>
          <Field id={`${id}-email`} label={t('Email')} error={apiErr?.field('email')}>
            <Input id={`${id}-email`} type="email" required value={email} onChange={(e) => setEmail(e.target.value)} />
          </Field>
          <Field id={`${id}-display`} label={t('Display name')}>
            <Input id={`${id}-display`} value={displayName} onChange={(e) => setDisplayName(e.target.value)} />
          </Field>
          <Field
            id={`${id}-provider`}
            label={t('Sign-in method')}
            hint={provider === 'oidc' ? t('Signs in through your identity provider, matched by email.') : t('Signs in with a password set in k12r.')}
          >
            <Select id={`${id}-provider`} value={provider} disabled={!!initial} onChange={(e) => setProvider(e.target.value as Provider)}>
              <option value="local">{t('Password')}</option>
              <option value="oidc">{t('Single sign-on')}</option>
            </Select>
          </Field>
          <fieldset className="flex flex-col gap-2">
            <legend className="mb-1 text-xs font-medium text-muted">{t('Platform roles')}</legend>
            {roleOptions.map((r) => (
              <Checkbox
                key={r.value}
                label={t(r.label)}
                hint={t(r.hint)}
                checked={roles.includes(r.value)}
                onChange={(e) => setRoles(e.target.checked ? [...roles, r.value] : roles.filter((x) => x !== r.value))}
              />
            ))}
          </fieldset>
          <Field id={`${id}-perms`} label={t('Permissions')} hint={t('Permissions given to this user directly. Groups can give more.')}>
            <TagInput
              id={`${id}-perms`}
              value={permissions}
              onChange={setPermissions}
              suggestions={(perms.data ?? []).map((p) => p.metadata.name)}
              warnUnknown="permission"
              placeholder={t('dev-edit')}
            />
          </Field>
          {!initial && provider === 'local' && (
            <PasswordInput
              id={`${id}-password`}
              label={t('Initial password')}
              optional
              value={password}
              onChange={setPassword}
              avoid={[name, (email.split('@')[0] ?? '')]}
            />
          )}
          {save.isError && !apiErr?.causes.length && <ErrorBanner error={save.error} />}
          <div className="flex gap-2">
            <Button type="submit" variant="primary" disabled={save.isPending}>
              {save.isPending ? t('Saving…') : initial ? t('Save user') : t('Add user')}
            </Button>
            <Link to={back} className={buttonClass('ghost')}>{t('Cancel')}</Link>
          </div>
        </form>
      </PageBody>
    </>
  )
}
