import { ChevronLeft } from 'lucide-react'
import type { ReactNode } from 'react'
import { Link } from 'react-router'
import { t } from '@/i18n'

export function PageHeader({ title, context, actions, back }: {
  title: ReactNode
  context?: ReactNode
  actions?: ReactNode
  back?: { to: string; label: string }
}) {
  return (
    <header className="flex flex-wrap items-end justify-between gap-4 border-b border-line px-6 pt-5 pb-4">
      <div className="min-w-0">
        {back && (
          <Link to={back.to} className="mb-1 inline-flex items-center gap-0.5 text-xs text-muted hover:text-ink">
            <ChevronLeft aria-hidden className="size-3.5" />
            {t(back.label)}
          </Link>
        )}
        <h1 className="truncate font-display text-2xl font-semibold tracking-tight">{title}</h1>
        {context && <p className="mt-0.5 text-muted">{context}</p>}
      </div>
      {actions && <div className="flex items-center gap-2">{actions}</div>}
    </header>
  )
}

export function PageBody({ children }: { children: ReactNode }) {
  return <div className="flex flex-col gap-6 px-6 py-5">{children}</div>
}
