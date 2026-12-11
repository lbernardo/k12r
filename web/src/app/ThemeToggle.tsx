import * as Menu from '@radix-ui/react-dropdown-menu'
import { Monitor, Moon, Sun } from 'lucide-react'
import { useState } from 'react'
import { readPreference, setPreference, type ThemePreference } from '@/lib/theme'
import { menuClass, menuItemClass } from '@/ui/menu'
import { msg, t } from '@/i18n'

const options: { value: ThemePreference; label: string; icon: typeof Sun }[] = [
  { value: 'light', label: msg('Light'), icon: Sun },
  { value: 'dark', label: msg('Dark'), icon: Moon },
  { value: 'system', label: msg('Match system'), icon: Monitor },
]

export function ThemeToggle() {
  const [pref, setPref] = useState<ThemePreference>(readPreference)
  const current = options.find((o) => o.value === pref)!
  return (
    <Menu.Root>
      <Menu.Trigger aria-label={t('Theme: {name}', { name: t(current.label) })} className="rounded p-2 text-muted hover:bg-raised hover:text-ink">
        <current.icon aria-hidden className="size-4" />
      </Menu.Trigger>
      <Menu.Portal>
        <Menu.Content align="end" sideOffset={4} className={menuClass}>
          <Menu.RadioGroup
            value={pref}
            onValueChange={(v) => {
              const p = v as ThemePreference
              setPreference(p)
              setPref(p)
            }}
          >
            {options.map((o) => (
              <Menu.RadioItem key={o.value} value={o.value} className={menuItemClass}>
                <o.icon aria-hidden className="size-4 text-muted" />
                {t(o.label)}
              </Menu.RadioItem>
            ))}
          </Menu.RadioGroup>
        </Menu.Content>
      </Menu.Portal>
    </Menu.Root>
  )
}
