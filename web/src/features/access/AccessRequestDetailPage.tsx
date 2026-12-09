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
  const where = r.clusters.join(', ') || 'no clusters'

  const decide = (verb: Verb, text: string) => (comment: string) =>
    decisions[verb].mutateAsync({ name: r.name, comment }).then(() => toast({ tone: 'ok', text }))

  const details: ([string, ReactNode] | false)[] = [
    [
      'Permission',
      canRead(me) ? (
        <Link to={`/permissions/${enc(r.rolePermission)}`} className="font-mono text-accent hover:underline">{r.rolePermission}</Link>
      ) : (
        <span className="font-mono">{r.rolePermission}</span>
      ),
    ],
    ['Clusters', <TagList key="c" items={r.clusters} />],
    ['Requested by', <span key="u" className="font-mono">{r.user}</span>],
    ['For', prettyDuration(r.duration)],
    ['Reason', <span key="r" className="whitespace-pre-wrap">{r.reason}</span>],
    ['Requested', formatTimestamp(r.createdAt)],
    [
      'State',
      <span key="s" className="flex flex-col gap-0.5">
        <StatusBadge tone={requestTone(r.state)}>{r.state}</StatusBadge>
        {r.message && <span className="text-xs text-muted">{r.message}</span>}
      </span>,
    ],
  ]
  const decision: ([string, ReactNode] | false)[] = [
    ['Decided by', <span key="b" className="font-mono">{r.reviewedBy}</span>],
    ['Decided', formatTimestamp(r.reviewedAt)],
    ['Comment', r.reviewComment || '—'],
    !!r.expiresAt && ['Access ends', `${formatTimestamp(r.expiresAt)} (${formatRelative(r.expiresAt)})`],
  ]
  const only = (xs: ([string, ReactNode] | false)[]) => xs.filter((x): x is [string, ReactNode] => !!x)

  return (
    <>
      <PageHeader
        title={`Access to ${r.rolePermission}`}
        context={`Requested by ${r.user} ${formatRelative(r.createdAt)}`}
        back={{ to: '/access', label: 'Access requests' }}
        actions={
          <>
            {r.canReview && <Button variant="primary" onClick={() => setDialog('approve')}>Approve</Button>}
            {r.canReview && <Button onClick={() => setDialog('deny')}>Deny</Button>}
            {r.canRevoke && (
              <Button variant="danger" onClick={() => setDialog('revoke')}>{cancelling ? 'Cancel request' : 'Revoke access'}</Button>
            )}
          </>
        }
      />
      <PageBody>
        <Section title="Request">
          <Properties items={only(details)} />
        </Section>
        {r.reviewedBy && (
          <Section title="Decision">
            <Properties items={only(decision)} />
          </Section>
        )}
      </PageBody>

      <DecisionDialog
        open={dialog === 'approve'}
        onOpenChange={(o) => !o && setDialog(null)}
        title={`Approve access for ${r.user}`}
        intro={`${r.user} gets ${r.rolePermission} on ${where} for ${prettyDuration(r.duration)}, starting now.`}
        actionLabel="Approve"
        onSubmit={decide('approve', `Approved ${r.user}'s access to ${r.rolePermission}`)}
      />
      <DecisionDialog
        open={dialog === 'deny'}
        onOpenChange={(o) => !o && setDialog(null)}
        title="Deny request"
        intro={`${r.user} sees your comment and can ask again.`}
        actionLabel="Deny"
        requiredMessage="Say why you are denying so the requester knows what to do next"
        onSubmit={decide('deny', `Denied ${r.user}'s access to ${r.rolePermission}`)}
      />
      <DecisionDialog
        open={dialog === 'revoke'}
        onOpenChange={(o) => !o && setDialog(null)}
        title={cancelling ? 'Cancel request' : 'Revoke access'}
        intro={cancelling ? 'The request is withdrawn and nobody has to review it.' : `${r.user} loses ${r.rolePermission} immediately.`}
        actionLabel={cancelling ? 'Cancel request' : 'Revoke access'}
        variant="danger"
        onSubmit={decide('revoke', cancelling ? `Cancelled your request for ${r.rolePermission}` : `Revoked ${r.user}'s access to ${r.rolePermission}`)}
      />
    </>
  )
}
