import { ApiError } from '@/lib/api'
import { webauthnErrorText } from '@/lib/webauthn'
import { t } from '@/i18n'

export function errorMessage(e: unknown): string {
  if (e instanceof ApiError) {
    if (e.status === 403 && e.code === 'forbidden') return t("You don't have permission to do this.")
    return e.message
  }
  const webauthn = webauthnErrorText(e)
  if (webauthn) return webauthn
  return e instanceof Error ? e.message : 'Something went wrong.'
}

export function ErrorBanner({ error, onRetry }: { error: unknown; onRetry?: () => void }) {
  return (
    <div role="alert" className="flex items-start justify-between gap-4 rounded border border-danger/40 bg-danger/5 px-3 py-2 text-ink">
      <p>{errorMessage(error)}</p>
      {onRetry && (
        <button type="button" onClick={onRetry} className="shrink-0 font-medium text-accent hover:underline">
          {t('Try again')}
        </button>
      )}
    </div>
  )
}

export function FullPageError({ error, onRetry }: { error: unknown; onRetry?: () => void }) {
  return (
    <div className="mx-auto mt-24 max-w-md px-4">
      <ErrorBanner error={error} onRetry={onRetry} />
    </div>
  )
}
