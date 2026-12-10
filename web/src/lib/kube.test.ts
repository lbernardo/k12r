import { kubePath } from './kube'
import { kindById, kinds } from './kinds'
import { ageOf, podStatus } from './kube'

test('kubePath goes through the console route', () => {
  expect(kubePath('dev', '/api/v1/namespaces/a/pods')).toBe('/api/v1/clusters/dev/kube/api/v1/namespaces/a/pods')
  expect(kubePath('we ird', '/version')).toBe('/api/v1/clusters/we%20ird/kube/version')
})

test('the catalog has no secrets and every kind has a name column', () => {
  expect(kinds.map((k) => k.id)).not.toContain('secrets')
  for (const k of kinds) expect(k.columns.length).toBeGreaterThan(0)
  expect(kindById('pods').namespaced).toBe(true)
  expect(kindById('nodes').namespaced).toBe(false)
})

test('ageOf is compact', () => {
  const o = { metadata: { name: 'x', creationTimestamp: '2026-12-10T10:00:00Z' } }
  expect(ageOf(o, new Date('2026-12-10T12:30:00Z'))).toBe('2h')
  expect(ageOf(o, new Date('2026-12-13T12:00:00Z'))).toBe('3d')
  expect(ageOf({ metadata: { name: 'x' } })).toBe('—')
})

test('podStatus reads phase, readiness and restarts', () => {
  const pod = {
    metadata: { name: 'p' },
    status: {
      phase: 'Running',
      containerStatuses: [
        { ready: true, restartCount: 1 },
        { ready: false, restartCount: 2, state: { waiting: { reason: 'CrashLoopBackOff' } } },
      ],
    },
  }
  expect(podStatus(pod)).toEqual({ phase: 'CrashLoopBackOff', ready: '1/2', restarts: 3 })
  expect(podStatus({ metadata: { name: 'q' }, status: { phase: 'Pending' } })).toEqual({ phase: 'Pending', ready: '0/0', restarts: 0 })
})
