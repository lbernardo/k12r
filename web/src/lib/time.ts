export function formatRelative(iso: string | undefined, now: Date = new Date()): string {
  if (!iso) return '—'
  const secs = Math.round((now.getTime() - new Date(iso).getTime()) / 1000)
  const a = Math.abs(secs)
  const v =
    a < 45 ? `${a}s` : a < 45 * 60 ? `${Math.round(a / 60)}m` : a < 36 * 3600 ? `${Math.round(a / 3600)}h` : `${Math.round(a / 86400)}d`
  return secs < 0 ? `in ${v}` : `${v} ago`
}

export function formatTimestamp(iso: string | undefined): string {
  if (!iso) return '—'
  return new Date(iso).toLocaleString(undefined, {
    year: 'numeric', month: 'short', day: '2-digit', hour: '2-digit', minute: '2-digit', second: '2-digit',
  })
}
