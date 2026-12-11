import { PanelLeftClose, PanelLeftOpen, Search } from 'lucide-react'
import { useEffect, useState } from 'react'
import { Link, NavLink, Outlet } from 'react-router'
import { usePendingReviews } from '@/lib/accessrequests'
import { useCurrentUser } from '@/lib/auth'
import { cn } from '@/ui/cn'
import { Mark } from '@/ui/Mark'
import { CommandPalette } from './CommandPalette'
import { visibleNav } from './nav'
import { LanguageSwitch } from '@/i18n/LanguageSwitch'
import { ThemeToggle } from './ThemeToggle'
import { UserMenu } from './UserMenu'
import { t } from '@/i18n'

const SIDEBAR_KEY = 'k12r.sidebar'

// The sidebar starts collapsed on narrow screens and remembers what the user chose.
function initialCollapsed(): boolean {
  try {
    const saved = localStorage.getItem(SIDEBAR_KEY)
    if (saved === 'collapsed') return true
    if (saved === 'expanded') return false
  } catch {
    // No storage: fall back to the screen width.
  }
  return typeof window.matchMedia === 'function' && !window.matchMedia('(min-width: 1280px)').matches
}

// Labels keep their place and fade, so the sidebar only changes width.
const fade = 'whitespace-nowrap transition-opacity duration-150 motion-reduce:transition-none'

const isMac = typeof navigator !== 'undefined' && /Mac|iPhone|iPad/.test(navigator.userAgent)

export function Shell() {
  const me = useCurrentUser()
  const pending = usePendingReviews()
  const [paletteOpen, setPaletteOpen] = useState(false)
  const [collapsed, setCollapsed] = useState(initialCollapsed)
  const toggleSidebar = () => {
    setCollapsed(!collapsed)
    try {
      localStorage.setItem(SIDEBAR_KEY, collapsed ? 'expanded' : 'collapsed')
    } catch {
      // The choice only lasts for this visit.
    }
  }

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') {
        e.preventDefault()
        setPaletteOpen((open) => !open)
      }
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [])

  return (
    <div className="flex min-h-screen">
      <a href="#main" className="sr-only focus:not-sr-only focus:fixed focus:top-2 focus:left-2 focus:z-50 focus:bg-surface focus:px-3 focus:py-2">
        {t('Skip to content')}
      </a>
      <nav aria-label={t('Main')} className={cn('sticky top-0 flex h-screen shrink-0 flex-col overflow-hidden border-r border-line bg-surface transition-[width] duration-200 ease-out motion-reduce:transition-none', collapsed ? 'w-14' : 'w-52')}>
        <Link to="/" className="flex h-12 items-center gap-2 border-b border-line px-4.5 font-mono text-sm font-semibold">
          <Mark />
          <span className={cn(fade, collapsed && 'opacity-0')}>k12r</span>
        </Link>
        <ul className="flex flex-1 flex-col gap-0.5 p-2">
          {visibleNav(me).map((item) => (
            <li key={item.to} className={item.to === '/settings' ? 'mt-auto' : undefined}>
              <NavLink
                to={item.to}
                end={item.to === '/'}
                title={t(item.label)}
                className={({ isActive }) =>
                  cn(
                    'flex h-8 items-center gap-2.5 rounded px-2.5 text-muted transition-colors duration-[120ms] hover:bg-raised hover:text-ink',
                    isActive && 'bg-raised font-medium text-ink shadow-[inset_2px_0_0_var(--accent)]',
                  )
                }
              >
                <item.icon aria-hidden className="size-4 shrink-0" />
                <span className={cn(fade, collapsed && 'opacity-0')}>{t(item.label)}</span>
                {item.to === '/access' && pending > 0 && (
                  <>
                    <span className="sr-only">{t('{count} to review', { count: pending })}</span>
                    <span aria-hidden className={cn('ml-auto rounded-full bg-accent px-1.5 text-2xs font-medium text-accent-ink', fade, collapsed && 'opacity-0')}>
                      {pending}
                    </span>
                  </>
                )}
              </NavLink>
            </li>
          ))}
        </ul>
        <button
          type="button"
          onClick={toggleSidebar}
          aria-expanded={!collapsed}
          aria-label={collapsed ? t('Expand sidebar') : t('Collapse sidebar')}
          title={collapsed ? t('Expand sidebar') : t('Collapse sidebar')}
          className="m-2 flex h-8 items-center gap-2.5 rounded px-2.5 text-muted hover:bg-raised hover:text-ink"
        >
          {collapsed ? <PanelLeftOpen aria-hidden className="size-4 shrink-0" /> : <PanelLeftClose aria-hidden className="size-4 shrink-0" />}
        </button>
      </nav>
      <div className="flex min-w-0 flex-1 flex-col">
        <header className="sticky top-0 z-30 flex h-12 items-center gap-3 border-b border-line bg-paper px-4">
          <button
            type="button"
            onClick={() => setPaletteOpen(true)}
            className="flex h-8 w-full max-w-md items-center gap-2 rounded border border-line bg-surface px-2.5 text-muted hover:text-ink"
          >
            <Search aria-hidden className="size-4" />
            <span className="flex-1 text-left">{t('Search clusters and pages…')}</span>
            <kbd className="font-mono text-2xs">{isMac ? '⌘K' : 'Ctrl K'}</kbd>
          </button>
          <div className="ml-auto flex items-center gap-1">
            <LanguageSwitch />
            <ThemeToggle />
            <UserMenu me={me} />
          </div>
        </header>
        <main id="main" className="min-w-0 flex-1">
          <Outlet />
        </main>
      </div>
      <CommandPalette open={paletteOpen} onOpenChange={setPaletteOpen} />
    </div>
  )
}
