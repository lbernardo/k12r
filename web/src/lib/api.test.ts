import { mockApi, reply } from '@/test/mockApi'
import { api, ApiError, setCsrfToken } from './api'

test('sends the CSRF token only on mutating requests', async () => {
  const { calls } = mockApi({ 'GET /api/v1/me': { username: 'alice' }, 'POST /api/v1/auth/logout': reply(204) })
  setCsrfToken('tok')
  await api.get('/api/v1/me')
  await expect(api.post('/api/v1/auth/logout')).resolves.toBeUndefined()
  expect(calls[0]!.headers.get('X-CSRF-Token')).toBeNull()
  expect(calls[1]!.headers.get('X-CSRF-Token')).toBe('tok')
  expect(calls[1]!.headers.get('Content-Type')).toBe('application/json')
})

test('turns error bodies into ApiError with field causes', async () => {
  mockApi({
    'POST /api/v1/users': reply(422, {
      code: 'invalid',
      message: 'User.k12r.io "Bob" is invalid',
      details: { causes: [{ field: 'spec.email', message: 'must be an email address' }] },
    }),
  })
  const err = await api.post('/api/v1/users', {}).catch((e: unknown) => e)
  expect(err).toBeInstanceOf(ApiError)
  const e = err as ApiError
  expect([e.status, e.code]).toEqual([422, 'invalid'])
  expect(e.field('email')).toBe('must be an email address')
  expect(e.field('spec.email')).toBe('must be an email address')
  expect(e.field('displayName')).toBeUndefined()
})

test('reports non-JSON and network failures', async () => {
  vi.stubGlobal('fetch', vi.fn(async () => new Response('<html>bad gateway</html>', { status: 502, statusText: 'Bad Gateway' })))
  await expect(api.get('/api/v1/me')).rejects.toMatchObject({ status: 502, code: 'http_502' })

  vi.stubGlobal('fetch', vi.fn(async () => { throw new TypeError('Failed to fetch') }))
  await expect(api.get('/api/v1/me')).rejects.toMatchObject({ status: 0, code: 'network' })
})

test('accepts metav1.Status error bodies', async () => {
  mockApi({
    'GET /api/v1/clusters/dev/kube/api/v1/secrets': reply(403, {
      kind: 'Status',
      code: 403,
      reason: 'Forbidden',
      message: 'the console does not show Secrets; use kubectl for them',
    }),
  })
  const err = await api.get('/api/v1/clusters/dev/kube/api/v1/secrets').catch((e: unknown) => e)
  expect(err).toBeInstanceOf(ApiError)
  expect(err).toMatchObject({ status: 403, code: 'Forbidden', message: 'the console does not show Secrets; use kubectl for them' })
})
