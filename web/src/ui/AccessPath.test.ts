import { grantPath } from './AccessPath'

test('grantPath explains where access comes from', () => {
  const g = { user: 'alice', cluster: 'dev', rolePermission: 'dev-edit' }
  expect(grantPath({ ...g, source: 'direct' }).map((s) => `${s.kind}:${s.name}`)).toEqual([
    'user:alice', 'permission:dev-edit', 'cluster:dev',
  ])
  expect(grantPath({ ...g, source: 'group:devs' }).map((s) => `${s.kind}:${s.name}`)).toEqual([
    'user:alice', 'group:devs', 'permission:dev-edit', 'cluster:dev',
  ])
  const viaRequest = grantPath({ ...g, user: undefined, source: 'request:ar-7' })
  expect(viaRequest.map((s) => `${s.kind}:${s.name}`)).toEqual(['request:ar-7', 'permission:dev-edit', 'cluster:dev'])
  expect(viaRequest[1]!.to).toBe('/permissions/dev-edit')
})
