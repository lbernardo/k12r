import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { Link, useNavigate, useParams } from 'react-router'
import { api, enc } from '@/lib/api'
import { isAdmin, useCurrentUser } from '@/lib/auth'
import { labelTags } from '@/lib/labels'
import { useObject, useRemove } from '@/lib/resources'
import type { RolePermission, RolePermissionPreview } from '@/lib/types'
import { prettyDuration } from '@/lib/duration'
import { Button, buttonClass } from '@/ui/Button'
import { ConfirmDialog } from '@/ui/ConfirmDialog'
import { ErrorBanner } from '@/ui/ErrorBanner'
import { Loading } from '@/ui/Loading'
import { PageBody, PageHeader } from '@/ui/PageHeader'
import { Properties, Section } from '@/ui/Section'
import { StatusBadge, Tag } from '@/ui/Status'
import { useToast } from '@/ui/Toast'
import { PreviewResult } from './PreviewResult'
import { ruleSummary } from './rules'
import { t } from '@/i18n'

export function PermissionDetailPage() {
  const { name = '' } = useParams()
  const me = useCurrentUser()
  const rp = useObject<RolePermission>('rolepermissions', name)
  const effect = useQuery({
    queryKey: ['preview', name, rp.data?.metadata.resourceVersion],
    queryFn: () => api.post<RolePermissionPreview>('/api/v1/rolepermissions/preview', { metadata: { name }, spec: rp.data!.spec }),
    enabled: !!rp.data,
  })
  const remove = useRemove('rolepermissions')
  const [deleting, setDeleting] = useState(false)
  const navigate = useNavigate()
  const toast = useToast()
  if (rp.isPending) return <Loading />
  if (rp.isError) return <PageBody><ErrorBanner error={rp.error} onRetry={() => void rp.refetch()} /></PageBody>
  const { spec, status } = rp.data
  const ready = status?.conditions?.find((c) => c.type === 'Ready')
  const tags = (xs: string[]) => <span className="flex flex-wrap gap-1">{xs.map((x) => <Tag key={x}>{x}</Tag>)}</span>

  return (
    <>
      <PageHeader
        back={{ to: '/permissions', label: t('Permissions') }}
        title={<span className="font-mono">{name}</span>}
        context={spec.description}
        actions={
          isAdmin(me) && (
            <>
              <Link to={`/permissions/${enc(name)}/edit`} className={buttonClass()}>{t('Edit')}</Link>
              <Button variant="danger" onClick={() => setDeleting(true)}>{t('Delete')}</Button>
            </>
          )
        }
      />
      <PageBody>
        <Properties
          items={[
            [t('Clusters by name'), spec.clusters.names?.length ? tags(spec.clusters.names) : undefined],
            [t('Clusters by label'), spec.clusters.selector ? tags(labelTags(spec.clusters.selector.matchLabels)) : undefined],
            [t('Namespaces'), spec.namespaces[0] === '*' ? t('All namespaces (cluster-wide)') : tags(spec.namespaces)],
            [
              t('Grants'),
              spec.clusterRoleRef ? (
                <span>
                  {t('ClusterRole')} <code className="font-mono">{spec.clusterRoleRef}</code>
                </span>
              ) : (
                <ul className="flex flex-col gap-0.5 font-mono text-xs">
                  {(spec.rules ?? []).map((r, i) => <li key={i}>{ruleSummary(r)}</li>)}
                </ul>
              ),
            ],
            [
              t('Access requests'),
              spec.requestable ? (
                <span className="flex flex-col gap-1">
                  <span>
                    {t('Users can request it')}{spec.maxRequestDuration ? t(', up to {duration}', { duration: prettyDuration(spec.maxRequestDuration) }) : t(', with no time limit')}
                  </span>
                  {(spec.approvers?.users?.length || spec.approvers?.groups?.length) ? (
                    <span className="flex flex-wrap gap-1">
                      {(spec.approvers.users ?? []).map((u) => <Tag key={`u-${u}`}>{t('user')} {u}</Tag>)}
                      {(spec.approvers.groups ?? []).map((g) => <Tag key={`g-${g}`}>{t('group')} {g}</Tag>)}
                    </span>
                  ) : (
                    <span className="text-muted">{t('Only administrators approve.')}</span>
                  )}
                </span>
              ) : (
                t('Not requestable')
              ),
            ],
            [t('Status'), ready ? <StatusBadge tone={ready.status === 'True' ? 'ok' : 'warn'}>{ready.reason ?? ready.status}</StatusBadge> : undefined],
          ]}
        />
        <Section title={t('In effect')} description={t('Who has this permission now, and the RBAC objects k12r keeps in each cluster.')}>
          {effect.isPending && <Loading />}
          {effect.isError && <ErrorBanner error={effect.error} onRetry={() => void effect.refetch()} />}
          {effect.data && <PreviewResult preview={effect.data} />}
        </Section>
      </PageBody>
      <ConfirmDialog
        open={deleting}
        onOpenChange={setDeleting}
        title={t('Delete permission {name}', { name })}
        body={t('k12r removes its RBAC objects from every cluster, so everyone who has it loses that access.')}
        confirmText={name}
        actionLabel={t('Delete permission')}
        onConfirm={async () => {
          await remove.mutateAsync(name)
          toast({ tone: 'ok', text: t('Deleted permission {name}', { name }) })
          navigate('/permissions', { replace: true })
        }}
      />
    </>
  )
}
