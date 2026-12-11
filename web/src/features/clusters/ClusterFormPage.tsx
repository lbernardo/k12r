import { useId, useState, type FormEvent } from 'react'
import { Link, useNavigate, useParams } from 'react-router'
import { ApiError, enc } from '@/lib/api'
import { existingLabelTags, labelError, labelTags, parseLabels } from '@/lib/labels'
import { nameError } from '@/lib/names'
import { useClusters, useObject, useSave } from '@/lib/resources'
import type { ClusterObject } from '@/lib/types'
import { Button, buttonClass } from '@/ui/Button'
import { ErrorBanner } from '@/ui/ErrorBanner'
import { Field, Input, Textarea } from '@/ui/Field'
import { Loading } from '@/ui/Loading'
import { PageBody, PageHeader } from '@/ui/PageHeader'
import { TagInput } from '@/ui/TagInput'
import { useToast } from '@/ui/Toast'
import { t } from '@/i18n'

export function ClusterFormPage() {
  const { name } = useParams()
  const existing = useObject<ClusterObject>('clusters', name ?? '', name !== undefined)
  if (name !== undefined && existing.isPending) return <Loading />
  if (existing.isError) return <PageBody><ErrorBanner error={existing.error} /></PageBody>
  return <ClusterForm key={existing.data?.metadata.resourceVersion ?? 'new'} initial={existing.data} />
}

function ClusterForm({ initial }: { initial?: ClusterObject }) {
  const id = useId()
  const navigate = useNavigate()
  const toast = useToast()
  const all = useClusters()
  const save = useSave<ClusterObject>('clusters')
  const [name, setName] = useState(initial?.metadata.name ?? '')
  const [displayName, setDisplayName] = useState(initial?.spec.displayName ?? '')
  const [description, setDescription] = useState(initial?.spec.description ?? '')
  const [labels, setLabels] = useState(labelTags(initial?.metadata.labels))
  const [nameErr, setNameErr] = useState<string | null>(null)
  const apiErr = save.error instanceof ApiError ? save.error : null
  const back = initial ? `/clusters/${enc(initial.metadata.name)}` : '/clusters'

  const submit = (e: FormEvent) => {
    e.preventDefault()
    const err = initial ? null : nameError(name)
    setNameErr(err)
    if (err) return
    save
      .mutateAsync({
        metadata: { name, resourceVersion: initial?.metadata.resourceVersion, labels: parseLabels(labels) },
        spec: { displayName: displayName.trim() || undefined, description: description.trim() || undefined },
      })
      .then((saved) => {
        toast({ tone: 'ok', text: `${initial ? 'Saved' : 'Added'} cluster ${saved.metadata.name}` })
        navigate(initial ? back : `/clusters/${enc(saved.metadata.name)}?tab=agent`)
      }, () => undefined)
  }

  return (
    <>
      <PageHeader back={{ to: back, label: initial ? initial.metadata.name : t('Clusters') }} title={initial ? t('Edit cluster') : t('Add cluster')} />
      <PageBody>
        <form onSubmit={submit} noValidate className="flex max-w-xl flex-col gap-4">
          <Field
            id={`${id}-name`}
            label={t('Name')}
            error={nameErr ?? apiErr?.field('metadata.name')}
            hint={t('Lowercase letters, digits and hyphens. kubectl shows it as the context k12r-<name>.')}
          >
            <Input
              id={`${id}-name`}
              mono
              autoFocus={!initial}
              disabled={!!initial}
              value={name}
              aria-invalid={nameErr ? true : undefined}
              onChange={(e) => setName(e.target.value)}
            />
          </Field>
          <Field id={`${id}-display`} label={t('Display name')} error={apiErr?.field('displayName')}>
            <Input id={`${id}-display`} value={displayName} onChange={(e) => setDisplayName(e.target.value)} />
          </Field>
          <Field id={`${id}-desc`} label={t('Description')} error={apiErr?.field('description')}>
            <Textarea id={`${id}-desc`} value={description} onChange={(e) => setDescription(e.target.value)} />
          </Field>
          <Field id={`${id}-labels`} label={t('Labels')} hint={t('key=value pairs. Permissions can select clusters by label.')}>
            <TagInput id={`${id}-labels`} value={labels} onChange={setLabels} validate={labelError} suggestions={existingLabelTags(all.data)} placeholder={t('env=prod')} />
          </Field>
          {save.isError && !apiErr?.causes.length && <ErrorBanner error={save.error} />}
          <div className="flex gap-2">
            <Button type="submit" variant="primary" disabled={save.isPending}>
              {save.isPending ? t('Saving…') : initial ? t('Save cluster') : t('Add cluster')}
            </Button>
            <Link to={back} className={buttonClass('ghost')}>
              {t('Cancel')}
            </Link>
          </div>
        </form>
      </PageBody>
    </>
  )
}
