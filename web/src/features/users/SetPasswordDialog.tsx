import { useMutation } from '@tanstack/react-query'
import { useId, useState, type FormEvent } from 'react'
import { api, enc } from '@/lib/api'
import { Button } from '@/ui/Button'
import { Dialog } from '@/ui/Dialog'
import { ErrorBanner } from '@/ui/ErrorBanner'
import { passwordProblem } from '@/lib/password'
import { Field, Input } from '@/ui/Field'
import { PasswordInput } from '@/ui/PasswordInput'
import { useToast } from '@/ui/Toast'

export function SetPasswordDialog({ user, open, onOpenChange }: { user: string; open: boolean; onOpenChange: (o: boolean) => void }) {
  const id = useId()
  const toast = useToast()
  const [password, setPassword] = useState('')
  const [confirm, setConfirm] = useState('')
  const set = useMutation({ mutationFn: () => api.put(`/api/v1/users/${enc(user)}/password`, { password }) })
  const mismatch = confirm !== '' && confirm !== password

  const submit = (e: FormEvent) => {
    e.preventDefault()
    if (!password || mismatch || passwordProblem(password, [user])) return
    set.mutate(undefined, {
      onSuccess: () => {
        toast({ tone: 'ok', text: `Set a new password for ${user}` })
        setPassword('')
        setConfirm('')
        onOpenChange(false)
      },
    })
  }
  return (
    <Dialog open={open} onOpenChange={onOpenChange} title={`Set a password for ${user}`} description="Their other sessions stay signed in.">
      <form onSubmit={submit} className="flex flex-col gap-3">
        <PasswordInput id={`${id}-p`} label="New password" value={password} onChange={setPassword} avoid={[user]} />
        <Field id={`${id}-c`} label="Repeat the password" error={mismatch ? "The passwords don't match." : undefined}>
          <Input id={`${id}-c`} type="password" autoComplete="new-password" required value={confirm} onChange={(e) => setConfirm(e.target.value)} />
        </Field>
        {set.isError && <ErrorBanner error={set.error} />}
        <div className="flex justify-end gap-2">
          <Button onClick={() => onOpenChange(false)}>Cancel</Button>
          <Button type="submit" variant="primary" disabled={set.isPending || !password || mismatch || !!passwordProblem(password, [user])}>
            Set password
          </Button>
        </div>
      </form>
    </Dialog>
  )
}
