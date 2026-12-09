import { formatRelative } from './time'

test('formatRelative is short and handles the future', () => {
  const now = new Date('2026-12-08T12:00:00Z')
  expect(formatRelative(undefined, now)).toBe('—')
  expect(formatRelative('2026-12-08T11:59:48Z', now)).toBe('12s ago')
  expect(formatRelative('2026-12-08T11:56:00Z', now)).toBe('4m ago')
  expect(formatRelative('2026-12-08T09:00:00Z', now)).toBe('3h ago')
  expect(formatRelative('2026-12-01T12:00:00Z', now)).toBe('7d ago')
  expect(formatRelative('2026-12-08T13:00:00Z', now)).toBe('in 1h')
})
