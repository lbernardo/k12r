import { formatDuration, parseDuration, prettyDuration } from './duration'

test('parses what people type and what the API sends', () => {
  expect(parseDuration('2h')).toBe(7_200_000)
  expect(parseDuration('90m')).toBe(5_400_000)
  expect(parseDuration('1h30m')).toBe(5_400_000)
  expect(parseDuration(' 1.5h ')).toBe(5_400_000)
  expect(parseDuration('2h0m0s')).toBe(7_200_000)
  expect(parseDuration('45S')).toBe(45_000)
})

test('rejects anything that is not a positive duration', () => {
  for (const bad of ['', 'soon', '0s', '-1h', '2', 'h', '1d', '1h 30m']) expect(parseDuration(bad)).toBeNull()
})

test('formats durations compactly', () => {
  expect(formatDuration(5_400_000)).toBe('1h 30m')
  expect(formatDuration(7_200_000)).toBe('2h')
  expect(formatDuration(30_000)).toBe('30s')
  expect(formatDuration(0)).toBe('0s')
})

test('prettyDuration shortens Go durations and leaves unknown text alone', () => {
  expect(prettyDuration('2h0m0s')).toBe('2h')
  expect(prettyDuration('30m0s')).toBe('30m')
  expect(prettyDuration('1h30m0s')).toBe('1h 30m')
  expect(prettyDuration('whenever')).toBe('whenever')
})
