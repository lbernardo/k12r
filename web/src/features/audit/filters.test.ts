import { auditQuery, fromLocalInput, readFilters, toLocalInput, writeFilters } from './filters'

test('readFilters keeps known, non-empty filters', () => {
  const f = readFilters(new URLSearchParams('user=alice&status=&verb=%20delete%20&event=9&evil=1'))
  expect(f).toEqual({ user: 'alice', verb: 'delete' })
})

test('writeFilters drops empty values and can keep the open event', () => {
  expect(writeFilters({ user: 'alice', cluster: '' }).toString()).toBe('user=alice')
  expect(writeFilters({ status: '403' }, '42').toString()).toBe('status=403&event=42')
})

test('auditQuery adds the page size and the cursor', () => {
  expect(auditQuery({ status: '4xx', user: 'bob' })).toBe('/api/v1/audit?user=bob&status=4xx&limit=50')
  expect(auditQuery({}, 'c2', 20)).toBe('/api/v1/audit?limit=20&cursor=c2')
})

test('since/until round-trip through datetime-local inputs', () => {
  const iso = '2026-12-08T10:30:00Z'
  expect(fromLocalInput(toLocalInput(iso))).toBe(iso)
  expect(fromLocalInput('')).toBeUndefined()
  expect(toLocalInput(undefined)).toBe('')
})
