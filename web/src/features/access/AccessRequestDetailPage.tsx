import { useState, type ReactNode } from 'react'
import { Link, useParams } from 'react-router'
import { useAccessRequest, useDecide, type Verb } from '@/lib/accessrequests'
import { enc } from '@/lib/api'
import { canRead, useCurrentUser } from '@/lib/auth'
import { prettyDuration } from '@/lib/duration'
import { formatRelative, formatTimestamp } from '@/lib/time'
import { Button } from '@/ui/Button'
import { ErrorBanner } from '@/ui/ErrorBanner'
import { Loading } from '@/ui/Loading'
import { PageBody, PageHeader } from '@/ui/PageHeader'
import { Properties, Section } from '@/ui/Section'
import { requestTone, StatusBadge } from '@/ui/Status'
import { useToast } from '@/ui/Toast'
import { DecisionDialog } from './DecisionDialog'
import { TagList } from './TagList'
import { t } from '@/i18n'

export function AccessRequestDetailPage() {
  const { name = '' } = useParams()
  const me = useCurrentUser()
  const toast = useToast()
  const req = useAccessRequest(name)
  const decisions = { approve: useDecide('approve'), deny: useDecide('deny'), revoke: useDecide('revoke') }
  const [dialog, setDialog] = useState<Verb | null>(null)

  if (req.isPending) return <Loading />
  if (req.isError) return <PageBody><ErrorBanner error={req.error} onRetry={() => void req.refetch()} /></PageBody>
  const r = req.data
  const cancelling = r.user === me.username && r.state === 'Pending'
  const where = r.clusters.join(', ') || t('no clusters')

  const decide = (verb: Verb, text: string) => (comment: string) =>
    decisions[verb].mutateAsync({ name: r.name, comment }).then(() => toast({ tone: 'ok', text }))

  const details: ([string, ReactNode] | false)[] = [
    [
      t('Permission'),
      canRead(me) ? (
        <Link to={`/permissions/${enc(r.rolePermission)}`} className="font-mono text-accent hover:underline">{r.rolePermission}</Link>
      ) : (
        <span className="font-mono">{r.rolePermission}</span>
      ),
    ],
    [t('Clusters'), <TagList key="c" items={r.clusters} />],
    [t('Requested by'), <span key="u" className="font-mono">{r.user}</span>],
    [t('For'), prettyDuration(r.duration)],
    [t('Reason'), <span key="r" className="whitespace-pre-wrap">{r.reason}</span>],
    [t('Requested'), formatTimestamp(r.createdAt)],
    [
      t('State'),
      <span key="s" className="flex flex-col gap-0.5">
        <StatusBadge tone={requestTone(r.state)}>{r.state}</StatusBadge>
        {r.message && <span className="text-xs text-muted">{r.message}</span>}
      </span>,
    ],
  ]
  const decision: ([string, ReactNode] | false)[] = [
    [t('Decided by'), <span key="b" className="font-mono">{r.reviewedBy}</span>],
    [t('Decided'), formatTimestamp(r.reviewedAt)],
    [t('Comment'), r.reviewComment || '—'],
    !!r.expiresAt && ['Access ends', `${formatTimestamp(r.expiresAt)} (${formatRelative(r.expiresAt)})`],
  ]
  const only = (xs: ([string, ReactNode] | false)[]) => xs.filter((x): x is [string, ReactNode] => !!x)

  return (
    <>
      <PageHeader
        title={t('Access to {rolePermission}', { rolePermission: r.rolePermission })}
        context={t('Requested by {user} {v1}', { user: r.user, v1: formatRelative(r.createdAt) })}
        back={{ to: '/access', label: t('Access requests') }}
        actions={
          <>
            {r.canReview && <Button variant="primary" onClick={() => setDialog('approve')}>{t('Approve')}</Button>}
            {r.canReview && <Button onClick={() => setDialog('deny')}>{t('Deny')}</Button>}
            {r.canRevoke && (
              <Button variant="danger" onClick={() => setDialog('revoke')}>{cancelling ? t('Cancel request') : t('Revoke access')}</Button>
            )}
          </>
        }
      />
      <PageBody>
        <Section title={t('Request')}>
          <Properties items={only(details)} />
        </Section>
        {r.reviewedBy && (
          <Section title={t('Decision')}>
            <Properties items={only(decision)} />
          </Section>
        )}
      </PageBody>

      <DecisionDialog
        open={dialog === 'approve'}
        onOpenChange={(o) => !o && setDialog(null)}
        title={t('Approve access for {user}', { user: r.user })}
        intro={t('{user} gets {rolePermission} on {where} for {duration}, starting now.', { user: r.user, rolePermission: r.rolePermission, where, duration: prettyDuration(r.duration) })}
        actionLabel={t('Approve')}
        onSubmit={decide('approve', t("Approved {user}'s access to {rolePermission}", { user: r.user, rolePermission: r.rolePermission }))}
      />
      <DecisionDialog
        open={dialog === 'deny'}
        onOpenChange={(o) => !o && setDialog(null)}
        title={t('Deny request')}
        intro={`${r.user} sees your comment and can ask again.`}
        actionLabel={t('Deny')}
        requiredMessage={t('Say why you are denying so the requester knows what to do next')}
        onSubmit={decide('deny', t("Denied {user}'s access to {rolePermission}", { user: r.user, rolePermission: r.rolePermission }))}
      />
      <DecisionDialog
        open={dialog === 'revoke'}
        onOpenChange={(o) => !o && setDialog(null)}
        title={cancelling ? t('Cancel request') : t('Revoke access')}
        intro={cancelling ? t('The request is withdrawn and nobody has to review it.') : `${r.user} loses ${r.rolePermission} immediately.`}
        actionLabel={cancelling ? t('Cancel request') : t('Revoke access')}
        variant="danger"
        onSubmit={decide('revoke', cancelling ? t('Cancelled your request for {rolePermission}', { rolePermission: r.rolePermission }) : t("Revoked {user}'s access to {rolePermission}", { user: r.user, rolePermission: r.rolePermission }))}
      />
    </>
  )
}
