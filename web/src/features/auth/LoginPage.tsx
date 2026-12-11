import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { FingerprintPattern } from 'lucide-react'
import { useEffect, useId, useState, type FormEvent } from 'react'
import { useNavigate, useSearchParams } from 'react-router'
import { api, ApiError } from '@/lib/api'
import { goNext, meKey, safeNext, useMe } from '@/lib/auth'
import type { AuthProviders, LoginResponse, MFAEnrollment, MFAMethod } from '@/lib/types'
import { createCredential, defaultKeyName, getAssertion, webauthnSupported } from '@/lib/webauthn'
import { Button, buttonClass } from '@/ui/Button'
import { Field, Input } from '@/ui/Field'
import { FullPageLoading } from '@/ui/Loading'
import { Mark } from '@/ui/Mark'
import { CodeInput } from './CodeInput'
import { authErrorText, ssoErrorText } from './messages'
import { TotpEnrollment } from './TotpEnrollment'
import { t } from '@/i18n'
import { LanguageSwitch } from '@/i18n/LanguageSwitch'

type Step =
  | { kind: 'password' }
  | { kind: 'mfa'; methods: MFAMethod[] }
  | { kind: 'enroll'; enrollment: MFAEnrollment; methods: MFAMethod[] }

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
    else if (res.status === 'mfa_required') setStep({ kind: 'mfa', methods: res.methods ?? ['totp'] })
    else if (res.enrollment) setStep({ kind: 'enroll', enrollment: res.enrollment, methods: res.methods ?? ['totp'] })
  }
  const onError = (e: unknown) => {
    setError(authErrorText(e))
    if (e instanceof ApiError && e.code === 'mfa_expired') setStep({ kind: 'password' })
  }

  const title =
    step.kind === 'password' ? 'Sign in to k12r' : step.kind === 'mfa' ? t('Two-factor authentication') : t('Set up two-factor authentication')
  const canUseKey = step.kind !== 'password' && step.methods.includes('webauthn') && webauthnSupported()
  const canUseCode = step.kind === 'mfa' && step.methods.includes('totp')

  return (
    <div className="grid min-h-screen place-items-center px-4 py-10">
      <div className="w-full max-w-sm">
        <div className="mb-6 flex items-center gap-2">
          <Mark className="size-7" />
          <span className="font-mono text-xs text-muted">{window.location.host}</span>
          <span className="ml-auto"><LanguageSwitch /></span>
        </div>
        <div className="border border-line bg-surface px-6 py-6">
          <h1 className="mb-1 font-display text-2xl font-semibold tracking-tight">{title}</h1>
          {step.kind === 'mfa' && <p className="mb-4 text-muted">{mfaHint(canUseKey, canUseCode, step.methods)}</p>}
          {step.kind === 'password' && <p className="mb-4 text-muted">{t('Kubernetes access, granted and audited.')}</p>}
          {error && (
            <p role="alert" className="mb-4 border-l-2 border-danger bg-danger/5 px-3 py-2 text-ink">
              {error}
            </p>
          )}
          {step.kind === 'password' && <PasswordForm onResponse={onResponse} onError={onError} />}
          {step.kind === 'enroll' && (
            <div className="flex flex-col gap-4">
              {canUseKey && (
                <>
                  <SecurityKeyButton register label={t('Use Touch ID or a security key')} onResponse={onResponse} onError={onError} />
                  <Divider />
                </>
              )}
              <TotpEnrollment enrollment={step.enrollment} />
              <CodeForm label={t('Turn on and sign in')} onResponse={onResponse} onError={onError} />
            </div>
          )}
          {step.kind === 'mfa' && (
            <div className="flex flex-col gap-4">
              {canUseKey && <SecurityKeyButton label={t('Use security key')} onResponse={onResponse} onError={onError} />}
              {canUseKey && canUseCode && <Divider />}
              {canUseCode && <CodeForm label={t('Verify')} onResponse={onResponse} onError={onError} />}
            </div>
          )}
          {step.kind !== 'password' && (
            <button type="button" onClick={() => setStep({ kind: 'password' })} className="mt-4 text-xs text-muted hover:text-ink">
              {t('Start over')}
            </button>
          )}
        </div>
        {step.kind === 'password' && providers.data?.oidc && (
          <a href={`/auth/oidc/start?next=${encodeURIComponent(next)}`} className={`${buttonClass('secondary')} mt-3 w-full`}>
            {t('Continue with single sign-on')}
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
      <Field id={`${id}-u`} label={t('Username')}>
        <Input id={`${id}-u`} mono required autoFocus autoComplete="username" spellCheck={false} value={username} onChange={(e) => setUsername(e.target.value)} />
      </Field>
      <Field id={`${id}-p`} label={t('Password')}>
        <Input id={`${id}-p`} type="password" required autoComplete="current-password" value={password} onChange={(e) => setPassword(e.target.value)} />
      </Field>
      <Button type="submit" variant="primary" disabled={login.isPending} className="mt-1 w-full">
        {login.isPending ? t('Signing in…') : t('Sign in')}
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
      <Field id={id} label={t('Authentication code')}>
        <CodeInput id={id} value={code} onChange={setCode} />
      </Field>
      <Button type="submit" variant="primary" disabled={verify.isPending || code.length !== 6} className="w-full">
        {verify.isPending ? t('Checking…') : label}
      </Button>
    </form>
  )
}

function mfaHint(key: boolean, code: boolean, methods: MFAMethod[]): string {
  if (key && code) return 'Use Touch ID, Windows Hello or your security key, or enter the 6-digit code from your authenticator app.'
  if (key) return 'Use Touch ID, Windows Hello or the security key registered to your account.'
  if (code) return 'Enter the 6-digit code from your authenticator app.'
  return methods.includes('webauthn')
    ? "Your account signs in with a security key, which this browser can't use. Open the console in a browser that supports security keys."
    : 'No second factor is available for your account. Ask an administrator.'
}

function Divider() {
  return (
    <div className="flex items-center gap-3 text-xs text-muted" aria-hidden>
      <span className="h-px flex-1 bg-line" />
      {t('or')}
      <span className="h-px flex-1 bg-line" />
    </div>
  )
}

// SecurityKeyButton runs the WebAuthn step of a sign-in: it signs with a
// registered key, or registers one when the account must set up a second factor.
function SecurityKeyButton({ label, register = false, onResponse, onError }: {
  label: string
  register?: boolean
  onResponse: (r: LoginResponse) => Promise<void>
  onError: (e: unknown) => void
}) {
  const run = useMutation({
    mutationFn: async () => {
      const options = await api.post<Record<string, unknown>>('/api/v1/auth/webauthn/options')
      const credential = register ? await createCredential(options) : await getAssertion(options)
      return api.post<LoginResponse>('/api/v1/auth/webauthn', register ? { name: defaultKeyName(), credential } : { credential })
    },
    meta: anonymous,
  })
  return (
    <Button variant="primary" className="w-full" disabled={run.isPending} onClick={() => run.mutateAsync().then(onResponse, onError)}>
      <FingerprintPattern className="size-4" aria-hidden />
      {run.isPending ? t('Waiting for your key…') : label}
    </Button>
  )
}
