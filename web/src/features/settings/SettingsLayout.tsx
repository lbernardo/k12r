import { NavLink, Outlet } from 'react-router'
import { cn } from '@/ui/cn'
import { PageHeader } from '@/ui/PageHeader'
import { t } from '@/i18n'
import { settingsSections } from './sections'

// SettingsLayout is the frame of every page under /settings.
export function SettingsLayout() {
  return (
    <>
      <PageHeader title={t('Settings')} />
      <nav aria-label={t('Settings')} className="flex gap-5 border-b border-line px-6">
        {settingsSections.map((s) => (
          <NavLink
            key={s.path}
            to={s.path ? `/settings/${s.path}` : '/settings'}
            end
            className={({ isActive }) =>
              cn(
                '-mb-px border-b-2 border-transparent py-2.5 text-sm text-muted hover:text-ink',
                isActive && 'border-accent font-medium text-ink',
              )
            }
          >
            {t(s.label)}
          </NavLink>
        ))}
      </nav>
      <Outlet />
    </>
  )
}
