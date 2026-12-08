export type ThemePreference = 'light' | 'dark' | 'system'
export type Theme = 'light' | 'dark'

const KEY = 'k12r.theme'

export function readPreference(): ThemePreference {
  const v = localStorage.getItem(KEY)
  return v === 'light' || v === 'dark' ? v : 'system'
}

export function resolveTheme(pref: ThemePreference, prefersDark: boolean): Theme {
  if (pref === 'system') return prefersDark ? 'dark' : 'light'
  return pref
}

const darkQuery = () => window.matchMedia('(prefers-color-scheme: dark)')

export function applyTheme(pref: ThemePreference = readPreference()): Theme {
  const theme = resolveTheme(pref, darkQuery().matches)
  document.documentElement.dataset.theme = theme
  return theme
}

export function setPreference(pref: ThemePreference): Theme {
  if (pref === 'system') localStorage.removeItem(KEY)
  else localStorage.setItem(KEY, pref)
  return applyTheme(pref)
}

// watchSystemTheme follows OS changes while the preference is "system".
export function watchSystemTheme(): () => void {
  const query = darkQuery()
  const onChange = () => {
    if (readPreference() === 'system') applyTheme('system')
  }
  query.addEventListener('change', onChange)
  return () => query.removeEventListener('change', onChange)
}
