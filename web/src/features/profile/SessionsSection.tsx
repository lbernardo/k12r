import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { api, enc } from '@/lib/api'
import { formatRelative, formatTimestamp } from '@/lib/time'
import type { List, Session } from '@/lib/types'
import { Button } from '@/ui/Button'
import { DataTable } from '@/ui/DataTable'
import { ErrorBanner } from '@/ui/ErrorBanner'
import { Loading } from '@/ui/Loading'
import { Section } from '@/ui/Section'
import { StatusBadge } from '@/ui/Status'
import { t } from '@/i18n'

const browsers: [RegExp, string][] = [[/Edg\//, 'Edge'], [/Firefox\//, 'Firefox'], [/Chrome\//, 'Chrome'], [/Safari\//, 'Safari']]
const systems: [RegExp, string][] = [[/iPhone|iPad/, 'iOS'], [/Android/, 'Android'], [/Mac OS X|Macintosh/, 'macOS'], [/Windows/, 'Windows'], [/Linux/, 'Linux']]

export function describeAgent(ua: string): string {
  const browser = browsers.find(([re]) => re.test(ua))?.[1]
  const system = systems.find(([re]) => re.test(ua))?.[1]
  if (!browser) return ua || t('Unknown device')
  return system ? t('{browser} on {system}', { browser, system }) : browser
}

const sessionsKey = ['me', 'sessions'] as const

export function SessionsSection() {
  const qc = useQueryClient()
  const sessions = useQuery({
    queryKey: sessionsKey,
    queryFn: ({ signal }) => api.get<List<Session>>('/api/v1/me/sessions', signal).then((l) => l.items),
  })
  const revoke = useMutation({
    mutationFn: (id: string) => api.del(`/api/v1/me/sessions/${enc(id)}`),
    onSuccess: () => qc.invalidateQueries({ queryKey: sessionsKey }),
  })
  return (
    <Section title={t('Sessions')} description={t('Where you are signed in to the console. kubectl uses certificates, not these sessions.')}>
      {sessions.isPending && <Loading />}
      {sessions.isError && <ErrorBanner error={sessions.error} onRetry={() => void sessions.refetch()} />}
      {revoke.isError && <ErrorBanner error={revoke.error} />}
      {sessions.data && (
        <DataTable
          caption={t('Your sessions')}
          columns={[
            {
              key: 'device',
              header: t('Device'),
              cell: (s) => (
                <span className="flex items-center gap-2" title={s.userAgent}>
                  {describeAgent(s.userAgent)}
                  {s.current && <StatusBadge tone="accent">{t('This session')}</StatusBadge>}
                </span>
              ),
            },
            { key: 'ip', header: t('IP address'), cell: (s) => <span className="font-mono">{s.sourceIP}</span> },
            { key: 'since', header: t('Signed in'), cell: (s) => <time title={formatTimestamp(s.createdAt)}>{formatRelative(s.createdAt)}</time> },
            { key: 'seen', header: t('Last active'), cell: (s) => formatRelative(s.lastSeenAt) },
            { key: 'expires', header: t('Expires'), cell: (s) => formatRelative(s.expiresAt) },
            {
              key: 'actions',
              header: '',
              className: 'text-right',
              cell: (s) =>
                !s.current && (
                  <Button size="sm" aria-label={t('Sign out {v1}', { v1: describeAgent(s.userAgent) })} disabled={revoke.isPending} onClick={() => revoke.mutate(s.id)}>
                    {t('Sign out')}
                  </Button>
                ),
            },
          ]}
          rows={sessions.data}
          rowKey={(s) => s.id}
        />
      )}
    </Section>
  )
}
