import type { ReactNode } from 'react'

export function EmptyState({ title, body, action }: { title: string; body?: ReactNode; action?: ReactNode }) {
  return (
    <div className="flex flex-col items-start gap-2 border border-dashed border-line bg-surface px-6 py-8">
      <h2 className="font-medium text-ink">{title}</h2>
      {body && <p className="max-w-prose text-muted">{body}</p>}
      {action && <div className="mt-2">{action}</div>}
    </div>
  )
}
