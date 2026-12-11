import { passwordProblem } from '@/lib/password'
import { Field, Input } from './Field'
import { t } from '@/i18n'

/** A new-password field that says what is wrong with the password while it is typed. */
export function PasswordInput({ id, label, value, onChange, avoid, optional }: {
  id: string
  label: string
  value: string
  onChange: (v: string) => void
  avoid?: string[]
  optional?: boolean
}) {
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
    </Field>
  )
}
