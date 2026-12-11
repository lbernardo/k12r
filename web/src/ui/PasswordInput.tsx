import { passwordProblem, passwordStrength, type Strength } from '@/lib/password'
import { Field, Input } from './Field'
import { cn } from './cn'
import { msg, t } from '@/i18n'

const meter: Record<Strength, { label: string; width: string; color: string; text: string }> = {
  weak: { label: msg('Weak'), width: 'w-1/3', color: 'bg-danger', text: 'text-danger' },
  medium: { label: msg('Medium'), width: 'w-2/3', color: 'bg-warn', text: 'text-warn' },
  strong: { label: msg('Strong'), width: 'w-full', color: 'bg-ok', text: 'text-ok' },
}

/** A new-password field that says what is wrong with the password while it is typed. */
export function PasswordInput({ id, label, value, onChange, avoid, optional }: {
  id: string
  label: string
  value: string
  onChange: (v: string) => void
  avoid?: string[]
  optional?: boolean
}) {
  const strength = value ? passwordStrength(value, avoid) : null
  const m = strength ? meter[strength] : null
  const problem = value ? passwordProblem(value, avoid) : null
  return (
    <Field
      id={id}
      label={label}
      error={problem ?? undefined}
      hint={
        value && !problem
          ? t('Strong enough.')
          : `${optional ? t("Optional. Without one, the user can't sign in until you set it.") + ' ' : ''}${t('At least 8 characters, mixing upper and lower case, digits and symbols. Longer passphrases are fine.')}`
      }
    >
      <Input
        id={id}
        type="password"
        autoComplete="new-password"
        required={!optional}
        aria-invalid={!!problem}
        aria-describedby={problem ? `${id}-error` : `${id}-hint`}
        value={value}
        onChange={(e) => onChange(e.target.value)}
      />
      <div className="mt-1.5 flex items-center gap-2" aria-live="polite">
        <div aria-hidden className="h-1 flex-1 overflow-hidden rounded-full bg-raised">
          <div
            className={cn(
              'h-full rounded-full transition-[width,background-color] duration-300 ease-out motion-reduce:transition-none',
              m ? [m.width, m.color] : 'w-0',
            )}
          />
        </div>
        <span className={cn('w-14 text-xs font-medium transition-colors duration-300 motion-reduce:transition-none', m?.text)}>
          {m ? t(m.label) : ''}
        </span>
      </div>
    </Field>
  )
}
