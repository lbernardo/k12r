import type { InputHTMLAttributes, ReactNode, SelectHTMLAttributes, TextareaHTMLAttributes } from 'react'
import { cn } from './cn'

const control =
  'w-full rounded border border-line bg-surface px-2.5 text-sm text-ink placeholder:text-muted ' +
  'focus:border-accent focus:outline-none aria-[invalid=true]:border-danger disabled:opacity-60'

export function Field({ id, label, hint, error, children }: {
  id: string
  label: ReactNode
  hint?: ReactNode
  error?: string
  children: ReactNode
}) {
  return (
    <div className="flex flex-col gap-1">
      <label htmlFor={id} className="text-xs font-medium text-muted">
        {label}
      </label>
      {children}
      {error ? (
        <p id={`${id}-error`} className="text-xs text-danger">
          {error}
        </p>
      ) : (
        hint && (
          <p id={`${id}-hint`} className="text-xs text-muted">
            {hint}
          </p>
        )
      )}
    </div>
  )
}

export function Input({ className, mono, ...props }: InputHTMLAttributes<HTMLInputElement> & { mono?: boolean }) {
  return <input className={cn(control, 'h-8', mono && 'font-mono', className)} {...props} />
}

export function Textarea({ className, mono, ...props }: TextareaHTMLAttributes<HTMLTextAreaElement> & { mono?: boolean }) {
  return <textarea className={cn(control, 'min-h-20 py-1.5', mono && 'font-mono', className)} {...props} />
}

export function Select({ className, ...props }: SelectHTMLAttributes<HTMLSelectElement>) {
  return <select className={cn(control, 'h-8 pr-8', className)} {...props} />
}

export function Checkbox({ label, hint, className, ...props }: InputHTMLAttributes<HTMLInputElement> & {
  label: ReactNode
  hint?: ReactNode
}) {
  return (
    <label className={cn('flex items-start gap-2', className)}>
      <input type="checkbox" className="mt-0.5 size-4 accent-accent" {...props} />
      <span>
        <span className="text-ink">{label}</span>
        {hint && <span className="block text-xs text-muted">{hint}</span>}
      </span>
    </label>
  )
}
