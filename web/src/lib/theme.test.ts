import { applyTheme, readPreference, resolveTheme, setPreference } from './theme'

function prefersDark(matches: boolean) {
  vi.spyOn(window, 'matchMedia').mockReturnValue({
    matches,
    addEventListener() {},
    removeEventListener() {},
  } as unknown as MediaQueryList)
}

test('resolves the system preference', () => {
  expect(resolveTheme('system', true)).toBe('dark')
  expect(resolveTheme('system', false)).toBe('light')
  expect(resolveTheme('light', true)).toBe('light')
  expect(resolveTheme('dark', false)).toBe('dark')
})

test('reads only known preferences', () => {
  expect(readPreference()).toBe('system')
  localStorage.setItem('k12r.theme', 'dark')
  expect(readPreference()).toBe('dark')
  localStorage.setItem('k12r.theme', 'sepia')
  expect(readPreference()).toBe('system')
})

test('applies and stores the preference', () => {
  prefersDark(true)
  expect(applyTheme()).toBe('dark')
  expect(document.documentElement.dataset.theme).toBe('dark')

  expect(setPreference('light')).toBe('light')
  expect(localStorage.getItem('k12r.theme')).toBe('light')
  expect(document.documentElement.dataset.theme).toBe('light')

  setPreference('system')
  expect(localStorage.getItem('k12r.theme')).toBeNull()
  expect(document.documentElement.dataset.theme).toBe('dark')
})
