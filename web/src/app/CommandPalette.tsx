import { Command } from 'cmdk'
import { UserCircle } from 'lucide-react'
import { useNavigate } from 'react-router'
import { enc } from '@/lib/api'
import { useCurrentUser } from '@/lib/auth'
import { useClusters } from '@/lib/resources'
import { phaseTone, StatusBadge } from '@/ui/Status'
import { visibleNav } from './nav'
import { t } from '@/i18n'

const groupClass =
  '[&_[cmdk-group-heading]]:px-2 [&_[cmdk-group-heading]]:pt-2 [&_[cmdk-group-heading]]:pb-1 ' +
  '[&_[cmdk-group-heading]]:text-2xs [&_[cmdk-group-heading]]:tracking-wider [&_[cmdk-group-heading]]:text-muted [&_[cmdk-group-heading]]:uppercase'
const itemClass = 'flex h-9 cursor-default items-center gap-2.5 rounded px-2 text-sm data-[selected=true]:bg-raised'

export function CommandPalette({ open, onOpenChange }: { open: boolean; onOpenChange: (open: boolean) => void }) {
  const me = useCurrentUser()
  const navigate = useNavigate()
  const clusters = useClusters()
  const go = (to: string) => {
    onOpenChange(false)
    navigate(to)
  }
  const pages = [...visibleNav(me), { to: '/profile', label: t('Your profile'), icon: UserCircle }]
  return (
    <Command.Dialog
      open={open}
      onOpenChange={onOpenChange}
      label={t('Search clusters and pages')}
      overlayClassName="fixed inset-0 z-40 bg-scrim"
      contentClassName="fixed top-[15vh] left-1/2 z-50 w-[calc(100vw-2rem)] max-w-lg -translate-x-1/2 border border-line bg-surface shadow-xl"
    >
      <Command.Input
        placeholder={t('Search clusters and pages…')}
        className="h-11 w-full border-b border-line bg-transparent px-4 text-sm outline-none placeholder:text-muted"
      />
      <Command.List className="max-h-80 overflow-y-auto p-1">
        <Command.Empty className="px-3 py-6 text-center text-muted">{t('No clusters or pages match.')}</Command.Empty>
        <Command.Group heading={t('Pages')} className={groupClass}>
          {pages.map((p) => (
            <Command.Item key={p.to} value={`page ${t(p.label)}`} onSelect={() => go(p.to)} className={itemClass}>
              <p.icon aria-hidden className="size-4 text-muted" />
              {t(p.label)}
            </Command.Item>
          ))}
        </Command.Group>
        {clusters.data && clusters.data.length > 0 && (
          <Command.Group heading={t('Clusters')} className={groupClass}>
            {clusters.data.map((c) => (
              <Command.Item
                key={c.name}
                value={`cluster ${c.name} ${c.displayName ?? ''}`}
                onSelect={() => go(`/clusters/${enc(c.name)}`)}
                className={itemClass}
              >
                <span className="font-mono">{c.name}</span>
                {c.displayName && <span className="text-muted">{c.displayName}</span>}
                <span className="ml-auto">
                  <StatusBadge tone={phaseTone(c.phase)}>{c.phase || t('Unknown')}</StatusBadge>
                </span>
              </Command.Item>
            ))}
          </Command.Group>
        )}
      </Command.List>
    </Command.Dialog>
  )
}
