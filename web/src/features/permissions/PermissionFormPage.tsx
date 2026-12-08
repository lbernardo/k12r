import { useId, useState, type FormEvent } from 'react'
import { Link, useNavigate, useParams } from 'react-router'
import { ApiError, enc } from '@/lib/api'
import { labelError } from '@/lib/labels'
import { useClusters, useObject, useSave } from '@/lib/resources'
import type { RolePermission } from '@/lib/types'
import { Button, buttonClass } from '@/ui/Button'
import { ErrorBanner } from '@/ui/ErrorBanner'
import { Checkbox, Field, Input, Textarea } from '@/ui/Field'
import { Loading } from '@/ui/Loading'
import { PageBody, PageHeader } from '@/ui/PageHeader'
import { Section } from '@/ui/Section'
import { TagInput } from '@/ui/TagInput'
import { useToast } from '@/ui/Toast'
import { PreviewResult, usePreview } from './PreviewResult'
import { clusterRoles, emptyForm, fromSpec, toSpec, validateForm, type FormErrors, type PermissionForm } from './rules'
import { RulesEditor } from './RulesEditor'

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
  const save = useSave<RolePermission>('rolepermissions')
  const preview = usePreview()
  const [form, setForm] = useState<PermissionForm>(() => (initial ? fromSpec(initial.metadata.name, initial.spec) : emptyForm()))
  const [errors, setErrors] = useState<FormErrors>({})
  const set = <K extends keyof PermissionForm>(k: K, v: PermissionForm[K]) => setForm((f) => ({ ...f, [k]: v }))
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
        back={{ to: back, label: initial ? initial.metadata.name : 'Permissions' }}
        title={initial ? 'Edit permission' : 'New permission'}
        context="A permission gives Kubernetes RBAC on the clusters and namespaces it selects."
      />
      <div className="grid gap-6 px-6 py-5 xl:grid-cols-[minmax(0,36rem)_minmax(0,1fr)]">
        <form onSubmit={submit} noValidate className="flex flex-col gap-6">
          <Section title="About">
            <Field id={`${id}-name`} label="Name" error={errors.name ?? apiErr?.field('metadata.name')} hint="Users and groups refer to it by this name.">
              <Input id={`${id}-name`} mono autoFocus={!initial} disabled={!!initial} value={form.name} onChange={(e) => set('name', e.target.value)} />
            </Field>
            <Field id={`${id}-desc`} label="Description">
              <Textarea id={`${id}-desc`} value={form.description} onChange={(e) => set('description', e.target.value)} />
            </Field>
          </Section>

          <Section title="Where" description="Clusters matching the names or the labels, in these namespaces.">
            <Field id={`${id}-cnames`} label="Clusters by name" error={errors.clusters}>
              <TagInput id={`${id}-cnames`} value={form.clusterNames} onChange={(v) => set('clusterNames', v)} suggestions={(clusters.data ?? []).map((c) => c.name)} />
            </Field>
            <Field id={`${id}-clabels`} label="Clusters by label" hint="Every cluster with all these labels, including clusters added later.">
              <TagInput id={`${id}-clabels`} value={form.selectorLabels} onChange={(v) => set('selectorLabels', v)} validate={labelError} placeholder="env=dev" />
            </Field>
            <Checkbox
              label="All namespaces (cluster-wide)"
              hint="Binds with a ClusterRoleBinding, so it also covers cluster-scoped resources such as nodes."
              checked={form.allNamespaces}
              onChange={(e) => set('allNamespaces', e.target.checked)}
            />
            {!form.allNamespaces && (
              <Field id={`${id}-ns`} label="Namespaces" error={errors.namespaces}>
                <TagInput id={`${id}-ns`} value={form.namespaces} onChange={(v) => set('namespaces', v)} placeholder="team-a" />
              </Field>
            )}
          </Section>

          <Section title="What" description="Reuse a ClusterRole that exists in the clusters, or write the rules here.">
            <fieldset className="flex flex-col gap-2">
              <legend className="sr-only">How access is defined</legend>
              <label className="flex items-center gap-2">
                <input type="radio" name={`${id}-mode`} className="accent-accent" checked={form.grantMode === 'clusterRole'} onChange={() => set('grantMode', 'clusterRole')} />
                Existing ClusterRole
              </label>
              <label className="flex items-center gap-2">
                <input type="radio" name={`${id}-mode`} className="accent-accent" checked={form.grantMode === 'rules'} onChange={() => set('grantMode', 'rules')} />
                Custom rules
              </label>
            </fieldset>
            {form.grantMode === 'clusterRole' ? (
              <Field id={`${id}-cr`} label="ClusterRole" error={errors.clusterRoleRef} hint="Kubernetes ships view, edit, admin and cluster-admin.">
                <Input id={`${id}-cr`} mono list={`${id}-crs`} value={form.clusterRoleRef} onChange={(e) => set('clusterRoleRef', e.target.value)} />
                <datalist id={`${id}-crs`}>{clusterRoles.map((r) => <option key={r} value={r} />)}</datalist>
              </Field>
            ) : (
              <RulesEditor rules={form.rules} onChange={(r) => set('rules', r)} errors={errors} />
            )}
          </Section>

          {save.isError && <ErrorBanner error={save.error} />}
          <div className="flex flex-wrap gap-2">
            <Button type="submit" variant="primary" disabled={save.isPending}>
              {save.isPending ? 'Saving…' : initial ? 'Save permission' : 'Create permission'}
            </Button>
            <Button onClick={runPreview} disabled={preview.isPending}>
              Preview
            </Button>
            <Link to={back} className={buttonClass('ghost')}>Cancel</Link>
          </div>
        </form>

        <section aria-label="Preview" className="flex flex-col gap-3 xl:sticky xl:top-16 xl:self-start">
          <h2 className="text-sm font-semibold">Preview</h2>
          {preview.isIdle && <p className="text-muted">See who gets access and the RBAC objects k12r applies, before saving.</p>}
          {preview.isPending && <Loading label="Computing…" />}
          {preview.isError && <ErrorBanner error={preview.error} />}
          {preview.data && <PreviewResult preview={preview.data} />}
        </section>
      </div>
    </>
  )
}
