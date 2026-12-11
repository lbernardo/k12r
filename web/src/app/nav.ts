import { Hourglass, KeyRound, LayoutGrid, ScrollText, Server, Settings, User, Users, type LucideIcon } from 'lucide-react'
import { canRead, isAdmin } from '@/lib/auth'
import type { Me } from '@/lib/types'
import { msg } from '@/i18n'

export interface NavItem {
  to: string
  label: string
  icon: LucideIcon
  need: 'any' | 'reader' | 'admin'
}

export const navItems: NavItem[] = [
  { to: '/', label: msg('Overview'), icon: LayoutGrid, need: 'any' },
  { to: '/clusters', label: msg('Clusters'), icon: Server, need: 'any' },
  { to: '/access', label: msg('Access requests'), icon: Hourglass, need: 'any' },
  { to: '/users', label: msg('Users'), icon: User, need: 'reader' },
  { to: '/groups', label: msg('Groups'), icon: Users, need: 'reader' },
  { to: '/permissions', label: msg('Permissions'), icon: KeyRound, need: 'reader' },
  { to: '/audit', label: msg('Audit log'), icon: ScrollText, need: 'any' },
  { to: '/settings', label: msg('Settings'), icon: Settings, need: 'admin' },
]

export function visibleNav(me: Me): NavItem[] {
  return navItems.filter((i) => i.need === 'any' || (i.need === 'reader' ? canRead(me) : isAdmin(me)))
}
