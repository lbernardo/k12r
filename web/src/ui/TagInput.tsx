import { useId, useState } from 'react'
import { cn } from './cn'
import { t as tr } from '@/i18n'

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

export function TagInput({ id, value, onChange, validate, suggestions = [], placeholder, mono = true, warnUnknown }: {
  id: string
  value: string[]
  onChange: (tags: string[]) => void
  validate?: Validate
  /** Existing values to pick from. The list opens when the field is focused and narrows as you type. */
  suggestions?: string[]
  placeholder?: string
  mono?: boolean
  /** Name the kind of thing the suggestions are ("cluster") to warn about values that are not among them. Values stay allowed. */
  warnUnknown?: string
}) {
  const [draft, setDraft] = useState('')
  const [error, setError] = useState<string | null>(null)
  const [open, setOpen] = useState(false)
  const [active, setActive] = useState(-1)
  const listId = useId()

  function commit(raw: string) {
    const r = addTags(value, raw, validate)
    if (r.tags.length !== value.length) onChange(r.tags)
    setDraft(r.rest)
    setError(r.error)
    setActive(-1)
  }

  const needle = draft.trim().toLowerCase()
  const options = suggestions.filter((s) => !value.includes(s) && (needle === '' || s.toLowerCase().includes(needle)))
  const showList = open && options.length > 0
  const unknown = warnUnknown ? value.filter((v) => !suggestions.includes(v)) : []
  const pick = (v: string) => {
    onChange([...value, v])
    setDraft('')
    setActive(-1)
  }

  return (
    <div className="relative">
      <div className="flex min-h-8 flex-wrap items-center gap-1 rounded border border-line bg-surface px-1.5 py-1 focus-within:border-accent">
        {value.map((t) => (
          <span
            key={t}
            className={cn(
              'inline-flex items-center rounded-sm bg-raised pl-1.5 font-mono text-xs leading-5',
              unknown.includes(t) && 'outline outline-1 outline-warn',
            )}
          >
            {t}
            <button
              type="button"
              aria-label={tr('Remove {t}', { t })}
              onClick={() => onChange(value.filter((v) => v !== t))}
              className="px-1 text-muted hover:text-danger"
            >
              ×
            </button>
          </span>
        ))}
        <input
          id={id}
          role="combobox"
          aria-expanded={showList}
          aria-controls={showList ? listId : undefined}
          aria-activedescendant={showList && active >= 0 ? `${listId}-${active}` : undefined}
          aria-autocomplete="list"
          value={draft}
          placeholder={value.length ? undefined : placeholder}
          aria-invalid={error ? true : undefined}
          autoComplete="off"
          spellCheck={false}
          onFocus={() => setOpen(true)}
          onChange={(e) => {
            const v = e.target.value
            setOpen(true)
            setActive(-1)
            if (/[\s,]$/.test(v)) commit(v)
            else {
              setDraft(v)
              setError(null)
            }
          }}
          onKeyDown={(e) => {
            if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
              if (options.length === 0) return
              e.preventDefault()
              setOpen(true)
              const step = e.key === 'ArrowDown' ? 1 : -1
              setActive((a) => (a + step + options.length) % options.length)
            } else if (e.key === 'Enter') {
              e.preventDefault()
              const chosen = showList ? options[active] : undefined
              if (chosen !== undefined) pick(chosen)
              else commit(draft)
            } else if (e.key === 'Escape' && showList) {
              e.preventDefault()
              setOpen(false)
            } else if (e.key === 'Backspace' && draft === '' && value.length > 0) {
              onChange(value.slice(0, -1))
            }
          }}
          onBlur={() => {
            setOpen(false)
            if (draft) commit(draft)
          }}
          className={cn('h-6 min-w-28 flex-1 bg-transparent px-1 text-sm outline-none', mono && 'font-mono')}
        />
      </div>
      {showList && (
        <ul
          id={listId}
          role="listbox"
          className="absolute left-0 right-0 z-20 mt-1 max-h-56 overflow-auto rounded border border-line bg-surface py-1 shadow-lg"
        >
          {options.map((o, i) => (
            <li
              key={o}
              id={`${listId}-${i}`}
              role="option"
              aria-selected={i === active}
              // Keep the focus in the field, so picking does not blur (and commit) the draft.
              onMouseDown={(e) => e.preventDefault()}
              onClick={() => pick(o)}
              onMouseEnter={() => setActive(i)}
              className={cn('cursor-pointer px-2.5 py-1 text-sm', mono && 'font-mono', i === active && 'bg-accent-soft')}
            >
              {o}
            </li>
          ))}
        </ul>
      )}
      {error && (
        <p role="alert" className="mt-1 text-xs text-danger">
          {error}
        </p>
      )}
      {unknown.length > 0 && !error && (
        <p className="mt-1 text-xs text-warn">
          {unknown.join(', ')} {unknown.length === 1 ? tr('is not an existing {kind}', { kind: tr(warnUnknown ?? '') }) : tr('are not existing {kind}s', { kind: tr(warnUnknown ?? '') })}{tr('. It stays allowed, but nothing matches until it exists.')}
        </p>
      )}
    </div>
  )
}
