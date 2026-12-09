export const filterKeys = ['user', 'cluster', 'type', 'verb', 'resource', 'namespace', 'status', 'since', 'until'] as const
export type FilterKey = (typeof filterKeys)[number]
export type AuditFilters = Partial<Record<FilterKey, string>>

export const auditTypes = [
  'kube.request', 'kube.watch.open', 'kube.watch.close', 'kube.session.start', 'kube.session.end',
  'auth.login', 'auth.login_failed', 'auth.logout', 'auth.certificate_issued', 'auth.password_changed',
  'auth.mfa_enabled', 'auth.mfa_disabled', 'auth.sessions_revoked',
  'crd.create', 'crd.update', 'crd.delete', 'cluster.agent_token_viewed',
]

export function readFilters(params: URLSearchParams): AuditFilters {
  const f: AuditFilters = {}
  for (const k of filterKeys) {
    const v = params.get(k)?.trim()
    if (v) f[k] = v
  }
  return f
}

export function writeFilters(f: AuditFilters, event?: string | null): URLSearchParams {
  const p = new URLSearchParams()
  for (const k of filterKeys) {
    const v = f[k]?.trim()
    if (v) p.set(k, v)
  }
  if (event) p.set('event', event)
  return p
}

export function auditQuery(f: AuditFilters, cursor?: string, limit = 50): string {
  const p = writeFilters(f)
  p.set('limit', String(limit))
  if (cursor) p.set('cursor', cursor)
  return `/api/v1/audit?${p}`
}

const pad = (n: number) => String(n).padStart(2, '0')

// The URL keeps RFC 3339 instants; datetime-local inputs show local time.
export function toLocalInput(iso: string | undefined): string {
  if (!iso) return ''
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return ''
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`
}

export function fromLocalInput(value: string): string | undefined {
  if (!value) return undefined
  const d = new Date(value)
  return Number.isNaN(d.getTime()) ? undefined : d.toISOString().replace(/\.\d{3}Z$/, 'Z')
}
