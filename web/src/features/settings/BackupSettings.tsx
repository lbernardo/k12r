import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useId, useState, type FormEvent, type ReactNode } from 'react'
import { api } from '@/lib/api'
import { formatTimestamp } from '@/lib/time'
import type { BackupObject, BackupResult, BackupSettings as Settings, BackupUpdate } from '@/lib/types'
import { Button } from '@/ui/Button'
import { ErrorBanner } from '@/ui/ErrorBanner'
import { Checkbox, Field, Input } from '@/ui/Field'
import { Loading } from '@/ui/Loading'
import { PageBody, PageHeader } from '@/ui/PageHeader'
import { Properties, Section } from '@/ui/Section'
import { StatusBadge } from '@/ui/Status'
import { useToast } from '@/ui/Toast'
import { t } from '@/i18n'

const PATH = '/api/v1/backup'
const mono = (v?: string) => (v ? <span className="font-mono">{v}</span> : undefined)

export function formatSize(n: number): string {
  if (n < 1024) return `${n} B`
  const units = ['KiB', 'MiB', 'GiB', 'TiB']
  let v = n
  let i = -1
  do {
    v /= 1024
    i++
  } while (v >= 1024 && i < units.length - 1)
  return `${v.toFixed(v >= 100 ? 0 : 1)} ${units[i]}`
}

// BackupPage is the stand-alone page; BackupSettings is its body, ready to be a Settings tab.
export function BackupPage() {
  return (
    <>
      <PageHeader title={t('Backup')} back={{ to: '/settings', label: 'Settings' }} />
      <BackupSettings />
    </>
  )
}

export function BackupSettings() {
  const current = useQuery({
    queryKey: ['settings', 'backup'],
    queryFn: ({ signal }) => api.get<Settings>(PATH, signal),
    refetchInterval: (q) => (q.state.data?.running ? 2000 : false),
  })
  const objects = useQuery({
    queryKey: ['settings', 'backup', 'objects', current.data?.lastResult?.time, current.data?.running],
    queryFn: ({ signal }) => api.get<BackupObject[]>(`${PATH}/objects`, signal),
    enabled: !!current.data && !!current.data.s3.bucket,
    retry: false,
  })
  return (
    <PageBody>
      {current.isPending && <Loading />}
      {current.isError && <ErrorBanner error={current.error} onRetry={() => void current.refetch()} />}
      {current.data && (
        <>
          <p className="max-w-prose text-muted">
            {t('Copies the database (audit, sessions) and the k12r resources, users’ credentials, the CA and agent tokens to S3 or an S3-compatible bucket. Off until you enable it.')}
          </p>
          {current.data.readOnly ? <ReadOnly s={current.data} /> : <BackupForm key={JSON.stringify(current.data.s3) + current.data.enabled} initial={current.data} />}
          <Last result={current.data.lastResult} running={current.data.running} />
          <Archives objects={objects.data} error={objects.error} />
        </>
      )}
    </PageBody>
  )
}

function ReadOnly({ s }: { s: Settings }) {
  return (
    <Section title={t('Configuration')} actions={<StatusBadge tone="accent">{t('Set by Helm')}</StatusBadge>}>
      <p className="max-w-prose text-muted">
        {t('This configuration comes from the deployment (Helm values or manager flags). To manage it here, set backup.enabled=false and restart k12r.')}
      </p>
      <Properties
        items={[
          [t('Schedule (UTC)'), mono(s.schedule)],
          [t('Backups kept'), String(s.retention)],
          [t('Endpoint'), mono(s.s3.endpoint || 'AWS S3')],
          [t('Bucket'), mono(s.s3.bucket)],
          [t('Prefix'), mono(s.s3.prefix)],
          [t('Encrypted with a passphrase'), s.passphraseSet ? t('Yes') : t('No')],
        ]}
      />
      <RunNow running={s.running} />
    </Section>
  )
}

function RunNow({ running }: { running: boolean }) {
  const qc = useQueryClient()
  const toast = useToast()
  const run = useMutation({
    mutationFn: () => api.post(`${PATH}/run`),
    onSuccess: async () => {
      toast({ tone: 'ok', text: t('Backup started') })
      await qc.invalidateQueries({ queryKey: ['settings', 'backup'] })
    },
  })
  return (
    <div className="flex flex-col gap-2">
      <div>
        <Button onClick={() => run.mutate()} disabled={run.isPending || running}>
          {running ? t('Backing up…') : t('Back up now')}
        </Button>
      </div>
      {run.isError && <ErrorBanner error={run.error} />}
    </div>
  )
}

function BackupForm({ initial }: { initial: Settings }) {
  const id = useId()
  const qc = useQueryClient()
  const toast = useToast()
  const [enabled, setEnabled] = useState(initial.enabled)
  const [schedule, setSchedule] = useState(initial.schedule || '0 3 * * *')
  const [retention, setRetention] = useState(String(initial.retention || 7))
  const [endpoint, setEndpoint] = useState(initial.s3.endpoint)
  const [region, setRegion] = useState(initial.s3.region)
  const [bucket, setBucket] = useState(initial.s3.bucket)
  const [prefix, setPrefix] = useState(initial.s3.prefix || 'k12r')
  const [pathStyle, setPathStyle] = useState(initial.s3.usePathStyle)
  const [accessKeyId, setAccessKeyId] = useState(initial.s3.accessKeyId)
  const [secret, setSecret] = useState('')
  const [passphrase, setPassphrase] = useState('')
  const [clearPassphrase, setClearPassphrase] = useState(false)
  const [tested, setTested] = useState(false)

  const body = (): BackupUpdate => ({
    enabled,
    schedule: schedule.trim(),
    retention: Number(retention),
    s3: { endpoint: endpoint.trim(), region: region.trim(), bucket: bucket.trim(), prefix: prefix.trim(), usePathStyle: pathStyle, accessKeyId: accessKeyId.trim() },
    secretAccessKey: secret || undefined,
    passphrase: passphrase || undefined,
    clearPassphrase: clearPassphrase || undefined,
  })
  const test = useMutation({ mutationFn: () => api.post(`${PATH}/test`, body()), onMutate: () => setTested(false), onSuccess: () => setTested(true) })
  const save = useMutation({
    mutationFn: () => api.put<Settings>(PATH, body()),
    onSuccess: async () => {
      setSecret('')
      setPassphrase('')
      await qc.invalidateQueries({ queryKey: ['settings', 'backup'] })
      toast({ tone: 'ok', text: t('Backup settings saved') })
    },
  })
  const submit = (e: FormEvent) => {
    e.preventDefault()
    save.mutate()
  }
  const failure = save.error ?? test.error

  return (
    <Section
      title={t('Configuration')}
      actions={enabled && initial.enabled ? <StatusBadge tone="ok">{t('Active')}</StatusBadge> : <StatusBadge tone="idle">{t('Off')}</StatusBadge>}
    >
      <form onSubmit={submit} noValidate className="flex max-w-xl flex-col gap-4">
        <Checkbox checked={enabled} onChange={(e) => setEnabled(e.target.checked)} label={t('Back up automatically')} />
        <Field id={`${id}-schedule`} label={t('Schedule (UTC)')} hint={t('Cron expression: minute hour day month weekday. 0 3 * * * is every day at 03:00.')}>
          <Input id={`${id}-schedule`} mono value={schedule} onChange={(e) => setSchedule(e.target.value)} />
        </Field>
        <Field id={`${id}-retention`} label={t('Backups kept')} hint={t('Older backups under the prefix are deleted after each successful backup.')}>
          <Input id={`${id}-retention`} type="number" min={1} max={365} value={retention} onChange={(e) => setRetention(e.target.value)} />
        </Field>
        <Field id={`${id}-endpoint`} label={t('Endpoint')} hint={t('Empty for AWS S3. For MinIO or R2: https://host:port')}>
          <Input id={`${id}-endpoint`} mono placeholder="https://minio.example.com:9000" value={endpoint} onChange={(e) => setEndpoint(e.target.value)} />
        </Field>
        <Field id={`${id}-region`} label={t('Region')}>
          <Input id={`${id}-region`} mono placeholder="us-east-1" value={region} onChange={(e) => setRegion(e.target.value)} />
        </Field>
        <Field id={`${id}-bucket`} label={t('Bucket')}>
          <Input id={`${id}-bucket`} mono value={bucket} onChange={(e) => setBucket(e.target.value)} />
        </Field>
        <Field id={`${id}-prefix`} label={t('Prefix')} hint={t('Backups live under this path. Only k12r backup files in it are ever deleted.')}>
          <Input id={`${id}-prefix`} mono value={prefix} onChange={(e) => setPrefix(e.target.value)} />
        </Field>
        <Checkbox checked={pathStyle} onChange={(e) => setPathStyle(e.target.checked)} label={t('Use path-style addressing')} hint={t('Needed by MinIO and most S3-compatible services.')} />
        <Field id={`${id}-akid`} label={t('Access key ID')}>
          <Input id={`${id}-akid`} mono autoComplete="off" value={accessKeyId} onChange={(e) => setAccessKeyId(e.target.value)} />
        </Field>
        <Field
          id={`${id}-secret`}
          label={t('Secret access key')}
          hint={initial.secretAccessKeySet ? t('A secret is stored. Leave this empty to keep it.') : t('Stored in a Kubernetes Secret. It is never shown again.')}
        >
          <Input id={`${id}-secret`} mono type="password" autoComplete="new-password" placeholder={initial.secretAccessKeySet ? '••••••••' : ''} value={secret} onChange={(e) => setSecret(e.target.value)} />
        </Field>
        <Field
          id={`${id}-pass`}
          label={t('Encryption passphrase (optional)')}
          hint={
            initial.passphraseSet
              ? t('A passphrase is stored. Leave this empty to keep it. Without it a backup cannot be restored.')
              : t('Backups hold password hashes and the CA key: encrypt them, or rely on bucket encryption and tight access.')
          }
        >
          <Input id={`${id}-pass`} type="password" autoComplete="new-password" placeholder={initial.passphraseSet ? '••••••••' : ''} value={passphrase} onChange={(e) => setPassphrase(e.target.value)} />
        </Field>
        {initial.passphraseSet && <Checkbox checked={clearPassphrase} onChange={(e) => setClearPassphrase(e.target.checked)} label={t('Stop encrypting new backups')} />}
        {failure && <ErrorBanner error={failure} />}
        {tested && (
          <p role="status" className="rounded border border-ok/40 bg-ok/5 px-3 py-2">
            {t('Connected. The bucket accepted a test object.')}
          </p>
        )}
        <div className="flex flex-wrap items-center gap-2">
          <Button type="submit" variant="primary" disabled={save.isPending}>
            {save.isPending ? t('Saving…') : t('Save')}
          </Button>
          <Button onClick={() => test.mutate()} disabled={test.isPending || !bucket.trim()}>
            {test.isPending ? t('Testing…') : t('Test connection')}
          </Button>
        </div>
      </form>
      <RunNow running={initial.running} />
    </Section>
  )
}

function Last({ result, running }: { result?: BackupResult; running: boolean }) {
  return (
    <Section title={t('Last backup')}>
      {running && <p>{t('A backup is running…')}</p>}
      {!result && !running && <p className="text-muted">{t('No backup has run yet.')}</p>}
      {result && (
        <Properties
          items={[
            [t('Result'), result.ok ? <StatusBadge tone="ok">{t('Completed')}</StatusBadge> : <StatusBadge tone="danger">{t('Failed')}</StatusBadge>],
            [t('When'), formatTimestamp(result.time)],
            [t('Started by'), result.trigger === 'manual' ? t('Manual request') : t('Schedule')],
            [t('Duration'), `${(result.durationMs / 1000).toFixed(1)} s`],
            ...(result.ok ? ([[t('File'), mono(result.key)], [t('Size'), formatSize(result.size ?? 0)]] as [string, ReactNode][]) : []),
            ...(result.error ? ([[t('Error'), result.error]] as [string, ReactNode][]) : []),
          ]}
        />
      )}
    </Section>
  )
}

function Archives({ objects, error }: { objects?: BackupObject[]; error: unknown }) {
  return (
    <Section title={t('Backups in the bucket')}>
      {error ? <ErrorBanner error={error} /> : null}
      {objects && objects.length === 0 && <p className="text-muted">{t('No backups found under the prefix.')}</p>}
      {objects && objects.length > 0 && (
        <table className="w-full border border-line bg-surface text-left">
          <thead className="text-xs text-muted">
            <tr>
              <th className="px-3 py-2 font-medium">{t('File')}</th>
              <th className="px-3 py-2 font-medium">{t('Date')}</th>
              <th className="px-3 py-2 font-medium">{t('Size')}</th>
              <th className="px-3 py-2 font-medium">{t('Status')}</th>
            </tr>
          </thead>
          <tbody>
            {objects.map((o) => (
              <tr key={o.key} className="border-t border-line">
                <td className="px-3 py-1.5 font-mono break-all">{o.key}</td>
                <td className="px-3 py-1.5">{formatTimestamp(o.createdAt)}</td>
                <td className="px-3 py-1.5">{formatSize(o.size)}</td>
                <td className="px-3 py-1.5">
                  <StatusBadge tone="ok">{o.encrypted ? t('Complete, encrypted') : t('Complete')}</StatusBadge>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
    </Section>
  )
}
