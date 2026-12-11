import { FileUp } from 'lucide-react'
import { useId, useState } from 'react'
import { Button } from '@/ui/Button'
import { Dialog } from '@/ui/Dialog'
import { Field, Input, Textarea } from '@/ui/Field'
import { cn } from '@/ui/cn'
import { RulesEditor } from './RulesEditor'
import { rulesFromYaml, type FormErrors, type PermissionForm, type RuleDraft } from './rules'

type Choice = 'view' | 'edit' | 'admin' | 'other' | 'rules'

const choices: { id: Choice; title: string; text: string }[] = [
  { id: 'view', title: 'View', text: 'Read most objects. No secrets, no changes.' },
  { id: 'edit', title: 'Edit', text: 'Read and change most objects, including secrets.' },
  { id: 'admin', title: 'Admin', text: 'Edit, plus roles and bindings inside a namespace.' },
  { id: 'other', title: 'Another ClusterRole', text: 'Reuse a ClusterRole that exists in the clusters.' },
  { id: 'rules', title: 'Custom rules', text: 'Write exactly what is allowed, like a Role.' },
]

export function choiceOf(f: Pick<PermissionForm, 'grantMode' | 'clusterRoleRef'>): Choice {
  if (f.grantMode === 'rules') return 'rules'
  return f.clusterRoleRef === 'view' || f.clusterRoleRef === 'edit' || f.clusterRoleRef === 'admin' ? f.clusterRoleRef : 'other'
}

/** Picks what a permission allows: a ready-made level, another ClusterRole, or custom rules. */
export function GrantPicker({ form, errors, onChange }: {
  form: PermissionForm
  errors: FormErrors
  onChange: (patch: Partial<PermissionForm>) => void
}) {
  const id = useId()
  const current = choiceOf(form)
  const [importing, setImporting] = useState(false)

  const choose = (c: Choice) => {
    if (c === 'rules') onChange({ grantMode: 'rules' })
    else if (c === 'other') onChange({ grantMode: 'clusterRole', clusterRoleRef: current === 'other' ? form.clusterRoleRef : '' })
    else onChange({ grantMode: 'clusterRole', clusterRoleRef: c })
  }

  return (
    <div className="flex flex-col gap-3">
      <div role="radiogroup" aria-label="How access is defined" className="grid gap-2 sm:grid-cols-2 xl:grid-cols-3">
        {choices.map((c) => {
          const on = current === c.id
          return (
            <div
              key={c.id}
              onClick={() => choose(c.id)}
              className={cn(
                'flex cursor-pointer gap-2.5 border bg-surface p-3',
                on ? 'border-accent bg-accent-soft' : 'border-line hover:border-muted',
              )}
            >
              <input
                type="radio"
                id={`${id}-${c.id}`}
                name={`${id}-mode`}
                aria-describedby={`${id}-${c.id}-d`}
                className="mt-0.5 accent-accent"
                checked={on}
                onChange={() => choose(c.id)}
              />
              <div>
                <label htmlFor={`${id}-${c.id}`} className="cursor-pointer font-medium">{c.title}</label>
                <p id={`${id}-${c.id}-d`} className="text-xs text-muted">{c.text}</p>
              </div>
            </div>
          )
        })}
      </div>

      {current === 'other' && (
        <Field id={`${id}-cr`} label="ClusterRole name" error={errors.clusterRoleRef} hint="Must exist in every target cluster.">
          <Input id={`${id}-cr`} mono autoFocus value={form.clusterRoleRef} onChange={(e) => onChange({ clusterRoleRef: e.target.value })} />
        </Field>
      )}

      {current === 'rules' && (
        <>
          <p className="text-xs text-muted">
            k12r saves these rules as a ClusterRole named <code>k12r:{form.name || '<name>'}</code> in each cluster. In specific namespaces it
            binds that role with a RoleBinding in each one, so it works like a Role there; with all namespaces it uses a ClusterRoleBinding.
          </p>
          <RulesEditor rules={form.rules} onChange={(rules) => onChange({ rules })} errors={errors} />
          <div>
            <Button size="sm" onClick={() => setImporting(true)}>
              <FileUp aria-hidden className="size-3.5" />
              Import from YAML
            </Button>
          </div>
          <ImportDialog
            open={importing}
            onOpenChange={setImporting}
            onImport={(rules) => {
              onChange({ rules })
              setImporting(false)
            }}
          />
        </>
      )}
    </div>
  )
}

function ImportDialog({ open, onOpenChange, onImport }: {
  open: boolean
  onOpenChange: (open: boolean) => void
  onImport: (rules: RuleDraft[]) => void
}) {
  const id = useId()
  const [text, setText] = useState('')
  const [error, setError] = useState<string | null>(null)
  const run = () => {
    const r = rulesFromYaml(text)
    if ('error' in r) setError(r.error)
    else {
      setText('')
      setError(null)
      onImport(r.rules)
    }
  }
  return (
    <Dialog
      open={open}
      onOpenChange={onOpenChange}
      title="Import rules from YAML"
      description="Paste a ClusterRole or a Role. Its rules replace the ones in the form."
      wide
      footer={
        <>
          <Button onClick={() => onOpenChange(false)}>Cancel</Button>
          <Button variant="primary" onClick={run} disabled={!text.trim()}>Import rules</Button>
        </>
      }
    >
      <Field id={id} label="YAML" error={error ?? undefined}>
        <Textarea id={id} mono rows={12} value={text} onChange={(e) => { setText(e.target.value); setError(null) }} placeholder={'kind: ClusterRole\nrules:\n- apiGroups: [""]\n  resources: [pods]\n  verbs: [get, list]'} />
      </Field>
    </Dialog>
  )
}
