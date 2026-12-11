import { useQuery } from '@tanstack/react-query'
import { Link } from 'react-router'
import { api } from '@/lib/api'
import type { Settings } from '@/lib/types'
import { ErrorBanner } from '@/ui/ErrorBanner'
import { Loading } from '@/ui/Loading'
import { PageBody } from '@/ui/PageHeader'
import { Properties, Section } from '@/ui/Section'
import { StatusBadge } from '@/ui/Status'
import { t } from '@/i18n'

const mono = (v?: string) => (v ? <span className="font-mono">{v}</span> : undefined)

export function GeneralSettings() {
  const settings = useQuery({ queryKey: ['settings'], queryFn: ({ signal }) => api.get<Settings>('/api/v1/settings', signal) })
  return (
    <>
      <PageBody>
        <p className="text-muted">{t("These come from the manager's flags. Change them in the deployment and restart k12r.")}</p>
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
            <p className="text-muted">
              {t('Single sign-on is configured in')} <Link className="text-accent hover:underline" to="/settings/sso">{t('Single sign-on')}</Link>.
            </p>
          </>
        )}
      </PageBody>
    </>
  )
}
