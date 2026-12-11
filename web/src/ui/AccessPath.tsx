import { Fragment } from 'react'
import { Link } from 'react-router'
import { enc } from '@/lib/api'
import { cn } from './cn'
import { t } from '@/i18n'

export interface Segment {
  kind: 'user' | 'group' | 'request' | 'permission' | 'cluster' | 'namespace'
  name: string
  to?: string
}

// grantPath turns a grant into "user → group|request → permission → cluster".
export function grantPath(g: { user?: string; source: string; rolePermission: string; cluster: string }): Segment[] {
  const out: Segment[] = []
  if (g.user) out.push({ kind: 'user', name: g.user, to: `/users/${enc(g.user)}` })
  if (g.source.startsWith('group:')) {
    const name = g.source.slice('group:'.length)
    out.push({ kind: 'group', name, to: `/groups/${enc(name)}` })
  } else if (g.source.startsWith('request:')) {
    out.push({ kind: 'request', name: g.source.slice('request:'.length) })
  }
  out.push({ kind: 'permission', name: g.rolePermission, to: `/permissions/${enc(g.rolePermission)}` })
  out.push({ kind: 'cluster', name: g.cluster, to: `/clusters/${enc(g.cluster)}` })
  return out
}

// AccessPath is the console's signature: why someone has access, as a chain.
export function AccessPath({ segments, linked = true }: { segments: Segment[]; linked?: boolean }) {
  return (
    <span className="inline-flex flex-wrap items-baseline gap-x-1.5 gap-y-0.5 font-mono text-xs">
      {segments.map((s, i) => {
        const last = i === segments.length - 1
        const body = (
          <>
            <span className="text-muted">{s.kind}</span>{' '}
            <span className={cn(last ? 'font-medium text-accent' : 'text-ink')}>{s.name}</span>
          </>
        )
        return (
          <Fragment key={`${s.kind}:${s.name}`}>
            {i > 0 && (
              <>
                <span aria-hidden className="text-muted">→</span>
                <span className="sr-only">{t('via')}</span>
              </>
            )}
            {linked && s.to ? (
              <Link to={s.to} className="hover:underline">
                {body}
              </Link>
            ) : (
              <span>{body}</span>
            )}
          </Fragment>
        )
      })}
    </span>
  )
}
