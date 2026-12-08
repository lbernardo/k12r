import { useId, useState } from 'react'
import { cn } from './cn'

export type Validate = (value: string) => string | null

// addTags adds every comma/space separated value of raw. It stops at the
// first invalid value, which stays in rest for the user to fix.
export function addTags(current: string[], raw: string, validate?: Validate) {
  const parts = raw.split(/[\s,]+/).filter(Boolean)
  const tags = [...current]
  for (let i = 0; i < parts.length; i++) {
    const v = parts[i]!
    const error = validate?.(v) ?? null
    if (error) return { tags, rest: parts.slice(i).join(' '), error }
    if (!tags.includes(v)) tags.push(v)
  }
  return { tags, rest: '', error: null as string | null }
}

export function TagInput({ id, value, onChange, validate, suggestions = [], placeholder, mono = true }: {
  id: string
  value: string[]
  onChange: (tags: string[]) => void
  validate?: Validate
  suggestions?: string[]
  placeholder?: string
  mono?: boolean
}) {
  const [draft, setDraft] = useState('')
  const [error, setError] = useState<string | null>(null)
  const listId = useId()

  function commit(raw: string) {
    const r = addTags(value, raw, validate)
    if (r.tags.length !== value.length) onChange(r.tags)
    setDraft(r.rest)
    setError(r.error)
  }

  const open = suggestions.filter((s) => !value.includes(s))
  return (
    <div>
      <div className="flex min-h-8 flex-wrap items-center gap-1 rounded border border-line bg-surface px-1.5 py-1 focus-within:border-accent">
        {value.map((t) => (
          <span key={t} className="inline-flex items-center rounded-sm bg-raised pl-1.5 font-mono text-xs leading-5">
            {t}
            <button
              type="button"
              aria-label={`Remove ${t}`}
              onClick={() => onChange(value.filter((v) => v !== t))}
              className="px-1 text-muted hover:text-danger"
            >
              ×
            </button>
          </span>
        ))}
        <input
          id={id}
          list={open.length ? listId : undefined}
          value={draft}
          placeholder={value.length ? undefined : placeholder}
          aria-invalid={error ? true : undefined}
          autoComplete="off"
          spellCheck={false}
          onChange={(e) => {
            const v = e.target.value
            if (/[\s,]$/.test(v)) commit(v)
            else {
              setDraft(v)
              setError(null)
            }
          }}
          onKeyDown={(e) => {
            if (e.key === 'Enter') {
              e.preventDefault()
              commit(draft)
            } else if (e.key === 'Backspace' && draft === '' && value.length > 0) {
              onChange(value.slice(0, -1))
            }
          }}
          onBlur={() => draft && commit(draft)}
          className={cn('h-6 min-w-28 flex-1 bg-transparent px-1 text-sm outline-none', mono && 'font-mono')}
        />
      </div>
      {open.length > 0 && (
        <datalist id={listId}>
          {open.map((s) => (
            <option key={s} value={s} />
          ))}
        </datalist>
      )}
      {error && (
        <p role="alert" className="mt-1 text-xs text-danger">
          {error}
        </p>
      )}
    </div>
  )
}
