import { useState } from 'react'
import { Link, useSearchParams } from 'react-router'
import { enc } from '@/lib/api'
import { canRead, useCurrentUser } from '@/lib/auth'
import { useAccessRequests, usePendingReviews, type Scope } from '@/lib/accessrequests'
import { prettyDuration } from '@/lib/duration'
import { formatRelative } from '@/lib/time'
import type { AccessRequest } from '@/lib/types'
import { buttonClass } from '@/ui/Button'
import { DataTable, type Column } from '@/ui/DataTable'
import { EmptyState } from '@/ui/EmptyState'
import { ErrorBanner } from '@/ui/ErrorBanner'
import { Select } from '@/ui/Field'
import { Loading } from '@/ui/Loading'
import { PageBody, PageHeader } from '@/ui/PageHeader'
import { requestTone, StatusBadge } from '@/ui/Status'
import { Tab, TabList, TabPanel, Tabs } from '@/ui/Tabs'
import { msg, t } from '@/i18n'

const states = ['Pending', 'Approved', 'Denied', 'Expired', 'Revoked']

export function AccessRequestsPage() {
  const me = useCurrentUser()
  const reader = canRead(me)
  const [params, setParams] = useSearchParams()
  const asked = params.get('tab')
  const tab: Scope = asked === 'review' || (asked === 'all' && reader) ? asked : 'mine'
  const pending = usePendingReviews()
  return (
    <>
      <PageHeader
        title={t('Access requests')}
        context={t('Ask for temporary access to a permission and review the requests you approve.')}
        actions={<Link to="/access/new" className={buttonClass('primary')}>{t('Request access')}</Link>}
      />
      <PageBody>
        <Tabs value={tab} onValueChange={(v) => setParams(v === 'mine' ? {} : { tab: v }, { replace: true })}>
          <TabList label={t('Access requests')}>
            <Tab value="mine">{t('My requests')}</Tab>
            <Tab value="review">{pending > 0 ? t('To review ({count})', { count: pending }) : t('To review')}</Tab>
            {reader && <Tab value="all">{t('All requests')}</Tab>}
          </TabList>
          <TabPanel value="mine"><RequestsTable scope="mine" /></TabPanel>
          <TabPanel value="review"><RequestsTable scope="review" /></TabPanel>
          {reader && <TabPanel value="all"><RequestsTable scope="all" /></TabPanel>}
        </Tabs>
      </PageBody>
    </>
  )
}

const empty: Record<Scope, { title: string; body: string }> = {
  mine: { title: msg("You haven't requested access yet"), body: msg("When you need a permission you don't have, request it here and an approver will review it.") },
  review: { title: msg('Nothing to review'), body: msg('Requests for the permissions you approve appear here.') },
  all: { title: msg('No requests yet'), body: msg('Every access request on the platform appears here.') },
}

function RequestsTable({ scope }: { scope: Scope }) {
  const [state, setState] = useState(scope === 'review' ? 'Pending' : '')
  const list = useAccessRequests(scope, { state })
  const columns: Column<AccessRequest>[] = [
    {
      key: 'permission',
      header: t('Permission'),
      cell: (r) => (
        <span className="flex flex-col leading-tight">
          <span className="font-mono">{r.rolePermission}</span>
          <span className="text-xs text-muted">{r.clusters.join(', ') || t('no clusters')}</span>
        </span>
      ),
    },
    ...(scope === 'mine' ? [] : [{ key: 'user', header: t('Requested by'), cell: (r: AccessRequest) => <span className="font-mono">{r.user}</span> }]),
    { key: 'duration', header: t('For'), cell: (r) => prettyDuration(r.duration) },
    { key: 'reason', header: t('Reason'), cell: (r) => <span className="block max-w-xs truncate" title={r.reason}>{r.reason}</span> },
    { key: 'state', header: t('State'), cell: (r) => <StatusBadge tone={requestTone(r.state)}>{r.state}</StatusBadge> },
    { key: 'asked', header: t('Requested'), cell: (r) => formatRelative(r.createdAt) },
    { key: 'ends', header: t('Access ends'), cell: (r) => (r.state === 'Approved' ? formatRelative(r.expiresAt) : '—') },
  ]
  return (
    <div className="flex flex-col gap-3">
      <label className="flex items-center gap-2 text-xs text-muted">
        {t('State')}
        <Select aria-label={t('State')} className="w-40" value={state} onChange={(e) => setState(e.target.value)}>
          <option value="">{t('All states')}</option>
          {states.map((s) => <option key={s} value={s}>{s}</option>)}
        </Select>
      </label>
      {list.isPending && <Loading />}
      {list.isError && <ErrorBanner error={list.error} onRetry={() => void list.refetch()} />}
      {list.data && (
        <DataTable
          caption={t('Access requests')}
          columns={columns}
          rows={list.data}
          rowKey={(r) => r.name}
          rowHref={(r) => `/access/${enc(r.name)}`}
          empty={
            <EmptyState
              title={state ? t('No {state} requests', { state: t(state).toLowerCase() }) : t(empty[scope].title)}
              body={state ? t('Choose another state to see more.') : t(empty[scope].body)}
              action={scope === 'mine' && !state ? <Link to="/access/new" className={buttonClass('secondary')}>{t('Request access')}</Link> : undefined}
            />
          }
        />
      )}
    </div>
  )
}
