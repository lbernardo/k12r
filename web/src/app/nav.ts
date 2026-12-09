import { Hourglass, KeyRound, LayoutGrid, ScrollText, Server, Settings, User, Users, type LucideIcon } from 'lucide-react'
import { canRead, isAdmin } from '@/lib/auth'
import type { Me } from '@/lib/types'

export interface NavItem {
  to: string
  label: string
  icon: LucideIcon
  need: 'any' | 'reader' | 'admin'
}

export const navItems: NavItem[] = [
  { to: '/', label: 'Overview', icon: LayoutGrid, need: 'any' },
  { to: '/clusters', label: 'Clusters', icon: Server, need: 'any' },
  { to: '/access', label: 'Access requests', icon: Hourglass, need: 'any' },
  { to: '/users', label: 'Users', icon: User, need: 'reader' },
  { to: '/groups', label: 'Groups', icon: Users, need: 'reader' },
  { to: '/permissions', label: 'Permissions', icon: KeyRound, need: 'reader' },
  { to: '/audit', label: 'Audit log', icon: ScrollText, need: 'any' },
  { to: '/settings', label: 'Settings', icon: Settings, need: 'admin' },
]

export function visibleNav(me: Me): NavItem[] {
  return navItems.filter((i) => i.need === 'any' || (i.need === 'reader' ? canRead(me) : isAdmin(me)))
}
