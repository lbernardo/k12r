import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useId, useState, type FormEvent } from 'react'
import { api, ApiError } from '@/lib/api'
import type { OIDCConfigRequest, OIDCSettings, OIDCTestResult } from '@/lib/types'
import { Button } from '@/ui/Button'
import { CodeBlock } from '@/ui/CodeBlock'
import { ConfirmDialog } from '@/ui/ConfirmDialog'
import { ErrorBanner } from '@/ui/ErrorBanner'
import { Checkbox, Field, Input } from '@/ui/Field'
import { Loading } from '@/ui/Loading'
import { PageBody } from '@/ui/PageHeader'
import { Properties, Section } from '@/ui/Section'
import { StatusBadge, Tag } from '@/ui/Status'
import { TagInput } from '@/ui/TagInput'
import { useToast } from '@/ui/Toast'
import { t } from '@/i18n'

const PATH = '/api/v1/settings/oidc'
const defaultScopes = ['openid', 'email', 'profile']
const mono = (v?: string) => (v ? <span className="font-mono">{v}</span> : undefined)

export function SsoSettings() {
  const current = useQuery({ queryKey: ['settings', 'oidc'], queryFn: ({ signal }) => api.get<OIDCSettings>(PATH, signal) })
  return (
    <PageBody>
      {current.isPending && <Loading />}
      {current.isError && <ErrorBanner error={current.error} onRetry={() => void current.refetch()} />}
      {current.data && (
        <>
          <p className="max-w-prose text-muted">
            {t('Let people sign in with your identity provider (Google, Okta, Keycloak, Azure AD…). Local accounts keep working, so an admin can always sign in with a password.')}
          </p>
          <RedirectURI url={current.data.redirectURL} />
          {current.data.source === 'helm' ? <ReadOnly oidc={current.data} /> : <SsoForm key={JSON.stringify(current.data)} initial={current.data} />}
        </>
      )}
    </PageBody>
  )
}

function RedirectURI({ url }: { url?: string }) {
  if (!url) return null
  return (
    <Section title={t('Redirect URI')} description={t('Register this address as an allowed redirect URI in your identity provider.')}>
      <CodeBlock copy={url}>{url}</CodeBlock>
    </Section>
  )
}

function ReadOnly({ oidc }: { oidc: OIDCSettings }) {
  return (
    <Section title={t('Configuration')} actions={<StatusBadge tone="accent">{t('Set by Helm')}</StatusBadge>}>
      <p className="max-w-prose text-muted">
        {t('This configuration comes from the deployment (Helm values or manager flags), which take precedence. To manage it here, remove the OIDC values from the deployment and restart k12r.')}
      </p>
      <Properties
        items={[
          [t('Identity provider'), mono(oidc.issuerURL)],
          [t('Client ID'), mono(oidc.clientID)],
          [t('Client secret'), oidc.secretSet ? t('Set') : t('Not set')],
          [t('Groups claim'), mono(oidc.groupsClaim)],
          [t('Scopes'), oidc.scopes?.length ? <span className="flex flex-wrap gap-1">{oidc.scopes.map((s) => <Tag key={s}>{s}</Tag>)}</span> : undefined],
          [t('New users'), oidc.autoProvision ? t('Created at their first sign-in') : t('Must be added in k12r first')],
        ]}
      />
    </Section>
  )
}

function SsoForm({ initial }: { initial: OIDCSettings }) {
  const id = useId()
  const qc = useQueryClient()
  const toast = useToast()
  const [issuerURL, setIssuerURL] = useState(initial.issuerURL ?? '')
  const [clientID, setClientID] = useState(initial.clientID ?? '')
  const [clientSecret, setClientSecret] = useState('')
  const [groupsClaim, setGroupsClaim] = useState(initial.groupsClaim ?? 'groups')
  const [scopes, setScopes] = useState(initial.scopes?.length ? initial.scopes : defaultScopes)
  const [autoProvision, setAutoProvision] = useState(initial.enabled ? initial.autoProvision : true)
  const [turnOff, setTurnOff] = useState(false)
  const [tested, setTested] = useState<OIDCTestResult | null>(null)
  const configured = initial.source === 'console'

  const body = (): OIDCConfigRequest => ({
    issuerURL: issuerURL.trim(),
    clientID: clientID.trim(),
    clientSecret: clientSecret || undefined,
    groupsClaim: groupsClaim.trim(),
    scopes,
    autoProvision,
  })
  const refresh = () => qc.invalidateQueries({ queryKey: ['settings'] })
  const test = useMutation({ mutationFn: () => api.post<OIDCTestResult>(`${PATH}/test`, body()), onMutate: () => setTested(null), onSuccess: setTested })
  const save = useMutation({
    mutationFn: () => api.put<OIDCSettings>(PATH, body()),
    onSuccess: async () => {
      await refresh()
      toast({ tone: 'ok', text: t('Single sign-on saved and active') })
    },
  })
  const submit = (e: FormEvent) => {
    e.preventDefault()
    save.mutate()
  }
  const apiErr = (m: { error: unknown }) => (m.error instanceof ApiError ? m.error : null)
  const failure = save.error ?? test.error

  return (
    <>
      <Section
        title={t('Configuration')}
        actions={
          initial.enabled ? <StatusBadge tone="ok">{t('Active')}</StatusBadge> : <StatusBadge tone="idle">{t('Not configured')}</StatusBadge>
        }
      >
        <form onSubmit={submit} noValidate className="flex max-w-xl flex-col gap-4">
          <Field id={`${id}-issuer`} label={t('Issuer URL')} hint={t('Where the provider publishes /.well-known/openid-configuration.')}>
            <Input id={`${id}-issuer`} mono required placeholder="https://idp.example.com" value={issuerURL} onChange={(e) => setIssuerURL(e.target.value)} />
          </Field>
          <Field id={`${id}-client`} label={t('Client ID')}>
            <Input id={`${id}-client`} mono required autoComplete="off" value={clientID} onChange={(e) => setClientID(e.target.value)} />
          </Field>
          <Field
            id={`${id}-secret`}
            label={t('Client secret')}
            hint={initial.secretSet ? t('A secret is stored. Leave this empty to keep it.') : t('Stored encrypted. It is never shown again.')}
          >
            <Input
              id={`${id}-secret`}
              mono
              type="password"
              autoComplete="new-password"
              placeholder={initial.secretSet ? '••••••••' : ''}
              value={clientSecret}
              onChange={(e) => setClientSecret(e.target.value)}
            />
          </Field>
          <Field id={`${id}-groups`} label={t('Groups claim')} hint={t("The ID token claim with the user's groups. They map to k12r groups through their OIDC groups.")}>
            <Input id={`${id}-groups`} mono value={groupsClaim} onChange={(e) => setGroupsClaim(e.target.value)} />
          </Field>
          <Field id={`${id}-scopes`} label={t('Scopes')}>
            <TagInput id={`${id}-scopes`} value={scopes} onChange={setScopes} />
          </Field>
          <Checkbox
            checked={autoProvision}
            onChange={(e) => setAutoProvision(e.target.checked)}
            label={t('Create users at their first sign-in')}
            hint={t('When off, only users already added in k12r with the OIDC provider can sign in.')}
          />
          {failure && <ErrorBanner error={failure} />}
          {tested && (
            <div role="status" className="flex flex-col gap-1 rounded border border-ok/40 bg-ok/5 px-3 py-2">
              <p>{t('Connected to {issuer}. The provider answered its discovery document.', { issuer: tested.issuer })}</p>
              {tested.warnings?.map((w) => (
                <p key={w} className="text-warn">{w}</p>
              ))}
            </div>
          )}
          <div className="flex flex-wrap items-center gap-2">
            <Button type="submit" variant="primary" disabled={save.isPending}>
              {save.isPending ? t('Saving…') : t('Save and apply')}
            </Button>
            <Button onClick={() => test.mutate()} disabled={test.isPending || !issuerURL.trim()}>
              {test.isPending ? t('Testing…') : t('Test connection')}
            </Button>
            {configured && (
              <Button variant="danger" className="ml-auto" onClick={() => setTurnOff(true)}>
                {t('Turn off single sign-on')}
              </Button>
            )}
          </div>
          {apiErr(save)?.status === 409 && <p className="text-muted">{t('Reload the page: the deployment now sets this configuration.')}</p>}
        </form>
      </Section>
      <ConfirmDialog
        open={turnOff}
        onOpenChange={setTurnOff}
        title={t('Turn off single sign-on?')}
        body={t('Nobody will be able to sign in with the identity provider. People who only use SSO cannot sign in until it is on again. Local accounts are not affected.')}
        actionLabel={t('Turn off')}
        onConfirm={async () => {
          await api.del(PATH)
          await refresh()
          toast({ tone: 'ok', text: t('Single sign-on turned off') })
        }}
      />
    </>
  )
}
