import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useEffect, useId, useState, type FormEvent } from 'react'
import { useNavigate, useSearchParams } from 'react-router'
import { api, ApiError } from '@/lib/api'
import { goNext, meKey, safeNext, useMe } from '@/lib/auth'
import type { AuthProviders, LoginResponse, MFAEnrollment } from '@/lib/types'
import { Button, buttonClass } from '@/ui/Button'
import { Field, Input } from '@/ui/Field'
import { FullPageLoading } from '@/ui/Loading'
import { Mark } from '@/ui/Mark'
import { CodeInput } from './CodeInput'
import { authErrorText, ssoErrorText } from './messages'
import { TotpEnrollment } from './TotpEnrollment'

type Step = { kind: 'password' } | { kind: 'mfa' } | { kind: 'enroll'; enrollment: MFAEnrollment }

const anonymous = { allowAnonymous: true }

export function LoginPage() {
  const [params] = useSearchParams()
  const next = safeNext(params.get('next'))
  const navigate = useNavigate()
  const qc = useQueryClient()
  const me = useMe()
  const providers = useQuery({
    queryKey: ['auth', 'providers'],
    queryFn: () => api.get<AuthProviders>('/api/v1/auth/providers'),
    meta: anonymous,
    staleTime: Infinity,
  })
  const [step, setStep] = useState<Step>({ kind: 'password' })
  const [error, setError] = useState<string | null>(() => ssoErrorText(params.get('error')))

  // Signed in (now or already): go where the user was heading.
  useEffect(() => {
    if (me.data) goNext(next, navigate)
  }, [me.data, next, navigate])

  if (me.isPending || me.data) return <FullPageLoading />

  const onResponse = async (res: LoginResponse) => {
    setError(null)
    if (res.status === 'ok') await qc.invalidateQueries({ queryKey: meKey })
    else if (res.status === 'mfa_required') setStep({ kind: 'mfa' })
    else if (res.enrollment) setStep({ kind: 'enroll', enrollment: res.enrollment })
  }
  const onError = (e: unknown) => {
    setError(authErrorText(e))
    if (e instanceof ApiError && e.code === 'mfa_expired') setStep({ kind: 'password' })
  }

  const title =
    step.kind === 'password' ? 'Sign in to k12r' : step.kind === 'mfa' ? 'Two-factor authentication' : 'Set up two-factor authentication'

  return (
    <div className="grid min-h-screen place-items-center px-4 py-10">
      <div className="w-full max-w-sm">
        <div className="mb-6 flex items-center gap-2">
          <Mark className="size-7" />
          <span className="font-mono text-xs text-muted">{window.location.host}</span>
        </div>
        <div className="border border-line bg-surface px-6 py-6">
          <h1 className="mb-1 font-display text-2xl font-semibold tracking-tight">{title}</h1>
          {step.kind === 'mfa' && <p className="mb-4 text-muted">Enter the 6-digit code from your authenticator app.</p>}
          {step.kind === 'password' && <p className="mb-4 text-muted">Kubernetes access, granted and audited.</p>}
          {error && (
            <p role="alert" className="mb-4 border-l-2 border-danger bg-danger/5 px-3 py-2 text-ink">
              {error}
            </p>
          )}
          {step.kind === 'password' && <PasswordForm onResponse={onResponse} onError={onError} />}
          {step.kind === 'enroll' && (
            <div className="flex flex-col gap-4">
              <TotpEnrollment enrollment={step.enrollment} />
              <CodeForm label="Turn on and sign in" onResponse={onResponse} onError={onError} />
            </div>
          )}
          {step.kind === 'mfa' && <CodeForm label="Verify" onResponse={onResponse} onError={onError} />}
          {step.kind !== 'password' && (
            <button type="button" onClick={() => setStep({ kind: 'password' })} className="mt-4 text-xs text-muted hover:text-ink">
              Start over
            </button>
          )}
        </div>
        {step.kind === 'password' && providers.data?.oidc && (
          <a href={`/auth/oidc/start?next=${encodeURIComponent(next)}`} className={`${buttonClass('secondary')} mt-3 w-full`}>
            Continue with single sign-on
          </a>
        )}
      </div>
    </div>
  )
}

function PasswordForm({ onResponse, onError }: { onResponse: (r: LoginResponse) => Promise<void>; onError: (e: unknown) => void }) {
  const id = useId()
  const [username, setUsername] = useState('')
  const [password, setPassword] = useState('')
  const login = useMutation({
    mutationFn: (body: { username: string; password: string }) => api.post<LoginResponse>('/api/v1/auth/login', body),
    meta: anonymous,
  })
  const submit = (e: FormEvent) => {
    e.preventDefault()
    login.mutateAsync({ username: username.trim(), password }).then(onResponse, onError)
  }
  return (
    <form onSubmit={submit} className="flex flex-col gap-3">
      <Field id={`${id}-u`} label="Username">
        <Input id={`${id}-u`} mono required autoFocus autoComplete="username" spellCheck={false} value={username} onChange={(e) => setUsername(e.target.value)} />
      </Field>
      <Field id={`${id}-p`} label="Password">
        <Input id={`${id}-p`} type="password" required autoComplete="current-password" value={password} onChange={(e) => setPassword(e.target.value)} />
      </Field>
      <Button type="submit" variant="primary" disabled={login.isPending} className="mt-1 w-full">
        {login.isPending ? 'Signing in…' : 'Sign in'}
      </Button>
    </form>
  )
}

function CodeForm({ label, onResponse, onError }: {
  label: string
  onResponse: (r: LoginResponse) => Promise<void>
  onError: (e: unknown) => void
}) {
  const id = useId()
  const [code, setCode] = useState('')
  const verify = useMutation({
    mutationFn: (c: string) => api.post<LoginResponse>('/api/v1/auth/mfa', { code: c }),
    meta: anonymous,
  })
  const submit = (e: FormEvent) => {
    e.preventDefault()
    verify.mutateAsync(code).then(onResponse, (err: unknown) => {
      setCode('')
      onError(err)
    })
  }
  return (
    <form onSubmit={submit} className="flex flex-col gap-3">
      <Field id={id} label="Authentication code">
        <CodeInput id={id} value={code} onChange={setCode} />
      </Field>
      <Button type="submit" variant="primary" disabled={verify.isPending || code.length !== 6} className="w-full">
        {verify.isPending ? 'Checking…' : label}
      </Button>
    </form>
  )
}
