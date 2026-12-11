import { useMutation } from '@tanstack/react-query'
import { useId, useState, type FormEvent } from 'react'
import { api, enc } from '@/lib/api'
import type { Me } from '@/lib/types'
import { Button } from '@/ui/Button'
import { ErrorBanner } from '@/ui/ErrorBanner'
import { passwordProblem } from '@/lib/password'
import { Field, Input } from '@/ui/Field'
import { PasswordInput } from '@/ui/PasswordInput'
import { Section } from '@/ui/Section'
import { useToast } from '@/ui/Toast'
import { t } from '@/i18n'

export function PasswordSection({ me }: { me: Me }) {
  const id = useId()
  const toast = useToast()
  const [current, setCurrent] = useState('')
  const [password, setPassword] = useState('')
  const [repeat, setRepeat] = useState('')
  const change = useMutation({
    mutationFn: () => api.put(`/api/v1/users/${enc(me.username)}/password`, { password, currentPassword: current }),
    onSuccess: () => {
      setCurrent('')
      setPassword('')
      setRepeat('')
      toast({ tone: 'ok', text: t('Changed your password') })
    },
  })
  const mismatch = repeat !== '' && repeat !== password
  const submit = (e: FormEvent) => {
    e.preventDefault()
    if (current && password && !mismatch && !passwordProblem(password, [me.username])) change.mutate()
  }
  return (
    <Section title={t('Password')}>
      <form onSubmit={submit} className="flex max-w-sm flex-col gap-3">
        <Field id={`${id}-cur`} label={t('Current password')}>
          <Input id={`${id}-cur`} type="password" autoComplete="current-password" required value={current} onChange={(e) => setCurrent(e.target.value)} />
        </Field>
        <PasswordInput id={`${id}-new`} label={t('New password')} value={password} onChange={setPassword} avoid={[me.username]} />
        <Field id={`${id}-rep`} label={t('Repeat the new password')} error={mismatch ? t("The passwords don't match.") : undefined}>
          <Input id={`${id}-rep`} type="password" autoComplete="new-password" required value={repeat} onChange={(e) => setRepeat(e.target.value)} />
        </Field>
        {change.isError && <ErrorBanner error={change.error} />}
        <div>
          <Button type="submit" disabled={change.isPending || !current || !password || mismatch || !!passwordProblem(password, [me.username])}>{t('Change password')}</Button>
        </div>
      </form>
    </Section>
  )
}
