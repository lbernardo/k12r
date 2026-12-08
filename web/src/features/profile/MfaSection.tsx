import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useId, useState, type FormEvent } from 'react'
import { api } from '@/lib/api'
import { meKey } from '@/lib/auth'
import type { Me, MFAEnrollment } from '@/lib/types'
import { Button } from '@/ui/Button'
import { Dialog } from '@/ui/Dialog'
import { ErrorBanner } from '@/ui/ErrorBanner'
import { Field, Input } from '@/ui/Field'
import { StatusBadge } from '@/ui/Status'
import { useToast } from '@/ui/Toast'
import { CodeInput } from '@/features/auth/CodeInput'
import { TotpEnrollment } from '@/features/auth/TotpEnrollment'

export function MfaSection({ me }: { me: Me }) {
  const id = useId()
  const qc = useQueryClient()
  const toast = useToast()
  const [code, setCode] = useState('')
  const [disabling, setDisabling] = useState(false)
  const [password, setPassword] = useState('')
  const [disableCode, setDisableCode] = useState('')
  const refresh = () => qc.invalidateQueries({ queryKey: meKey })

  const start = useMutation({ mutationFn: () => api.post<MFAEnrollment>('/api/v1/me/mfa') })
  const confirm = useMutation({
    mutationFn: () => api.post('/api/v1/me/mfa/confirm', { code }),
    onSuccess: async () => {
      start.reset()
      setCode('')
      await refresh()
      toast({ tone: 'ok', text: 'Two-factor authentication is on' })
    },
  })
  const disable = useMutation({
    mutationFn: () => api.post('/api/v1/me/mfa/disable', { password, code: disableCode }),
    onSuccess: async () => {
      setDisabling(false)
      setPassword('')
      setDisableCode('')
      await refresh()
      toast({ tone: 'ok', text: 'Two-factor authentication is off' })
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
    <section aria-labelledby={`${id}-title`} className="flex flex-col gap-3">
      <div className="flex items-center gap-3">
        <h2 id={`${id}-title`} className="text-sm font-semibold">Two-factor authentication</h2>
        {me.mfaEnabled ? <StatusBadge tone="ok">On</StatusBadge> : <StatusBadge tone="idle">Off</StatusBadge>}
      </div>
      {me.mfaEnabled ? (
        <div className="flex flex-col gap-2">
          <p className="text-muted">Signing in asks for a code from your authenticator app.</p>
          {me.mfaRequired ? (
            <p className="text-muted">Your account requires two-factor authentication, so it can't be turned off.</p>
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
          <p className="text-muted">Protect your account with a code from an authenticator app at every sign-in.</p>
          {start.isError && <ErrorBanner error={start.error} />}
          <div>
            <Button variant="primary" disabled={start.isPending} onClick={() => start.mutate()}>Turn on</Button>
          </div>
        </div>
      )}

      <Dialog open={disabling} onOpenChange={setDisabling} title="Turn off two-factor authentication" description="Confirm with your password and a current code.">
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
    </section>
  )
}
