import { useId, useState, type FormEvent } from 'react'
import { Link, useNavigate, useParams } from 'react-router'
import { ApiError, enc } from '@/lib/api'
import { useNamespaces } from '@/lib/kube'
import { existingLabelTags, labelError } from '@/lib/labels'
import { useClusters, useList, useObject, useSave } from '@/lib/resources'
import type { Group, RolePermission, User } from '@/lib/types'
import { Button, buttonClass } from '@/ui/Button'
import { ErrorBanner } from '@/ui/ErrorBanner'
import { Checkbox, Field, Input, Textarea } from '@/ui/Field'
import { Loading } from '@/ui/Loading'
import { PageBody, PageHeader } from '@/ui/PageHeader'
import { Section } from '@/ui/Section'
import { TagInput } from '@/ui/TagInput'
import { useToast } from '@/ui/Toast'
import { PreviewResult, usePreview } from './PreviewResult'
import { GrantPicker } from './GrantPicker'
import { MatchedClusters } from './MatchedClusters'
import { emptyForm, fromSpec, matchingClusters, toSpec, validateForm, type FormErrors, type PermissionForm } from './rules'
import { t } from '@/i18n'

export function PermissionFormPage() {
  const { name } = useParams()
  const existing = useObject<RolePermission>('rolepermissions', name ?? '', name !== undefined)
  if (name !== undefined && existing.isPending) return <Loading />
  if (existing.isError) return <PageBody><ErrorBanner error={existing.error} /></PageBody>
  return <PermissionEditor key={existing.data?.metadata.resourceVersion ?? 'new'} initial={existing.data} />
}

function PermissionEditor({ initial }: { initial?: RolePermission }) {
  const id = useId()
  const navigate = useNavigate()
  const toast = useToast()
  const clusters = useClusters()
  const users = useList<User>('users')
  const groups = useList<Group>('groups')
  const save = useSave<RolePermission>('rolepermissions')
  const preview = usePreview()
  const [form, setForm] = useState<PermissionForm>(() => (initial ? fromSpec(initial.metadata.name, initial.spec) : emptyForm()))
  const [errors, setErrors] = useState<FormErrors>({})
  const set = <K extends keyof PermissionForm>(k: K, v: PermissionForm[K]) => setForm((f) => ({ ...f, [k]: v }))
  const matched = matchingClusters(form, clusters.data ?? [])
  const clusterNames = (clusters.data ?? []).map((c) => c.name)
  const source = matched.find((c) => c.accessible && c.phase === 'Connected')
  const namespaces = useNamespaces(source?.name ?? '', !!source && !form.allNamespaces)
  const namespaceSource = source && namespaces.data ? source.name : null
  const apiErr = save.error instanceof ApiError ? save.error : null
  const back = initial ? `/permissions/${enc(initial.metadata.name)}` : '/permissions'
  const draft = () => ({ metadata: { name: form.name || 'new-permission' }, spec: toSpec(form, initial?.spec) })

  const runPreview = () => {
    const errs = validateForm(form, { creating: false })
    setErrors(errs)
    if (Object.keys(errs).length === 0) preview.mutate(draft())
  }
  const submit = (e: FormEvent) => {
    e.preventDefault()
    const errs = validateForm(form, { creating: !initial })
    setErrors(errs)
    if (Object.keys(errs).length) return
    save
      .mutateAsync({ metadata: { name: form.name, resourceVersion: initial?.metadata.resourceVersion }, spec: toSpec(form, initial?.spec) })
      .then((saved) => {
        toast({ tone: 'ok', text: `${initial ? 'Saved' : 'Created'} permission ${saved.metadata.name}` })
        navigate(`/permissions/${enc(saved.metadata.name)}`)
      }, () => undefined)
  }

  return (
    <>
      <PageHeader
        back={{ to: back, label: initial ? initial.metadata.name : t('Permissions') }}
        title={initial ? t('Edit permission') : t('New permission')}
        context={t('A permission gives Kubernetes RBAC on the clusters and namespaces it selects.')}
      />
      <div className="grid gap-6 px-6 py-5 xl:grid-cols-[minmax(0,36rem)_minmax(0,1fr)]">
        <form onSubmit={submit} noValidate className="flex flex-col gap-6">
          <Section title={t('About')}>
            <Field id={`${id}-name`} label={t('Name')} error={errors.name ?? apiErr?.field('metadata.name')} hint={t('Users and groups refer to it by this name.')}>
              <Input id={`${id}-name`} mono autoFocus={!initial} disabled={!!initial} value={form.name} onChange={(e) => set('name', e.target.value)} />
            </Field>
            <Field id={`${id}-desc`} label={t('Description')}>
              <Textarea id={`${id}-desc`} value={form.description} onChange={(e) => set('description', e.target.value)} />
            </Field>
          </Section>

          <Section title={t('Where')} description={t('Clusters matching the names or the labels, in these namespaces.')}>
            <Field id={`${id}-cnames`} label={t('Clusters by name')} error={errors.clusters}>
              <TagInput
                id={`${id}-cnames`}
                value={form.clusterNames}
                onChange={(v) => set('clusterNames', v)}
                suggestions={clusterNames}
                warnUnknown="cluster"
              />
            </Field>
            <Field id={`${id}-clabels`} label={t('Clusters by label')} hint={t('Every cluster with all these labels, including clusters added later.')}>
              <TagInput
                id={`${id}-clabels`}
                value={form.selectorLabels}
                onChange={(v) => set('selectorLabels', v)}
                validate={labelError}
                suggestions={existingLabelTags(clusters.data)}
                placeholder={t('env=dev')}
              />
            </Field>
            <MatchedClusters clusters={matched} />
            <Checkbox
              label={t('All namespaces (cluster-wide)')}
              hint={t('Binds with a ClusterRoleBinding, so it also covers cluster-scoped resources such as nodes.')}
              checked={form.allNamespaces}
              onChange={(e) => set('allNamespaces', e.target.checked)}
            />
            {!form.allNamespaces && (
              <Field
                id={`${id}-ns`}
                label={t('Namespaces')}
                error={errors.namespaces}
                hint={namespaceSource ? t('Suggestions come from {namespaceSource}.', { namespaceSource }) : undefined}
              >
                <TagInput id={`${id}-ns`} value={form.namespaces} onChange={(v) => set('namespaces', v)} suggestions={namespaces.data ?? []} placeholder={t('team-a')} />
              </Field>
            )}
          </Section>

          <Section title={t('What')} description={t('Pick a level that Kubernetes already defines, reuse another ClusterRole, or write the rules.')}>
            <GrantPicker form={form} errors={errors} onChange={(patch) => setForm((f) => ({ ...f, ...patch }))} />
          </Section>

          <Section title={t('Access requests')} description={t('Let people ask for this permission for a while, instead of holding it all the time.')}>
            <Checkbox
              label={t('Users can request this permission')}
              hint={t('They pick a duration and a reason; an approver accepts or denies. The access ends by itself.')}
              checked={form.requestable}
              onChange={(e) => set('requestable', e.target.checked)}
            />
            {form.requestable && (
              <div className="flex flex-col gap-3 border-l-2 border-line pl-4">
                <Field
                  id={`${id}-max`}
                  label={t('Longest request')}
                  error={errors.maxDuration}
                  hint={t('For example 30m, 2h or 1h30m. Leave empty for no limit.')}
                >
                  <Input id={`${id}-max`} mono className="w-40" value={form.maxDuration} onChange={(e) => set('maxDuration', e.target.value)} placeholder="2h" />
                </Field>
                <Field id={`${id}-au`} label={t('Approver users')} hint={t('Administrators can always approve. Nobody approves their own request.')}>
                  <TagInput id={`${id}-au`} value={form.approverUsers} onChange={(v) => set('approverUsers', v)} suggestions={(users.data ?? []).map((u) => u.metadata.name)} warnUnknown="user" />
                </Field>
                <Field id={`${id}-ag`} label={t('Approver groups')}>
                  <TagInput id={`${id}-ag`} value={form.approverGroups} onChange={(v) => set('approverGroups', v)} suggestions={(groups.data ?? []).map((g) => g.metadata.name)} warnUnknown="group" />
                </Field>
              </div>
            )}
          </Section>

          {save.isError && <ErrorBanner error={save.error} />}
          <div className="flex flex-wrap gap-2">
            <Button type="submit" variant="primary" disabled={save.isPending}>
              {save.isPending ? t('Saving…') : initial ? t('Save permission') : t('Create permission')}
            </Button>
            <Button onClick={runPreview} disabled={preview.isPending}>
              {t('Preview')}
            </Button>
            <Link to={back} className={buttonClass('ghost')}>{t('Cancel')}</Link>
          </div>
        </form>

        <section aria-label={t('Preview')} className="flex flex-col gap-3 xl:sticky xl:top-16 xl:self-start">
          <h2 className="text-sm font-semibold">{t('Preview')}</h2>
          {preview.isIdle && <p className="text-muted">{t('See who gets access and the RBAC objects k12r applies, before saving.')}</p>}
          {preview.isPending && <Loading label={t('Computing…')} />}
          {preview.isError && <ErrorBanner error={preview.error} />}
          {preview.data && <PreviewResult preview={preview.data} />}
        </section>
      </div>
    </>
  )
}
