import { screen, waitFor } from '@testing-library/react'
import { RequireAuth } from '@/lib/auth'
import { admin } from '@/test/fixtures'
import { mockApi, reply } from '@/test/mockApi'
import { renderRoutes } from '@/test/render'
import type { Settings } from '@/lib/types'
import { GeneralSettings } from './GeneralSettings'

const base: Settings = {
  externalURL: 'https://k12r.example.com',
  tunnelAddress: 'k12r.example.com:7443',
  certTTL: '8h0m0s',
  certTTLDefault: '8h0m0s',
  certTTLEditable: true,
  sessionTTL: '12h0m0s',
  auditRetention: '2160h0m0s',
  auditFailClosed: true,
  requireAdminMFA: true,
  oidc: { enabled: true, issuerURL: 'https://idp.example.com', clientID: 'k12r', groupsClaim: 'groups', scopes: ['openid', 'email'], secretSet: false, autoProvision: false },
}

function renderGeneral(settings: Settings, extra: Record<string, unknown> = {}) {
  const api = mockApi({ 'GET /api/v1/me': admin, 'GET /api/v1/settings': settings, ...extra })
  const view = renderRoutes([{ path: '/settings', element: <RequireAuth><GeneralSettings /></RequireAuth> }], '/settings')
  return { ...view, api }
}

test('shows how the manager is configured', async () => {
  renderGeneral(base)
  expect(await screen.findByText('Required for admins')).toBeInTheDocument()
  expect(screen.getByText('Requests are refused')).toBeInTheDocument()
  expect(screen.getAllByText('8h0m0s').length).toBeGreaterThan(0)
})

test('changes the certificate lifetime', async () => {
  const { user, api } = renderGeneral(base, { 'PUT /api/v1/settings/cert-ttl': { ...base, certTTL: '3m0s' } })
  const field = await screen.findByLabelText('Certificate lifetime')
  expect(screen.getByRole('button', { name: 'Save lifetime' })).toBeDisabled()
  await user.clear(field)
  await user.type(field, '3m')
  await user.click(screen.getByRole('button', { name: 'Save lifetime' }))
  await waitFor(() => expect(api.calls.some((c) => c.method === 'PUT')).toBe(true))
  expect(api.calls.find((c) => c.method === 'PUT')!.body).toEqual({ ttl: '3m' })
})

test('goes back to the deployment value only when it was changed', async () => {
  const { user, api } = renderGeneral({ ...base, certTTL: '3m0s' }, { 'DELETE /api/v1/settings/cert-ttl': base })
  await user.click(await screen.findByRole('button', { name: /Use the deployment value/ }))
  await waitFor(() => expect(api.calls.some((c) => c.method === 'DELETE')).toBe(true))
})

test('does not offer to reset a lifetime that is already the deployment value', async () => {
  renderGeneral(base)
  await screen.findByLabelText('Certificate lifetime')
  expect(screen.queryByRole('button', { name: /Use the deployment value/ })).not.toBeInTheDocument()
})

test('shows an out-of-range lifetime error from the server', async () => {
  const { user } = renderGeneral(base, {
    'PUT /api/v1/settings/cert-ttl': () => reply(400, { code: 'invalid_cert_ttl', message: 'the lifetime must be between 1m0s and 720h0m0s' }),
  })
  const field = await screen.findByLabelText('Certificate lifetime')
  await user.clear(field)
  await user.type(field, '10s')
  await user.click(screen.getByRole('button', { name: 'Save lifetime' }))
  expect(await screen.findByText(/must be between/)).toBeInTheDocument()
})

test('is read-only when the manager has no settings storage', async () => {
  renderGeneral({ ...base, certTTLEditable: false })
  await screen.findByText('Required for admins')
  expect(screen.queryByLabelText('Certificate lifetime')).not.toBeInTheDocument()
})

test('downloads the k12r CA certificate', async () => {
  const pem = '-----BEGIN CERTIFICATE-----\nMIIB\n-----END CERTIFICATE-----\n'
  const { user, api } = renderGeneral(base, { 'GET /ca.crt': () => new Response(pem, { status: 200 }) })
  const created: Blob[] = []
  URL.createObjectURL = vi.fn((b: Blob | MediaSource) => {
    created.push(b as Blob)
    return 'blob:ca'
  })
  URL.revokeObjectURL = vi.fn()
  await user.click(await screen.findByRole('button', { name: 'Download k12r-ca.crt' }))
  await waitFor(() => expect(created).toHaveLength(1))
  expect(api.calls.some((c) => c.path === '/ca.crt')).toBe(true)
  expect(await created[0]!.text()).toBe(pem)
})

test('shows an error when the CA cannot be downloaded', async () => {
  const { user } = renderGeneral(base, { 'GET /ca.crt': () => new Response('nope', { status: 500, statusText: 'Server Error' }) })
  await user.click(await screen.findByRole('button', { name: 'Download k12r-ca.crt' }))
  expect(await screen.findByText(/500/)).toBeInTheDocument()
})
