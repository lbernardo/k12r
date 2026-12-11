import { useMutation } from '@tanstack/react-query'
import { KeyRound } from 'lucide-react'
import { useId, useState, type FormEvent } from 'react'
import { api, enc } from '@/lib/api'
import { formatRelative, formatTimestamp } from '@/lib/time'
import type { SecurityKey } from '@/lib/types'
import { createCredential, defaultKeyName, webauthnSupported } from '@/lib/webauthn'
import { Button } from '@/ui/Button'
import { Dialog } from '@/ui/Dialog'
import { ErrorBanner } from '@/ui/ErrorBanner'
import { Field, Input } from '@/ui/Field'
import { useToast } from '@/ui/Toast'
import { t } from '@/i18n'

// SecurityKeys lists the user's WebAuthn keys and adds or removes them.
// lastFactor is set when removing the only key would leave an account that
// requires two-factor authentication without one.
export function SecurityKeys({ keys, lastFactor, onChange }: {
  keys: SecurityKey[]
  lastFactor: boolean
  onChange: () => Promise<unknown>
}) {
  const id = useId()
  const toast = useToast()
  const supported = webauthnSupported()
  const [adding, setAdding] = useState(false)
  const [name, setName] = useState('')
  const [removing, setRemoving] = useState<SecurityKey | null>(null)
  const [password, setPassword] = useState('')

  const add = useMutation({
    mutationFn: async () => {
      const options = await api.post<Record<string, unknown>>('/api/v1/me/webauthn')
      const credential = await createCredential(options)
      return api.post<SecurityKey>('/api/v1/me/webauthn/confirm', { name: name.trim(), credential })
    },
    onSuccess: async (key) => {
      setAdding(false)
      await onChange()
      toast({ tone: 'ok', text: t('Added {name}', { name: key.name }) })
    },
  })
  const remove = useMutation({
    mutationFn: (key: SecurityKey) => api.post(`/api/v1/me/webauthn/${enc(key.id)}/remove`, { password }),
    onSuccess: async (_, key) => {
      setRemoving(null)
      setPassword('')
      await onChange()
      toast({ tone: 'ok', text: t('Removed {name}', { name: key.name }) })
    },
  })

  const startAdding = () => {
    add.reset()
    setName(defaultKeyName())
    setAdding(true)
  }
  const onAdd = (e: FormEvent) => {
    e.preventDefault()
    add.mutate()
  }
  const onRemove = (e: FormEvent) => {
    e.preventDefault()
    if (removing && password) remove.mutate(removing)
  }

  return (
    <div className="flex flex-col gap-2">
      <h3 className="font-medium">{t('Security keys')}</h3>
      <p className="text-muted">{t('Sign in with Touch ID, Windows Hello, your phone or a USB security key.')}</p>
      {keys.length > 0 && (
        <ul aria-label={t('Your security keys')} className="divide-y divide-line border border-line bg-surface">
          {keys.map((k) => (
            <li key={k.id} className="flex items-center justify-between gap-3 px-3 py-2">
              <span className="flex min-w-0 items-center gap-2">
                <KeyRound className="size-4 shrink-0 text-muted" aria-hidden />
                <span className="min-w-0">
                  <span className="block truncate">{k.name}</span>
                  <span className="block text-xs text-muted">
                    {t('Added')} <time title={formatTimestamp(k.createdAt)}>{formatRelative(k.createdAt)}</time>
                    {' · '}
                    {k.lastUsedAt ? <>{t('Last used')} <time title={formatTimestamp(k.lastUsedAt)}>{formatRelative(k.lastUsedAt)}</time></> : t('Never used')}
                  </span>
                </span>
              </span>
              <Button
                size="sm"
                aria-label={t('Remove {name}', { name: k.name })}
                disabled={lastFactor}
                title={lastFactor ? t('Your account requires two-factor authentication. Add another key or an authenticator app first.') : undefined}
                onClick={() => {
                  remove.reset()
                  setRemoving(k)
                }}
              >
                {t('Remove')}
              </Button>
            </li>
          ))}
        </ul>
      )}
      {!supported ? (
        <p className="text-muted">{t("This browser can't register security keys.")}</p>
      ) : adding ? (
        <form onSubmit={onAdd} className="flex max-w-sm flex-col gap-3">
          <Field id={`${id}-name`} label={t('Name')} hint={t('So you can tell your keys apart.')}>
            <Input id={`${id}-name`} required maxLength={64} value={name} onChange={(e) => setName(e.target.value)} />
          </Field>
          {add.isError && <ErrorBanner error={add.error} />}
          <div className="flex gap-2">
            <Button type="submit" variant="primary" disabled={add.isPending || !name.trim()}>
              {add.isPending ? t('Waiting for your key…') : t('Register key')}
            </Button>
            <Button variant="ghost" onClick={() => setAdding(false)}>{t('Cancel')}</Button>
          </div>
        </form>
      ) : (
        <div>
          <Button onClick={startAdding}>{t('Add security key')}</Button>
        </div>
      )}

      <Dialog
        open={removing !== null}
        onOpenChange={(open) => !open && setRemoving(null)}
        title={t('Remove {name}', { name: removing?.name ?? t('security key') })}
        description={t("You won't be able to sign in with this key anymore. Confirm with your password.")}
      >
        <form onSubmit={onRemove} className="flex flex-col gap-3">
          <Field id={`${id}-pw`} label={t('Password')}>
            <Input id={`${id}-pw`} type="password" autoComplete="current-password" value={password} onChange={(e) => setPassword(e.target.value)} />
          </Field>
          {remove.isError && <ErrorBanner error={remove.error} />}
          <div className="flex justify-end gap-2">
            <Button onClick={() => setRemoving(null)}>{t('Cancel')}</Button>
            <Button type="submit" variant="danger" disabled={remove.isPending || !password}>{t('Remove')}</Button>
          </div>
        </form>
      </Dialog>
    </div>
  )
}
