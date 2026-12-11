import * as Menu from '@radix-ui/react-dropdown-menu'
import { ChevronDown, LogOut, UserCircle } from 'lucide-react'
import { Link } from 'react-router'
import { useLogout } from '@/lib/auth'
import type { Me } from '@/lib/types'
import { menuClass, menuItemClass } from '@/ui/menu'
import { t } from '@/i18n'

export function UserMenu({ me }: { me: Me }) {
  const logout = useLogout()
  return (
    <Menu.Root>
      <Menu.Trigger className="flex h-8 items-center gap-2 rounded px-2 hover:bg-raised">
        <span aria-hidden className="grid size-6 place-items-center rounded-full bg-accent-soft font-mono text-2xs font-semibold text-accent uppercase">
          {me.username.slice(0, 2)}
        </span>
        <span className="hidden font-mono text-xs sm:inline">{me.username}</span>
        <span className="sr-only sm:hidden">{t('Account menu for')} {me.username}</span>
        <ChevronDown aria-hidden className="size-3.5 text-muted" />
      </Menu.Trigger>
      <Menu.Portal>
        <Menu.Content align="end" sideOffset={4} className={menuClass}>
          <div className="px-2 py-1.5">
            <p className="font-medium">{me.displayName || me.username}</p>
            <p className="text-xs text-muted">{me.email}</p>
          </div>
          <Menu.Separator className="my-1 h-px bg-line" />
          <Menu.Item asChild className={menuItemClass}>
            <Link to="/profile">
              <UserCircle aria-hidden className="size-4 text-muted" />
              {t('Your profile')}
            </Link>
          </Menu.Item>
          <Menu.Item className={menuItemClass} onSelect={() => logout.mutate()}>
            <LogOut aria-hidden className="size-4 text-muted" />
            {t('Sign out')}
          </Menu.Item>
        </Menu.Content>
      </Menu.Portal>
    </Menu.Root>
  )
}
