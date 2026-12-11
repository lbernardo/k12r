import { useId, useState, type FormEvent, type ReactNode } from 'react'
import { useClusters } from '@/lib/resources'
import { Button } from '@/ui/Button'
import { Input, Select } from '@/ui/Field'
import { auditTypes, fromLocalInput, toLocalInput, type AuditFilters as Filters, type FilterKey } from './filters'
import { t } from '@/i18n'

function Small({ id, label, children }: { id: string; label: string; children: ReactNode }) {
  return (
    <div className="flex min-w-0 flex-col gap-0.5">
      <label htmlFor={id} className="text-2xs font-medium tracking-wider text-muted uppercase">
        {label}
      </label>
      {children}
    </div>
  )
}

// AuditFilters edits a draft and writes it to the URL on "Apply filters".
// Give it key={location.search} so it resets when the URL changes.
export function AuditFilters({ value, onApply, showUser }: { value: Filters; onApply: (f: Filters) => void; showUser: boolean }) {
  const id = useId()
  const clusters = useClusters()
  const [draft, setDraft] = useState<Filters>(value)
  const set = (k: FilterKey, v: string | undefined) => setDraft((d) => ({ ...d, [k]: v }))
  const text = (k: FilterKey, label: string, list?: string) => (
    <Small id={`${id}-${k}`} label={label}>
      <Input id={`${id}-${k}`} mono list={list} value={draft[k] ?? ''} onChange={(e) => set(k, e.target.value)} />
    </Small>
  )
  const submit = (e: FormEvent) => {
    e.preventDefault()
    onApply(draft)
  }

  return (
    <form onSubmit={submit} className="flex flex-col gap-3 border border-line bg-surface p-3">
      <div className="grid grid-cols-2 gap-3 md:grid-cols-4 xl:grid-cols-8">
        {showUser && text('user', 'User')}
        {text('cluster', 'Cluster', `${id}-clusters`)}
        <Small id={`${id}-type`} label={t('Event type')}>
          <Select id={`${id}-type`} value={draft.type ?? ''} onChange={(e) => set('type', e.target.value)}>
            <option value="">{t('Any')}</option>
            {auditTypes.map((t) => <option key={t} value={t}>{t}</option>)}
          </Select>
        </Small>
        {text('verb', 'Verb', `${id}-verbs`)}
        {text('resource', 'Resource')}
        {text('namespace', 'Namespace')}
        <Small id={`${id}-status`} label={t('Status')}>
          <Select id={`${id}-status`} value={draft.status ?? ''} onChange={(e) => set('status', e.target.value)}>
            <option value="">{t('Any')}</option>
            <option value="2xx">{t('Allowed (2xx)')}</option>
            <option value="403">{t('Denied (403)')}</option>
            <option value="4xx">{t('Client errors (4xx)')}</option>
            <option value="5xx">{t('Server errors (5xx)')}</option>
          </Select>
        </Small>
        <Small id={`${id}-since`} label={t('From')}>
          <Input id={`${id}-since`} type="datetime-local" value={toLocalInput(draft.since)} onChange={(e) => set('since', fromLocalInput(e.target.value))} />
        </Small>
        <Small id={`${id}-until`} label={t('To')}>
          <Input id={`${id}-until`} type="datetime-local" value={toLocalInput(draft.until)} onChange={(e) => set('until', fromLocalInput(e.target.value))} />
        </Small>
      </div>
      <datalist id={`${id}-clusters`}>{(clusters.data ?? []).map((c) => <option key={c.name} value={c.name} />)}</datalist>
      <datalist id={`${id}-verbs`}>{['get', 'list', 'watch', 'create', 'update', 'patch', 'delete'].map((v) => <option key={v} value={v} />)}</datalist>
      <div className="flex gap-2">
        <Button type="submit" variant="primary" size="sm">{t('Apply filters')}</Button>
        <Button size="sm" variant="ghost" onClick={() => onApply({})}>{t('Clear')}</Button>
      </div>
    </form>
  )
}
