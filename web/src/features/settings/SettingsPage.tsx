import { useQuery } from '@tanstack/react-query'
import { api } from '@/lib/api'
import type { Settings } from '@/lib/types'
import { ErrorBanner } from '@/ui/ErrorBanner'
import { Loading } from '@/ui/Loading'
import { PageBody, PageHeader } from '@/ui/PageHeader'
import { Properties, Section } from '@/ui/Section'
import { StatusBadge, Tag } from '@/ui/Status'

const mono = (v?: string) => (v ? <span className="font-mono">{v}</span> : undefined)

export function SettingsPage() {
  const settings = useQuery({ queryKey: ['settings'], queryFn: ({ signal }) => api.get<Settings>('/api/v1/settings', signal) })
  return (
    <>
      <PageHeader title="Settings" context="These come from the manager's flags. Change them in the deployment and restart k12r." />
      <PageBody>
        {settings.isPending && <Loading />}
        {settings.isError && <ErrorBanner error={settings.error} onRetry={() => void settings.refetch()} />}
        {settings.data && (
          <>
            <Section title="Addresses">
              <Properties items={[['Console and API', mono(settings.data.externalURL)], ['Agent tunnel', mono(settings.data.tunnelAddress)]]} />
            </Section>
            <Section title="Credentials">
              <Properties
                items={[
                  ['kubectl certificates last', mono(settings.data.certTTL)],
                  ['Console sessions last', mono(settings.data.sessionTTL)],
                  [
                    'Two-factor authentication',
                    settings.data.requireAdminMFA ? <StatusBadge tone="ok">Required for admins</StatusBadge> : <StatusBadge tone="warn">Optional for everyone</StatusBadge>,
                  ],
                ]}
              />
            </Section>
            <Section title="Audit">
              <Properties
                items={[
                  ['Events are kept for', mono(settings.data.auditRetention)],
                  ['When the audit store is down', settings.data.auditFailClosed ? 'Requests are refused' : 'Requests continue unrecorded'],
                ]}
              />
            </Section>
            <Section title="Single sign-on">
              {settings.data.oidc.enabled ? (
                <Properties
                  items={[
                    ['Identity provider', mono(settings.data.oidc.issuerURL)],
                    ['Client ID', mono(settings.data.oidc.clientID)],
                    ['Groups claim', mono(settings.data.oidc.groupsClaim)],
                    ['Scopes', settings.data.oidc.scopes?.length ? <span className="flex flex-wrap gap-1">{settings.data.oidc.scopes.map((s) => <Tag key={s}>{s}</Tag>)}</span> : undefined],
                    ['New users', settings.data.oidc.autoProvision ? 'Created at their first sign-in' : 'Must be added in k12r first'],
                  ]}
                />
              ) : (
                <p className="text-muted">Not configured. Users sign in with passwords set in k12r.</p>
              )}
            </Section>
          </>
        )}
      </PageBody>
    </>
  )
}
