import * as Menu from '@radix-ui/react-dropdown-menu'
import { Languages } from 'lucide-react'
import { menuClass, menuItemClass } from '@/ui/menu'
import { isLang, languages, setLang, t, useLang } from './index'

export function LanguageSwitch() {
  const lang = useLang()
  const current = languages.find((l) => l.value === lang)!
  return (
    <Menu.Root>
      <Menu.Trigger aria-label={t('Language: {name}', { name: current.label })} className="rounded p-2 text-muted hover:bg-raised hover:text-ink">
        <Languages aria-hidden className="size-4" />
      </Menu.Trigger>
      <Menu.Portal>
        <Menu.Content align="end" sideOffset={4} className={menuClass}>
          <Menu.RadioGroup value={lang} onValueChange={(v) => isLang(v) && setLang(v)}>
            {languages.map((l) => (
              <Menu.RadioItem key={l.value} value={l.value} className={menuItemClass} lang={l.value}>
                {l.label}
              </Menu.RadioItem>
            ))}
          </Menu.RadioGroup>
        </Menu.Content>
      </Menu.Portal>
    </Menu.Root>
  )
}
