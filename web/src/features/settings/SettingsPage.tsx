import { useQuery } from '@tanstack/react-query'
import { Link } from 'react-router'
import { api } from '@/lib/api'
import type { Settings } from '@/lib/types'
import { ErrorBanner } from '@/ui/ErrorBanner'
import { Loading } from '@/ui/Loading'
import { PageBody, PageHeader } from '@/ui/PageHeader'
import { Properties, Section } from '@/ui/Section'
import { StatusBadge, Tag } from '@/ui/Status'
import { t } from '@/i18n'

const mono = (v?: string) => (v ? <span className="font-mono">{v}</span> : undefined)

export function SettingsPage() {
  const settings = useQuery({ queryKey: ['settings'], queryFn: ({ signal }) => api.get<Settings>('/api/v1/settings', signal) })
  return (
    <>
      <PageHeader title={t('Settings')} context={t("These come from the manager's flags. Change them in the deployment and restart k12r.")} />
      <PageBody>
        {settings.isPending && <Loading />}
        {settings.isError && <ErrorBanner error={settings.error} onRetry={() => void settings.refetch()} />}
        {settings.data && (
          <>
            <Section title={t('Addresses')}>
              <Properties items={[[t('Console and API'), mono(settings.data.externalURL)], [t('Agent tunnel'), mono(settings.data.tunnelAddress)]]} />
            </Section>
            <Section title={t('Credentials')}>
              <Properties
                items={[
                  ['kubectl certificates last', mono(settings.data.certTTL)],
                  [t('Console sessions last'), mono(settings.data.sessionTTL)],
                  [
                    t('Two-factor authentication'),
                    settings.data.requireAdminMFA ? <StatusBadge tone="ok">{t('Required for admins')}</StatusBadge> : <StatusBadge tone="warn">{t('Optional for everyone')}</StatusBadge>,
                  ],
                ]}
              />
            </Section>
            <Section title={t('Audit')}>
              <Properties
                items={[
                  [t('Events are kept for'), mono(settings.data.auditRetention)],
                  [t('When the audit store is down'), settings.data.auditFailClosed ? t('Requests are refused') : t('Requests continue unrecorded')],
                ]}
              />
            </Section>
            <Section title={t('Backup')} description={t('Automatic backups to S3 or an S3-compatible bucket.')}>
              <Link to="/settings/backup" className="text-accent hover:underline">
                {t('Open backup settings')}
              </Link>
            </Section>
            <Section title={t('Single sign-on')}>
              {settings.data.oidc.enabled ? (
                <Properties
                  items={[
                    [t('Identity provider'), mono(settings.data.oidc.issuerURL)],
                    [t('Client ID'), mono(settings.data.oidc.clientID)],
                    [t('Groups claim'), mono(settings.data.oidc.groupsClaim)],
                    [t('Scopes'), settings.data.oidc.scopes?.length ? <span className="flex flex-wrap gap-1">{settings.data.oidc.scopes.map((s) => <Tag key={s}>{s}</Tag>)}</span> : undefined],
                    [t('New users'), settings.data.oidc.autoProvision ? t('Created at their first sign-in') : t('Must be added in k12r first')],
                  ]}
                />
              ) : (
                <p className="text-muted">{t('Not configured. Users sign in with passwords set in k12r.')}</p>
              )}
            </Section>
          </>
        )}
      </PageBody>
    </>
  )
}
