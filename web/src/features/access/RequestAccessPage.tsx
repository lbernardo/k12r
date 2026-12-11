import { useId, useState, type FormEvent } from 'react'
import { Link, useNavigate, useSearchParams } from 'react-router'
import { useCreateRequest, useRequestable } from '@/lib/accessrequests'
import { ApiError, enc } from '@/lib/api'
import { formatDuration, parseDuration, prettyDuration } from '@/lib/duration'
import type { RequestablePermission } from '@/lib/types'
import { Button, buttonClass } from '@/ui/Button'
import { EmptyState } from '@/ui/EmptyState'
import { ErrorBanner } from '@/ui/ErrorBanner'
import { Field, Input, Select, Textarea } from '@/ui/Field'
import { Loading } from '@/ui/Loading'
import { PageBody, PageHeader } from '@/ui/PageHeader'
import { Properties } from '@/ui/Section'
import { useToast } from '@/ui/Toast'
import { TagList } from './TagList'
import { msg, t } from '@/i18n'

const back = { to: '/access', label: msg('Access requests') }

export function RequestAccessPage() {
  const offers = useRequestable()
  return (
    <>
      <PageHeader title={t('Request access')} context={t('Ask for a permission for a limited time. An approver reviews it.')} back={back} />
      <PageBody>
        {offers.isPending && <Loading />}
        {offers.isError && <ErrorBanner error={offers.error} onRetry={() => void offers.refetch()} />}
        {offers.data && offers.data.length === 0 && (
          <EmptyState
            title={t('Nothing can be requested yet')}
            body={t('An administrator has to mark a permission as requestable before anyone can ask for it.')}
          />
        )}
        {offers.data && offers.data.length > 0 && <RequestForm offers={offers.data} />}
      </PageBody>
    </>
  )
}

function RequestForm({ offers }: { offers: RequestablePermission[] }) {
  const id = useId()
  const navigate = useNavigate()
  const toast = useToast()
  const [params] = useSearchParams()
  const create = useCreateRequest()
  const [permission, setPermission] = useState(offers.find((o) => o.name === params.get('permission'))?.name ?? offers[0]!.name)
  const [duration, setDuration] = useState('1h')
  const [reason, setReason] = useState('')
  const [errors, setErrors] = useState<{ duration?: string; reason?: string }>({})
  const selected = offers.find((o) => o.name === permission)
  const max = selected?.maxDuration ? parseDuration(selected.maxDuration) : null

  const submit = (e: FormEvent) => {
    e.preventDefault()
    if (!selected) return
    const ms = parseDuration(duration)
    const next: typeof errors = {}
    if (ms === null) next.duration = 'Enter a duration such as 30m, 2h or 1h30m'
    else if (max !== null && ms > max) next.duration = t('The longest request for {name} is {v1}', { name: selected.name, v1: formatDuration(max) })
    if (!reason.trim()) next.reason = 'Say why you need access so approvers can decide'
    setErrors(next)
    if (next.duration || next.reason || ms === null) return
    create
      .mutateAsync({ rolePermission: selected.name, duration: `${Math.round(ms / 1000)}s`, reason: reason.trim() })
      .then((saved) => {
        toast({ tone: 'ok', text: t('Requested {rolePermission}', { rolePermission: saved.rolePermission }) })
        navigate(`/access/${enc(saved.name)}`)
      }, () => undefined)
  }

  return (
    <form onSubmit={submit} noValidate className="flex max-w-xl flex-col gap-4">
      <Field id={`${id}-permission`} label={t('Permission')}>
        <Select id={`${id}-permission`} value={permission} onChange={(e) => setPermission(e.target.value)}>
          {offers.map((o) => <option key={o.name} value={o.name}>{o.name}</option>)}
        </Select>
      </Field>
      {selected && (
        <Properties
          items={[
            [t('What it allows'), selected.description || '—'],
            [t('Clusters'), <TagList key="c" items={selected.clusters} />],
            [t('Namespaces'), <TagList key="n" items={selected.namespaces} />],
            [t('Approvers'), <TagList key="a" items={selected.approvers} />],
            [t('Longest request'), selected.maxDuration ? prettyDuration(selected.maxDuration) : '—'],
          ]}
        />
      )}
      <Field
        id={`${id}-duration`}
        label={t('Duration')}
        hint={t('Examples: 30m, 2h, 1h30m. Access ends on its own when the time is up.')}
        error={errors.duration}
      >
        <Input
          id={`${id}-duration`}
          mono
          value={duration}
          onChange={(e) => setDuration(e.target.value)}
          aria-invalid={!!errors.duration}
          aria-describedby={errors.duration ? `${id}-duration-error` : `${id}-duration-hint`}
        />
      </Field>
      <Field id={`${id}-reason`} label={t('Reason')} hint={t('Approvers and the audit log see this. A ticket number helps.')} error={errors.reason}>
        <Textarea
          id={`${id}-reason`}
          value={reason}
          maxLength={500}
          onChange={(e) => setReason(e.target.value)}
          aria-invalid={!!errors.reason}
          aria-describedby={errors.reason ? `${id}-reason-error` : `${id}-reason-hint`}
        />
      </Field>
      {create.error && <ErrorBanner error={create.error instanceof ApiError ? create.error : new Error('The request could not be sent. Try again.')} />}
      <div className="flex gap-2">
        <Button type="submit" variant="primary" disabled={create.isPending}>{t('Request access')}</Button>
        <Link to="/access" className={buttonClass('ghost')}>{t('Cancel')}</Link>
      </div>
    </form>
  )
}
