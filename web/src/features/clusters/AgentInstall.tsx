import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { api, ApiError, enc } from '@/lib/api'
import { downloadText } from '@/lib/download'
import type { AgentInstall as Install } from '@/lib/types'
import { Button } from '@/ui/Button'
import { CodeBlock } from '@/ui/CodeBlock'
import { ErrorBanner } from '@/ui/ErrorBanner'
import { Loading } from '@/ui/Loading'
import { Section } from '@/ui/Section'
import { agentCommands } from './agent'
import { t } from '@/i18n'

export function AgentInstall({ cluster }: { cluster: string }) {
  const [shown, setShown] = useState(false)
  const install = useQuery({
    queryKey: ['agent', cluster],
    queryFn: () => api.get<Install>(`/api/v1/clusters/${enc(cluster)}/agent`),
    enabled: shown,
    staleTime: 0,
    gcTime: 0,
    // The controller creates the token a moment after the cluster.
    retry: (n, e) => e instanceof ApiError && e.code === 'token_pending' && n < 10,
    retryDelay: 2000,
  })
  const description = 'The agent runs inside the cluster and connects out to k12r; the cluster needs no inbound access.'

  if (!shown) {
    return (
      <Section title={t('Install the agent')} description={description}>
        <p className="text-muted">{t("Showing the command reveals the cluster's agent token. Viewing it is recorded in the audit log.")}</p>
        <div>
          <Button variant="primary" onClick={() => setShown(true)}>
            {t('Show install command')}
          </Button>
        </div>
      </Section>
    )
  }
  if (install.isPending) return <Loading label={t('Fetching the agent token…')} />
  if (install.isError) return <ErrorBanner error={install.error} onRetry={() => void install.refetch()} />

  const commands = agentCommands(install.data)
  return (
    <Section title={t('Install the agent')} description={description}>
      <ol className="flex list-decimal flex-col gap-4 pl-5 marker:text-muted">
        <li>
          <p className="mb-2">{t('Download the k12r CA certificate.')}</p>
          <Button onClick={() => downloadText('k12r-ca.crt', install.data.caCert, 'application/x-pem-file')}>{t('Download k12r-ca.crt')}</Button>
        </li>
        <li>
          <p className="mb-2">
            {t('With kubectl pointing at the cluster, run this with Helm from a checkout of the k12r repository (the chart path is relative to it until the charts are published), in the folder with')}{' '}
            <code className="font-mono">k12r-ca.crt</code>:
          </p>
          <CodeBlock copy={commands}>{commands}</CodeBlock>
        </li>
        <li>{t('The cluster shows Connected here once the agent reaches k12r.')}</li>
      </ol>
    </Section>
  )
}
