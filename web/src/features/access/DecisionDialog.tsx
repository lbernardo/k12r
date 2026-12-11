import { useEffect, useId, useState, type FormEvent, type ReactNode } from 'react'
import { Button, type Variant } from '@/ui/Button'
import { Dialog } from '@/ui/Dialog'
import { ErrorBanner } from '@/ui/ErrorBanner'
import { Field, Textarea } from '@/ui/Field'
import { t } from '@/i18n'

// DecisionDialog collects the comment of approve, deny, revoke and cancel.
// A server refusal stays in the dialog so the person can read it and close.
export function DecisionDialog({ open, onOpenChange, title, intro, actionLabel, variant = 'primary', requiredMessage, onSubmit }: {
  open: boolean
  onOpenChange: (open: boolean) => void
  title: ReactNode
  intro: ReactNode
  actionLabel: string
  variant?: Variant
  // When set, the comment is required and this is shown if it is empty.
  requiredMessage?: string
  onSubmit: (comment: string) => Promise<unknown>
}) {
  const id = useId()
  const [comment, setComment] = useState('')
  const [fieldError, setFieldError] = useState<string>()
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<unknown>(null)
  useEffect(() => {
    if (!open) {
      setComment('')
      setFieldError(undefined)
      setError(null)
    }
  }, [open])

  async function submit(e: FormEvent) {
    e.preventDefault()
    if (busy) return
    if (requiredMessage && !comment.trim()) {
      setFieldError(requiredMessage)
      return
    }
    setBusy(true)
    setError(null)
    try {
      await onSubmit(comment.trim())
      onOpenChange(false)
    } catch (err) {
      setError(err)
    } finally {
      setBusy(false)
    }
  }

  return (
    <Dialog
      open={open}
      onOpenChange={onOpenChange}
      title={title}
      footer={
        <>
          <Button variant="ghost" onClick={() => onOpenChange(false)}>{t('Close')}</Button>
          <Button type="submit" form={`${id}-form`} variant={variant} disabled={busy}>{actionLabel}</Button>
        </>
      }
    >
      <form id={`${id}-form`} onSubmit={submit} noValidate className="flex flex-col gap-4">
        <p className="text-ink">{intro}</p>
        <Field id={`${id}-comment`} label={requiredMessage ? t('Comment') : t('Comment (optional)')} error={fieldError}>
          <Textarea
            id={`${id}-comment`}
            value={comment}
            maxLength={500}
            onChange={(e) => setComment(e.target.value)}
            aria-invalid={!!fieldError}
            aria-describedby={fieldError ? `${id}-comment-error` : undefined}
          />
        </Field>
        {error != null && <ErrorBanner error={error} />}
      </form>
    </Dialog>
  )
}
