import { useEffect, useId, useState, type FormEvent, type ReactNode } from 'react'
import { Button } from './Button'
import { Dialog } from './Dialog'
import { ErrorBanner } from './ErrorBanner'
import { Field, Input } from './Field'
import { t } from '@/i18n'

// ConfirmDialog guards destructive actions; with confirmText the user must
// type it (the object's name) first.
export function ConfirmDialog({ open, onOpenChange, title, body, confirmText, actionLabel, onConfirm }: {
  open: boolean
  onOpenChange: (open: boolean) => void
  title: ReactNode
  body: ReactNode
  confirmText?: string
  actionLabel: string
  onConfirm: () => Promise<unknown>
}) {
  const id = useId()
  const [typed, setTyped] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<unknown>(null)
  useEffect(() => {
    if (!open) {
      setTyped('')
      setError(null)
    }
  }, [open])
  const ready = !confirmText || typed === confirmText

  async function submit(e: FormEvent) {
    e.preventDefault()
    if (!ready || busy) return
    setBusy(true)
    setError(null)
    try {
      await onConfirm()
      onOpenChange(false)
    } catch (err) {
      setError(err)
    } finally {
      setBusy(false)
    }
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange} title={title}>
      <form onSubmit={submit} className="flex flex-col gap-4">
        <div className="text-ink">{body}</div>
        {confirmText && (
          <Field id={id} label={<>{t('Type')} <code className="font-mono text-ink">{confirmText}</code> {t('to confirm')}</>}>
            <Input id={id} mono autoComplete="off" spellCheck={false} value={typed} onChange={(e) => setTyped(e.target.value)} />
          </Field>
        )}
        {error !== null && <ErrorBanner error={error} />}
        <div className="flex justify-end gap-2">
          <Button onClick={() => onOpenChange(false)}>{t('Cancel')}</Button>
          <Button type="submit" variant="danger" disabled={!ready || busy}>
            {busy ? t('Working…') : actionLabel}
          </Button>
        </div>
      </form>
    </Dialog>
  )
}
