import { Plus, Trash2 } from 'lucide-react'
import { useId } from 'react'
import { Button } from '@/ui/Button'
import { Field } from '@/ui/Field'
import { TagInput } from '@/ui/TagInput'
import { apiGroupSuggestions, emptyRule, resourceSuggestions, verbPresets, VERBS, type FormErrors, type RuleDraft } from './rules'
import { t } from '@/i18n'

function RuleCard({ index, rule, onChange, onRemove, error }: {
  index: number
  rule: RuleDraft
  onChange: (r: RuleDraft) => void
  onRemove?: () => void
  error?: string
}) {
  const id = useId()
  const all = rule.verbs.includes('*')
  const toggle = (verb: string, on: boolean) =>
    onChange({ ...rule, verbs: on ? [...rule.verbs, verb] : rule.verbs.filter((v) => v !== verb) })
  return (
    <fieldset className="flex flex-col gap-3 border border-line bg-surface p-4">
      <legend className="px-1 text-xs font-medium text-muted">{t('Rule')} {index + 1}</legend>
      <Field id={`${id}-res`} label={t('Resources')} hint={t('Plural names, such as pods or deployments. Subresources: pods/log. The list follows the API groups; type any other resource, such as a custom one.')}>
        <TagInput id={`${id}-res`} value={rule.resources} onChange={(resources) => onChange({ ...rule, resources })} suggestions={resourceSuggestions(rule.apiGroups)} />
      </Field>
      <Field id={`${id}-groups`} label={t('API groups')} hint={t('core for pods, services and configmaps; apps for deployments; * for all. Type a group that is not listed, such as one from a CRD.')}>
        <TagInput id={`${id}-groups`} value={rule.apiGroups} onChange={(apiGroups) => onChange({ ...rule, apiGroups })} suggestions={apiGroupSuggestions} />
      </Field>
      <div className="flex flex-col gap-2">
        <div className="flex flex-wrap items-center gap-2">
          <span className="text-xs font-medium text-muted">{t('Verbs')}</span>
          <Button size="sm" onClick={() => onChange({ ...rule, verbs: [...verbPresets.read] })}>{t('Read only')}</Button>
          <Button size="sm" onClick={() => onChange({ ...rule, verbs: [...verbPresets.write] })}>{t('Read and write')}</Button>
          <Button size="sm" onClick={() => onChange({ ...rule, verbs: [...verbPresets.all] })}>{t('All verbs (*)')}</Button>
        </div>
        {all ? (
          <p className="font-mono text-xs">{t('* — every verb, including ones added later')}</p>
        ) : (
          <div className="flex flex-wrap gap-x-4 gap-y-1">
            {VERBS.map((v) => (
              <label key={v} className="flex items-center gap-1.5 font-mono text-xs">
                <input type="checkbox" className="accent-accent" checked={rule.verbs.includes(v)} onChange={(e) => toggle(v, e.target.checked)} />
                {v}
              </label>
            ))}
          </div>
        )}
      </div>
      <Field id={`${id}-names`} label={t('Only these objects')} hint={t('Optional. Leave empty for every object of these resources.')}>
        <TagInput id={`${id}-names`} value={rule.resourceNames} onChange={(resourceNames) => onChange({ ...rule, resourceNames })} />
      </Field>
      {error && <p role="alert" className="text-xs text-danger">{error}</p>}
      {onRemove && (
        <div>
          <Button size="sm" variant="ghost" onClick={onRemove}>
            <Trash2 aria-hidden className="size-3.5" />
            {t('Remove rule')} {index + 1}
          </Button>
        </div>
      )}
    </fieldset>
  )
}

export function RulesEditor({ rules, onChange, errors }: { rules: RuleDraft[]; onChange: (r: RuleDraft[]) => void; errors: FormErrors }) {
  return (
    <div className="flex flex-col gap-3">
      {rules.map((rule, i) => (
        <RuleCard
          key={i}
          index={i}
          rule={rule}
          error={errors[`rules.${i}`]}
          onChange={(r) => onChange(rules.map((x, j) => (j === i ? r : x)))}
          onRemove={rules.length > 1 ? () => onChange(rules.filter((_, j) => j !== i)) : undefined}
        />
      ))}
      <div>
        <Button size="sm" onClick={() => onChange([...rules, emptyRule()])}>
          <Plus aria-hidden className="size-3.5" />
          {t('Add rule')}
        </Button>
      </div>
    </div>
  )
}
