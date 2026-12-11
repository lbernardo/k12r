import { useCurrentUser } from '@/lib/auth'
import { useClusters } from '@/lib/resources'
import { CodeBlock } from '@/ui/CodeBlock'
import { PageBody, PageHeader } from '@/ui/PageHeader'
import { Properties, Section } from '@/ui/Section'
import { Tag } from '@/ui/Status'
import { KubeconfigButton } from '@/features/kubeconfig/KubeconfigButton'
import { providerLabel } from '@/features/users/UsersPage'
import { MfaSection } from './MfaSection'
import { PasswordSection } from './PasswordSection'
import { SessionsSection } from './SessionsSection'
import { t } from '@/i18n'

export function ProfilePage() {
  const me = useCurrentUser()
  const clusters = useClusters()
  const tags = (xs: string[]) => (xs.length ? <span className="flex flex-wrap gap-1">{xs.map((x) => <Tag key={x}>{x}</Tag>)}</span> : t('None'))
  const local = me.authProvider === 'local'
  return (
    <>
      <PageHeader title={t('Your profile')} context={<span className="font-mono">{me.username}</span>} />
      <PageBody>
        <Properties
          items={[
            [t('Email'), me.email],
            [t('Display name'), me.displayName],
            [t('Sign-in'), providerLabel(me.authProvider)],
            [t('Roles'), tags(me.roles)],
            [t('Groups'), tags(me.groups)],
          ]}
        />
        <Section
          title={t('kubectl access')}
          description={t('A kubeconfig with a short-lived certificate for every cluster you can reach. Download a new one when it expires, or let the CLI renew it.')}
          actions={<KubeconfigButton clusters={clusters.data ?? []} />}
        >
          <CodeBlock copy={`k12r login --server ${window.location.origin}`}>{`k12r login --server ${window.location.origin}`}</CodeBlock>
        </Section>
        {local && <PasswordSection me={me} />}
        {local && <MfaSection me={me} />}
        <SessionsSection />
      </PageBody>
    </>
  )
}
