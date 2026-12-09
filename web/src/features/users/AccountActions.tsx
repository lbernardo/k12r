import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useState, type ReactNode } from 'react'
import { useNavigate } from 'react-router'
import { api, enc } from '@/lib/api'
import { resourceKey, useRemove, useSave } from '@/lib/resources'
import type { User } from '@/lib/types'
import { Button } from '@/ui/Button'
import { ConfirmDialog } from '@/ui/ConfirmDialog'
import { Section } from '@/ui/Section'
import { useToast } from '@/ui/Toast'
import { SetPasswordDialog } from './SetPasswordDialog'

type Action = 'password' | 'mfa' | 'sessions' | 'disable' | 'delete' | null

function Row({ title, body, children }: { title: string; body: ReactNode; children: ReactNode }) {
  return (
    <div className="flex flex-wrap items-center justify-between gap-4 border-b border-line px-4 py-3 last:border-b-0">
      <div className="max-w-prose">
        <p className="font-medium">{title}</p>
        <p className="text-muted">{body}</p>
      </div>
      {children}
    </div>
  )
}

// AccountActions are the admin's actions on someone else's account.
export function AccountActions({ user, self }: { user: User; self: boolean }) {
  const name = user.metadata.name
  const [open, setOpen] = useState<Action>(null)
  const qc = useQueryClient()
  const toast = useToast()
  const navigate = useNavigate()
  const save = useSave<User>('users')
  const remove = useRemove('users')
  const refresh = () => qc.invalidateQueries({ queryKey: resourceKey('users', name) })
  const resetMFA = useMutation({ mutationFn: () => api.del(`/api/v1/users/${enc(name)}/mfa`), onSuccess: refresh })
  const signOut = useMutation({ mutationFn: () => api.del(`/api/v1/users/${enc(name)}/sessions`) })
  const disabled = !!user.spec.disabled
  const close = (o: boolean) => !o && setOpen(null)

  return (
    <Section title="Account">
      <div className="border border-line bg-surface">
        {user.spec.authProvider !== 'oidc' && (
          <Row title="Password" body="Set a new password, for example when the user forgot theirs.">
            <Button onClick={() => setOpen('password')}>Set password</Button>
          </Row>
        )}
        {user.status?.mfaEnabled && (
          <Row title="Two-factor authentication" body="Turn it off when the user lost their authenticator. If it is required, they set it up again at the next sign-in.">
            <Button onClick={() => setOpen('mfa')}>Reset two-factor</Button>
          </Row>
        )}
        <Row title="Sessions" body="Sign the user out of the console everywhere. Issued kubectl certificates keep working until they expire.">
          <Button onClick={() => setOpen('sessions')}>Sign out everywhere</Button>
        </Row>
        {!self && (
          <Row
            title={disabled ? 'Account disabled' : 'Disable account'}
            body={disabled ? 'The user cannot sign in or use kubectl.' : 'Blocks sign-in and kubectl access right away, and keeps the user for later.'}
          >
            <Button variant={disabled ? 'secondary' : 'danger'} onClick={() => setOpen('disable')}>
              {disabled ? 'Enable user' : 'Disable user'}
            </Button>
          </Row>
        )}
        {!self && (
          <Row title="Delete account" body="Removes the user and every permission given to them directly.">
            <Button variant="danger" onClick={() => setOpen('delete')}>Delete user</Button>
          </Row>
        )}
      </div>

      <SetPasswordDialog user={name} open={open === 'password'} onOpenChange={close} />
      <ConfirmDialog
        open={open === 'mfa'}
        onOpenChange={close}
        title={`Reset two-factor for ${name}`}
        body="Their authenticator stops working for k12r."
        actionLabel="Reset two-factor"
        onConfirm={async () => {
          await resetMFA.mutateAsync()
          toast({ tone: 'ok', text: `Reset two-factor for ${name}` })
        }}
      />
      <ConfirmDialog
        open={open === 'sessions'}
        onOpenChange={close}
        title={`Sign ${name} out everywhere`}
        body="Every console session of this user ends now."
        actionLabel="Sign out everywhere"
        onConfirm={async () => {
          await signOut.mutateAsync()
          toast({ tone: 'ok', text: `Signed ${name} out everywhere` })
        }}
      />
      <ConfirmDialog
        open={open === 'disable'}
        onOpenChange={close}
        title={`${disabled ? 'Enable' : 'Disable'} ${name}`}
        body={disabled ? 'The user can sign in again.' : 'The user is signed out and cannot sign in or use kubectl until enabled again.'}
        actionLabel={disabled ? 'Enable user' : 'Disable user'}
        onConfirm={async () => {
          await save.mutateAsync({ metadata: { name, resourceVersion: user.metadata.resourceVersion }, spec: { ...user.spec, disabled: !disabled } })
          toast({ tone: 'ok', text: `${disabled ? 'Enabled' : 'Disabled'} user ${name}` })
        }}
      />
      <ConfirmDialog
        open={open === 'delete'}
        onOpenChange={close}
        title={`Delete user ${name}`}
        body="The user loses all access right away. Audit events about them are kept."
        confirmText={name}
        actionLabel="Delete user"
        onConfirm={async () => {
          await remove.mutateAsync(name)
          toast({ tone: 'ok', text: `Deleted user ${name}` })
          navigate('/users', { replace: true })
        }}
      />
    </Section>
  )
}
