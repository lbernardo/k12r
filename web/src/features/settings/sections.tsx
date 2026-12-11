import type { ReactNode } from 'react'
import { msg } from '@/i18n'
import { GeneralSettings } from './GeneralSettings'
import { NotificationsSettings } from './NotificationsSettings'

export interface SettingsSection {
  /** Path under /settings; '' is the section shown first. */
  path: string
  label: string
  element: ReactNode
}

/**
 * The pages under Settings, in tab order. To add one, create its page and add
 * a line here: the tab bar and the routes both come from this list.
 */
export const settingsSections: SettingsSection[] = [
  { path: '', label: msg('General'), element: <GeneralSettings /> },
  { path: 'notifications', label: msg('Notifications'), element: <NotificationsSettings /> },
]
