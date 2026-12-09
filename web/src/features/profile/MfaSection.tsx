import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useId, useState, type FormEvent } from 'react'
import { api } from '@/lib/api'
import { meKey } from '@/lib/auth'
import type { AuthProviders, Me, MFAEnrollment, MFAStatus } from '@/lib/types'
import { Button } from '@/ui/Button'
import { Dialog } from '@/ui/Dialog'
import { ErrorBanner } from '@/ui/ErrorBanner'
import { Field, Input } from '@/ui/Field'
import { StatusBadge } from '@/ui/Status'
import { useToast } from '@/ui/Toast'
import { CodeInput } from '@/features/auth/CodeInput'
import { TotpEnrollment } from '@/features/auth/TotpEnrollment'
import { SecurityKeys } from './SecurityKeys'

export const mfaKey = ['me', 'mfa'] as const

export function MfaSection({ me }: { me: Me }) {
  const id = useId()
  const qc = useQueryClient()
  const mfa = useQuery({ queryKey: mfaKey, queryFn: ({ signal }) => api.get<MFAStatus>('/api/v1/me/mfa', signal) })
  const providers = useQuery({
    queryKey: ['auth', 'providers'],
    queryFn: () => api.get<AuthProviders>('/api/v1/auth/providers'),
    staleTime: Infinity,
  })
  const refresh = () => Promise.all([qc.invalidateQueries({ queryKey: meKey }), qc.invalidateQueries({ queryKey: mfaKey })])
  const keys = mfa.data?.securityKeys ?? []
  const totp = mfa.data?.totp ?? false

  return (
    <section aria-labelledby={`${id}-title`} className="flex flex-col gap-4">
      <div className="flex flex-col gap-1">
        <div className="flex items-center gap-3">
          <h2 id={`${id}-title`} className="text-sm font-semibold">Two-factor authentication</h2>
          {me.mfaEnabled ? <StatusBadge tone="ok">On</StatusBadge> : <StatusBadge tone="idle">Off</StatusBadge>}
        </div>
        <p className="text-muted">
          {me.mfaRequired
            ? 'Your account requires a second factor at every sign-in. Keep at least one.'
            : 'Ask for a second factor at every sign-in, after your password.'}
        </p>
      </div>
      {mfa.isError && <ErrorBanner error={mfa.error} onRetry={() => void mfa.refetch()} />}
      {mfa.data && providers.data?.webauthn && (
        <SecurityKeys keys={keys} lastFactor={me.mfaRequired && !totp && keys.length <= 1} onChange={refresh} />
      )}
      {mfa.data && <AuthenticatorApp on={totp} locked={me.mfaRequired && keys.length === 0} onChange={refresh} />}
    </section>
  )
}

// AuthenticatorApp turns TOTP on and off. locked is set when TOTP is the
// only factor of an account that requires one.
function AuthenticatorApp({ on, locked, onChange }: { on: boolean; locked: boolean; onChange: () => Promise<unknown> }) {
  const id = useId()
  const toast = useToast()
  const [code, setCode] = useState('')
  const [disabling, setDisabling] = useState(false)
  const [password, setPassword] = useState('')
  const [disableCode, setDisableCode] = useState('')

  const start = useMutation({ mutationFn: () => api.post<MFAEnrollment>('/api/v1/me/mfa') })
  const confirm = useMutation({
    mutationFn: () => api.post('/api/v1/me/mfa/confirm', { code }),
    onSuccess: async () => {
      start.reset()
      setCode('')
      await onChange()
      toast({ tone: 'ok', text: 'Authenticator app is on' })
    },
  })
  const disable = useMutation({
    mutationFn: () => api.post('/api/v1/me/mfa/disable', { password, code: disableCode }),
    onSuccess: async () => {
      setDisabling(false)
      setPassword('')
      setDisableCode('')
      await onChange()
      toast({ tone: 'ok', text: 'Authenticator app is off' })
    },
  })

  const onConfirm = (e: FormEvent) => {
    e.preventDefault()
    if (code.length === 6) confirm.mutate()
  }
  const onDisable = (e: FormEvent) => {
    e.preventDefault()
    if (password && disableCode.length === 6) disable.mutate()
  }

  return (
    <div className="flex flex-col gap-2">
      <h3 className="font-medium">Authenticator app</h3>
      {on ? (
        <div className="flex flex-col gap-2">
          <p className="text-muted">Signing in can use a code from your authenticator app.</p>
          {locked ? (
            <p className="text-muted">It's your only second factor, so it can't be turned off. Add a security key first.</p>
          ) : (
            <div>
              <Button onClick={() => setDisabling(true)}>Turn off</Button>
            </div>
          )}
        </div>
      ) : start.data ? (
        <form onSubmit={onConfirm} className="flex max-w-sm flex-col gap-3">
          <TotpEnrollment enrollment={start.data} />
          <Field id={`${id}-code`} label="Authentication code">
            <CodeInput id={`${id}-code`} value={code} onChange={setCode} />
          </Field>
          {confirm.isError && <ErrorBanner error={confirm.error} />}
          <div className="flex gap-2">
            <Button type="submit" variant="primary" disabled={confirm.isPending || code.length !== 6}>Confirm and turn on</Button>
            <Button variant="ghost" onClick={() => start.reset()}>Cancel</Button>
          </div>
        </form>
      ) : (
        <div className="flex flex-col gap-2">
          <p className="text-muted">Use a 6-digit code from an app such as 1Password, Google Authenticator or Authy.</p>
          {start.isError && <ErrorBanner error={start.error} />}
          <div>
            <Button variant="primary" disabled={start.isPending} onClick={() => start.mutate()}>Turn on</Button>
          </div>
        </div>
      )}

      <Dialog open={disabling} onOpenChange={setDisabling} title="Turn off the authenticator app" description="Confirm with your password and a current code.">
        <form onSubmit={onDisable} className="flex flex-col gap-3">
          <Field id={`${id}-pw`} label="Password">
            <Input id={`${id}-pw`} type="password" autoComplete="current-password" value={password} onChange={(e) => setPassword(e.target.value)} />
          </Field>
          <Field id={`${id}-dcode`} label="Authentication code">
            <CodeInput id={`${id}-dcode`} value={disableCode} onChange={setDisableCode} />
          </Field>
          {disable.isError && <ErrorBanner error={disable.error} />}
          <div className="flex justify-end gap-2">
            <Button onClick={() => setDisabling(false)}>Cancel</Button>
            <Button type="submit" variant="danger" disabled={disable.isPending || !password || disableCode.length !== 6}>Turn off</Button>
          </div>
        </form>
      </Dialog>
    </div>
  )
}
