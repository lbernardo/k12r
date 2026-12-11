import { useEffect, useId, useState, type FormEvent } from 'react'
import { Button } from '@/ui/Button'
import { ConfirmDialog } from '@/ui/ConfirmDialog'
import { CopyButton } from '@/ui/CopyButton'
import { DataTable } from '@/ui/DataTable'
import { Dialog } from '@/ui/Dialog'
import { EmptyState } from '@/ui/EmptyState'
import { ErrorBanner } from '@/ui/ErrorBanner'
import { Checkbox, Field, Input, Select } from '@/ui/Field'
import { Loading } from '@/ui/Loading'
import { PageBody } from '@/ui/PageHeader'
import { Section } from '@/ui/Section'
import { StatusBadge, Tag } from '@/ui/Status'
import { useToast } from '@/ui/Toast'
import { ApiError } from '@/lib/api'
import {
  eventLabels, kindLabels, useChannels, useDeleteChannel, useSaveChannel, useTestChannel,
  type ChannelInput, type ChannelKind, type NotificationChannel, type SavedChannel,
} from '@/lib/notifications'
import { formatRelative } from '@/lib/time'
import { t } from '@/i18n'

const kinds = Object.keys(kindLabels) as ChannelKind[]
const secretUrlKinds: ChannelKind[] = ['slack', 'teams', 'discord']

export function NotificationsSettings() {
  const channels = useChannels()
  const remove = useDeleteChannel()
  const test = useTestChannel()
  const toast = useToast()
  const [editing, setEditing] = useState<NotificationChannel | 'new' | null>(null)
  const [deleting, setDeleting] = useState<NotificationChannel | null>(null)
  const [revealed, setRevealed] = useState<string | null>(null)
  const save = useSaveChannel()

  async function sendTest(c: NotificationChannel) {
    try {
      await test.mutateAsync(c.id)
      toast({ tone: 'ok', text: t('Test sent to {name}.', { name: c.name }) })
    } catch (e) {
      toast({ tone: 'danger', text: e instanceof ApiError ? e.message : t('The test failed.') })
    }
  }

  return (
    <PageBody>
      <Section
        title={t('Notifications')}
        description={t('Tell approvers and requesters when an access request is created, decided, revoked or expires. Secrets are stored encrypted and are never shown again.')}
        actions={<Button variant="primary" onClick={() => setEditing('new')}>{t('Add channel')}</Button>}
      >
        {channels.isPending && <Loading />}
        {channels.isError && <ErrorBanner error={channels.error} onRetry={() => void channels.refetch()} />}
        {channels.data && (
          <DataTable
            caption={t('Notification channels')}
            rows={channels.data.items}
            rowKey={(c) => c.id}
            empty={<EmptyState title={t('No channels yet')} body={t('Add a webhook, Slack, Teams, Discord or e-mail channel to start sending notifications.')} />}
            columns={[
              { key: 'name', header: 'Name', cell: (c) => <span className="font-medium">{c.name}</span> },
              { key: 'kind', header: 'Type', cell: (c) => t(kindLabels[c.kind]) },
              {
                key: 'events', header: 'Events',
                cell: (c) => <span className="flex flex-wrap gap-1">{c.events.map((e) => <Tag key={e}>{t(eventLabels[e] ?? e)}</Tag>)}</span>,
              },
              { key: 'status', header: 'Last delivery', cell: (c) => <Delivery c={c} /> },
              {
                key: 'actions', header: 'Actions', className: 'text-right',
                cell: (c) => (
                  <span className="flex justify-end gap-1.5">
                    <Button size="sm" onClick={() => void sendTest(c)} disabled={test.isPending}>{t('Send test')}</Button>
                    <Button size="sm" onClick={() => setEditing(c)} aria-label={t('Edit {name}', { name: c.name })}>{t('Edit')}</Button>
                    <Button size="sm" variant="ghost" onClick={() => setDeleting(c)} aria-label={t('Delete {name}', { name: c.name })}>{t('Delete')}</Button>
                  </span>
                ),
              },
            ]}
          />
        )}
      </Section>

      <ChannelDialog
        key={editing === 'new' ? 'new' : editing?.id ?? 'closed'}
        channel={editing}
        saveFn={save}
        onClose={() => setEditing(null)}
        onSaved={(s) => {
          setEditing(null)
          if (s.generatedSecret) setRevealed(s.generatedSecret)
        }}
      />
      <ConfirmDialog
        open={deleting !== null}
        onOpenChange={(o) => !o && setDeleting(null)}
        title={t('Delete channel')}
        body={t('{name} will stop receiving notifications. This cannot be undone.', { name: deleting?.name ?? '' })}
        actionLabel={t('Delete')}
        onConfirm={() => remove.mutateAsync(deleting!.id)}
      />
      <Dialog
        open={revealed !== null}
        onOpenChange={(o) => !o && setRevealed(null)}
        title={t('Signing secret')}
        description={t('Copy it now: it is not shown again. Receivers use it to verify the X-K12R-Signature header (HMAC-SHA256).')}
        footer={<Button variant="primary" onClick={() => setRevealed(null)}>{t('Done')}</Button>}
      >
        <div className="flex items-center gap-2">
          <code className="min-w-0 flex-1 break-all font-mono text-ink">{revealed}</code>
          {revealed && <CopyButton text={revealed} />}
        </div>
      </Dialog>
    </PageBody>
  )
}

function Delivery({ c }: { c: NotificationChannel }) {
  if (!c.enabled) return <StatusBadge tone="idle">Disabled</StatusBadge>
  if (c.lastOK === undefined) return <span className="text-muted">{t('Nothing sent yet')}</span>
  return (
    <span className="flex flex-col">
      {c.lastOK ? <StatusBadge tone="ok">Delivered</StatusBadge> : <StatusBadge tone="danger">Failed</StatusBadge>}
      <span className="text-xs text-muted" title={c.lastError}>
        {formatRelative(c.lastAttemptAt)}
        {!c.lastOK && c.lastError ? ` · ${c.lastError}` : ''}
      </span>
    </span>
  )
}

interface FormState {
  name: string
  kind: ChannelKind
  enabled: boolean
  events: string[]
  url: string
  secret: string
  allowPrivate: boolean
  host: string
  port: string
  tls: string
  username: string
  password: string
  from: string
  to: string
  rotate: boolean
}

function initial(c: NotificationChannel | 'new' | null): FormState {
  const base: FormState = {
    name: '', kind: 'slack', enabled: true, events: ['request.created'], url: '', secret: '', allowPrivate: false,
    host: '', port: '', tls: 'starttls', username: '', password: '', from: '', to: '', rotate: false,
  }
  if (c === null || c === 'new') return base
  return {
    ...base, name: c.name, kind: c.kind, enabled: c.enabled, events: c.events, url: c.url ?? '', allowPrivate: c.allowPrivate,
    host: c.host ?? '', port: c.port ? String(c.port) : '', tls: c.tls || 'starttls', username: c.username ?? '', from: c.from ?? '', to: (c.to ?? []).join(', '),
  }
}

function ChannelDialog({ channel, saveFn, onClose, onSaved }: {
  channel: NotificationChannel | 'new' | null
  saveFn: ReturnType<typeof useSaveChannel>
  onClose: () => void
  onSaved: (s: SavedChannel) => void
}) {
  const id = useId()
  const existing = channel !== null && channel !== 'new' ? channel : null
  const [f, setF] = useState<FormState>(() => initial(channel))
  const [error, setError] = useState<unknown>(null)
  const [busy, setBusy] = useState(false)
  useEffect(() => {
    setF(initial(channel))
    setError(null)
  }, [channel])
  const set = <K extends keyof FormState>(k: K, v: FormState[K]) => setF((s) => ({ ...s, [k]: v }))
  const field = (name: string) => (error instanceof ApiError ? error.field(name) : undefined)
  const toggleEvent = (e: string) => set('events', f.events.includes(e) ? f.events.filter((x) => x !== e) : [...f.events, e])
  const secretKept = (k: string) => existing?.secretsSet.includes(k) ?? false

  async function submit(ev: FormEvent) {
    ev.preventDefault()
    if (busy) return
    const body: ChannelInput = { name: f.name, kind: f.kind, enabled: f.enabled, events: f.events, allowPrivate: f.allowPrivate }
    if (f.kind === 'webhook' || secretUrlKinds.includes(f.kind)) body.url = f.url
    if (f.kind === 'webhook') {
      body.secret = f.secret
      body.rotateSecret = f.rotate
    }
    if (f.kind === 'email') {
      Object.assign(body, {
        host: f.host, port: f.port ? Number(f.port) : 0, tls: f.tls, username: f.username, password: f.password, from: f.from,
        to: f.to.split(/[\s,;]+/).filter(Boolean),
      })
    }
    setBusy(true)
    setError(null)
    try {
      const saved = await saveFn.mutateAsync(body)
      onSaved(saved)
    } catch (e) {
      setError(e)
    } finally {
      setBusy(false)
    }
  }

  const kindIsUrl = f.kind === 'webhook' || secretUrlKinds.includes(f.kind)
  return (
    <Dialog
      open={channel !== null}
      onOpenChange={(o) => !o && onClose()}
      wide
      title={existing ? t('Edit channel') : t('Add channel')}
      footer={
        <>
          <Button variant="ghost" onClick={onClose}>{t('Cancel')}</Button>
          <Button type="submit" form={`${id}-form`} variant="primary" disabled={busy}>{busy ? t('Working…') : t('Save')}</Button>
        </>
      }
    >
      <form id={`${id}-form`} onSubmit={submit} noValidate className="flex flex-col gap-4">
        <div className="grid grid-cols-2 gap-4">
          <Field id={`${id}-name`} label={t('Name')} error={field('name')}>
            <Input id={`${id}-name`} value={f.name} maxLength={64} onChange={(e) => set('name', e.target.value)} aria-invalid={!!field('name')} />
          </Field>
          <Field id={`${id}-kind`} label={t('Type')}>
            <Select id={`${id}-kind`} value={f.kind} disabled={!!existing} onChange={(e) => set('kind', e.target.value as ChannelKind)}>
              {kinds.map((k) => <option key={k} value={k}>{t(kindLabels[k])}</option>)}
            </Select>
          </Field>
        </div>

        {kindIsUrl && (
          <Field
            id={`${id}-url`}
            label={f.kind === 'webhook' ? t('Webhook URL') : t('Incoming webhook URL')}
            error={field('url')}
            hint={secretUrlKinds.includes(f.kind) && secretKept('url') ? t('Stored. Leave empty to keep it, or paste a new URL to replace it.') : undefined}
          >
            <Input
              id={`${id}-url`} mono value={f.url} autoComplete="off" spellCheck={false}
              placeholder={secretUrlKinds.includes(f.kind) && secretKept('url') ? `https://${existing?.target ?? ''}/••••••` : 'https://'}
              onChange={(e) => set('url', e.target.value)} aria-invalid={!!field('url')}
            />
          </Field>
        )}

        {f.kind === 'webhook' && (
          <Field
            id={`${id}-secret`}
            label={t('Signing secret')}
            error={field('secret')}
            hint={existing ? t('Stored. Leave empty to keep it.') : t('Leave empty to generate one; it is shown once after saving.')}
          >
            <Input id={`${id}-secret`} type="password" autoComplete="new-password" value={f.secret} onChange={(e) => set('secret', e.target.value)} />
            {existing && <Checkbox className="mt-1" label={t('Generate a new secret')} checked={f.rotate} onChange={(e) => set('rotate', e.target.checked)} />}
          </Field>
        )}

        {f.kind === 'email' && (
          <>
            <div className="grid grid-cols-3 gap-4">
              <Field id={`${id}-host`} label={t('SMTP host')} error={field('host')}>
                <Input id={`${id}-host`} mono value={f.host} onChange={(e) => set('host', e.target.value)} aria-invalid={!!field('host')} />
              </Field>
              <Field id={`${id}-port`} label={t('Port')} error={field('port')} hint={t('Empty uses the default of the TLS mode.')}>
                <Input id={`${id}-port`} inputMode="numeric" value={f.port} onChange={(e) => set('port', e.target.value)} />
              </Field>
              <Field id={`${id}-tls`} label={t('Encryption')} error={field('tls')}>
                <Select id={`${id}-tls`} value={f.tls} onChange={(e) => set('tls', e.target.value)}>
                  <option value="starttls">STARTTLS</option>
                  <option value="tls">{t('TLS (implicit)')}</option>
                  <option value="none">{t('None')}</option>
                </Select>
              </Field>
            </div>
            <div className="grid grid-cols-2 gap-4">
              <Field id={`${id}-username`} label={t('User name')} error={field('username')}>
                <Input id={`${id}-username`} autoComplete="off" value={f.username} onChange={(e) => set('username', e.target.value)} />
              </Field>
              <Field id={`${id}-password`} label={t('Password')} hint={secretKept('password') ? t('Stored. Leave empty to keep it.') : undefined}>
                <Input id={`${id}-password`} type="password" autoComplete="new-password" value={f.password} onChange={(e) => set('password', e.target.value)} />
              </Field>
            </div>
            <Field id={`${id}-from`} label={t('From')} error={field('from')}>
              <Input id={`${id}-from`} value={f.from} placeholder="k12r@example.com" onChange={(e) => set('from', e.target.value)} aria-invalid={!!field('from')} />
            </Field>
            <Field
              id={`${id}-to`}
              label={t('Extra recipients')}
              error={field('to')}
              hint={t('Approvers hear about new requests and requesters about decisions, using the e-mail of their user. These addresses also receive every message.')}
            >
              <Input id={`${id}-to`} value={f.to} placeholder="security@example.com, ops@example.com" onChange={(e) => set('to', e.target.value)} />
            </Field>
          </>
        )}

        <fieldset className="flex flex-col gap-1.5">
          <legend className="mb-1 text-xs font-medium text-muted">{t('Events')}</legend>
          {Object.keys(eventLabels).filter((e) => e !== 'test').map((e) => (
            <Checkbox key={e} label={t(eventLabels[e]!)} checked={f.events.includes(e)} onChange={() => toggleEvent(e)} />
          ))}
          {field('events') && <p className="text-xs text-danger">{field('events')}</p>}
        </fieldset>

        <Checkbox
          label={t('Allow private network addresses')}
          hint={t('Turn on only if the destination is inside your network (10.x, 172.16–31.x, 192.168.x). Loopback and cloud metadata addresses are always refused.')}
          checked={f.allowPrivate}
          onChange={(e) => set('allowPrivate', e.target.checked)}
        />
        <Checkbox label={t('Enabled')} checked={f.enabled} onChange={(e) => set('enabled', e.target.checked)} />
        {error != null && !(error instanceof ApiError && error.causes.length > 0) && <ErrorBanner error={error} />}
      </form>
    </Dialog>
  )
}
