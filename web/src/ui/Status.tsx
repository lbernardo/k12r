import type { ReactNode } from 'react'
import type { ClusterPhase } from '@/lib/types'
import { cn } from './cn'
import { t } from '@/i18n'

export type Tone = 'ok' | 'warn' | 'danger' | 'idle' | 'accent'

const dot: Record<Tone, string> = { ok: 'bg-ok', warn: 'bg-warn', danger: 'bg-danger', idle: 'bg-idle', accent: 'bg-accent' }
const text: Record<Tone, string> = { ok: 'text-ok', warn: 'text-warn', danger: 'text-danger', idle: 'text-muted', accent: 'text-accent' }

// StatusBadge always pairs the color with words.
export function StatusBadge({ tone, children }: { tone: Tone; children: ReactNode }) {
  return (
    <span className={cn('inline-flex items-center gap-1.5 whitespace-nowrap text-xs font-medium', text[tone])}>
      <span aria-hidden className={cn('size-1.5 shrink-0 rounded-full', dot[tone])} />
      {typeof children === 'string' ? t(children) : children}
    </span>
  )
}

export function Tag({ children }: { children: ReactNode }) {
  return (
    <span className="inline-flex items-center rounded-sm border border-line bg-raised px-1.5 font-mono text-xs leading-5 text-ink">
      {children}
    </span>
  )
}

export function phaseTone(phase: ClusterPhase | '' | undefined): Tone {
  switch (phase) {
    case 'Connected':
      return 'ok'
    case 'Pending':
      return 'warn'
    case 'Disconnected':
      return 'danger'
    default:
      return 'idle'
  }
}

export function httpTone(code: number): Tone {
  if (code < 300) return 'ok'
  if (code === 401 || code === 403 || code >= 500) return 'danger'
  return 'warn'
}

export function requestTone(state: string): Tone {
  switch (state) {
    case 'Pending':
      return 'warn'
    case 'Approved':
      return 'ok'
    case 'Denied':
      return 'danger'
    default:
      return 'idle' // Expired, Revoked
  }
}
