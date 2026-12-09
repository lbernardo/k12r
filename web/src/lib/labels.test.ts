import { labelError, labelTags, parseLabels } from './labels'

test('labels round-trip between tags and maps', () => {
  expect(parseLabels(['env=prod', 'k12r.io/tier=gold', 'empty='])).toEqual({ env: 'prod', 'k12r.io/tier': 'gold', empty: '' })
  expect(labelTags({ env: 'prod', team: 'a' })).toEqual(['env=prod', 'team=a'])
  expect(labelTags(undefined)).toEqual([])
})

test('labelError explains invalid labels', () => {
  expect(labelError('env=prod')).toBeNull()
  expect(labelError('env')).toBe('Write labels as key=value.')
  expect(labelError('=prod')).toMatch(/key/)
  expect(labelError('env=has space')).toMatch(/value/)
})
