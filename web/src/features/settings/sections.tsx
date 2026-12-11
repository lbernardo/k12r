import type { ReactNode } from 'react'
import { msg } from '@/i18n'
import { GeneralSettings } from './GeneralSettings'
import { SsoSettings } from './SsoSettings'
import { NotificationsSettings } from './NotificationsSettings'
import { BackupSettings } from './BackupSettings'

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
  { path: 'sso', label: msg('Single sign-on'), element: <SsoSettings /> },
  { path: 'notifications', label: msg('Notifications'), element: <NotificationsSettings /> },
  { path: 'backup', label: msg('Backup'), element: <BackupSettings /> },
]
