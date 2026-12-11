import type { ClusterSummary } from '@/lib/types'
import { StatusBadge } from '@/ui/Status'
import { t } from '@/i18n'

const tone = { Connected: 'ok', Disconnected: 'danger', Pending: 'warn' } as const

/** The clusters the names and labels select right now. */
export function MatchedClusters({ clusters }: { clusters: ClusterSummary[] }) {
  return (
    <div aria-live="polite" className="border border-line bg-surface px-3 py-2">
      <p className="text-xs font-medium text-muted">
        {clusters.length === 0 ? t('No cluster matches yet') : clusters.length === 1 ? t('Matches 1 cluster now') : t('Matches {n} clusters now', { n: clusters.length })}
      </p>
      {clusters.length > 0 && (
        <ul className="mt-1 flex flex-wrap gap-x-4 gap-y-1">
          {clusters.map((c) => (
            <li key={c.name} className="flex items-center gap-2">
              <span className="font-mono text-xs">{c.name}</span>
              <StatusBadge tone={c.phase ? tone[c.phase] : 'idle'}>{c.phase || t('Unknown')}</StatusBadge>
            </li>
          ))}
        </ul>
      )}
    </div>
  )
}
