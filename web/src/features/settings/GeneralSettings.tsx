import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useId, useState, type FormEvent } from 'react'
import { Link } from 'react-router'
import { api } from '@/lib/api'
import { downloadText } from '@/lib/download'
import type { Settings } from '@/lib/types'
import { Button } from '@/ui/Button'
import { ErrorBanner } from '@/ui/ErrorBanner'
import { Field, Input } from '@/ui/Field'
import { Loading } from '@/ui/Loading'
import { PageBody } from '@/ui/PageHeader'
import { Properties, Section } from '@/ui/Section'
import { StatusBadge } from '@/ui/Status'
import { useToast } from '@/ui/Toast'
import { t } from '@/i18n'

const mono = (v?: string) => (v ? <span className="font-mono">{v}</span> : undefined)

export function GeneralSettings() {
  const settings = useQuery({ queryKey: ['settings'], queryFn: ({ signal }) => api.get<Settings>('/api/v1/settings', signal) })
  return (
    <>
      <PageBody>
        <p className="text-muted">{t("These come from the manager's flags. Change them in the deployment and restart k12r, except the certificate lifetime, which you can change here.")}</p>
        {settings.isPending && <Loading />}
        {settings.isError && <ErrorBanner error={settings.error} onRetry={() => void settings.refetch()} />}
        {settings.data && (
          <>
            <Section title={t('Addresses')}>
              <Properties items={[[t('Console and API'), mono(settings.data.externalURL)], [t('Agent tunnel'), mono(settings.data.tunnelAddress)]]} />
            </Section>
            <CASection />
            <Section title={t('Credentials')}>
              <Properties
                items={[
                  [t('kubectl certificates last'), mono(settings.data.certTTL)],
                  [t('Console sessions last'), mono(settings.data.sessionTTL)],
                  [
                    t('Two-factor authentication'),
                    settings.data.requireAdminMFA ? <StatusBadge tone="ok">{t('Required for admins')}</StatusBadge> : <StatusBadge tone="warn">{t('Optional for everyone')}</StatusBadge>,
                  ],
                ]}
              />
              {settings.data.certTTLEditable && <CertTTLForm key={settings.data.certTTL} settings={settings.data} />}
            </Section>
            <Section title={t('Audit')}>
              <Properties
                items={[
                  [t('Events are kept for'), mono(settings.data.auditRetention)],
                  [t('When the audit store is down'), settings.data.auditFailClosed ? t('Requests are refused') : t('Requests continue unrecorded')],
                ]}
              />
            </Section>
            <p className="text-muted">
              {t('Single sign-on is configured in')} <Link className="text-accent hover:underline" to="/settings/sso">{t('Single sign-on')}</Link>.
            </p>
          </>
        )}
      </PageBody>
    </>
  )
}

const PATH = '/api/v1/settings/cert-ttl'

// CertTTLForm changes how long the next kubectl certificate lasts. It applies to
// the next login, with no restart; certificates already issued keep their date.
function CertTTLForm({ settings }: { settings: Settings }) {
  const id = useId()
  const toast = useToast()
  const qc = useQueryClient()
  const [ttl, setTtl] = useState(settings.certTTL)
  const changed = settings.certTTLDefault !== undefined && settings.certTTL !== settings.certTTLDefault
  const done = async (text: string) => {
    await qc.invalidateQueries({ queryKey: ['settings'] })
    toast({ tone: 'ok', text })
  }
  const save = useMutation({ mutationFn: () => api.put<Settings>(PATH, { ttl: ttl.trim() }), onSuccess: () => done(t('Certificate lifetime saved')) })
  const reset = useMutation({ mutationFn: () => api.del(PATH), onSuccess: () => done(t('Certificate lifetime back to the deployment value')) })
  const submit = (e: FormEvent) => {
    e.preventDefault()
    save.mutate()
  }
  return (
    <form onSubmit={submit} noValidate className="mt-4 flex max-w-xl flex-col gap-3">
      <Field
        id={id}
        label={t('Certificate lifetime')}
        hint={t('For the next login. Certificates already issued keep their expiry. From 1m to 720h, for example 8h or 30m.')}
      >
        <Input id={id} mono value={ttl} onChange={(e) => setTtl(e.target.value)} />
      </Field>
      {(save.error ?? reset.error) && <ErrorBanner error={save.error ?? reset.error} />}
      <div className="flex items-center gap-2">
        <Button type="submit" variant="primary" disabled={save.isPending || !ttl.trim() || ttl.trim() === settings.certTTL}>
          {t('Save lifetime')}
        </Button>
        {changed && (
          <Button disabled={reset.isPending} onClick={() => reset.mutate()}>
            {t('Use the deployment value')} ({settings.certTTLDefault})
          </Button>
        )}
      </div>
    </form>
  )
}

// CASection offers the k12r CA certificate, which the manager serves at /ca.crt.
function CASection() {
  const [failed, setFailed] = useState<unknown>(null)
  const download = useMutation({
    mutationFn: async () => {
      const res = await fetch('/ca.crt')
      if (!res.ok) throw new Error(`${res.status} ${res.statusText}`)
      downloadText('k12r-ca.crt', await res.text(), 'application/x-pem-file')
    },
    onError: setFailed,
    onMutate: () => setFailed(null),
  })
  return (
    <Section title={t('Server certificate')}>
      <p className="max-w-prose text-muted">
        {t('The k12r CA certificate. The CLI needs it only when the server uses a certificate issued by k12r, with')} <code className="font-mono">k12r init --ca-file k12r-ca.crt</code>
        {'. '}
        {t('Not needed when the address has a publicly trusted certificate.')}
      </p>
      {failed != null && <ErrorBanner error={failed} />}
      <div>
        <Button disabled={download.isPending} onClick={() => download.mutate()}>
          {t('Download k12r-ca.crt')}
        </Button>
      </div>
    </Section>
  )
}
