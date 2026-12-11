import { screen, waitFor } from '@testing-library/react'
import { RequireAuth } from '@/lib/auth'
import { admin } from '@/test/fixtures'
import { mockApi, reply } from '@/test/mockApi'
import { renderRoutes } from '@/test/render'
import type { OIDCSettings } from '@/lib/types'
import { SettingsLayout } from './SettingsLayout'
import { settingsSections } from './sections'

const redirectURL = 'https://k12r.example.com/auth/oidc/callback'

const off: OIDCSettings = { enabled: false, secretSet: false, autoProvision: true, redirectURL }
const fromConsole: OIDCSettings = {
  enabled: true, source: 'console', issuerURL: 'https://idp.example.com', clientID: 'k12r', secretSet: true,
  groupsClaim: 'groups', scopes: ['openid', 'email'], autoProvision: false, redirectURL,
}

function renderSso(oidc: OIDCSettings, extra: Record<string, unknown> = {}) {
  const api = mockApi({ 'GET /api/v1/me': admin, 'GET /api/v1/settings/oidc': oidc, ...extra })
  const view = renderRoutes(
    [{ path: '/settings', element: <RequireAuth><SettingsLayout /></RequireAuth>, children: settingsSections.map((s) => (s.path ? { path: s.path, element: s.element } : { index: true, element: s.element })) }],
    '/settings/sso',
  )
  return { ...view, api }
}

test('is a tab of the Settings area and shows the redirect URI', async () => {
  renderSso(off)
  expect(await screen.findByText(redirectURL)).toBeInTheDocument()
  expect(screen.getByRole('link', { name: 'Single sign-on' })).toHaveAttribute('href', '/settings/sso')
  expect(screen.getByRole('link', { name: 'General' })).toHaveAttribute('href', '/settings')
  expect(screen.getByText('Not configured')).toBeInTheDocument()
})

test('saves a new configuration with the secret', async () => {
  const { user, api } = renderSso(off, { 'PUT /api/v1/settings/oidc': { ...fromConsole } })
  await user.type(await screen.findByLabelText('Issuer URL'), 'https://idp.example.com')
  await user.type(screen.getByLabelText('Client ID'), 'k12r')
  await user.type(screen.getByLabelText('Client secret'), 's3cret')
  await user.click(screen.getByRole('button', { name: 'Save and apply' }))
  await waitFor(() => expect(api.calls.some((c) => c.method === 'PUT')).toBe(true))
  const put = api.calls.find((c) => c.method === 'PUT')!
  expect(put.body).toMatchObject({ issuerURL: 'https://idp.example.com', clientID: 'k12r', clientSecret: 's3cret', groupsClaim: 'groups', autoProvision: true })
  expect(put.headers.get('Content-Type')).toBe('application/json')
})

test('never shows the stored secret and keeps it when left empty', async () => {
  const { user, api } = renderSso(fromConsole, { 'PUT /api/v1/settings/oidc': fromConsole })
  expect(await screen.findByDisplayValue('https://idp.example.com')).toBeInTheDocument()
  expect(screen.getByLabelText('Client secret')).toHaveValue('')
  expect(screen.getByText('A secret is stored. Leave this empty to keep it.')).toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: 'Save and apply' }))
  await waitFor(() => expect(api.calls.some((c) => c.method === 'PUT')).toBe(true))
  expect(api.calls.find((c) => c.method === 'PUT')!.body).not.toHaveProperty('clientSecret')
})

test('tests the connection before saving and shows warnings', async () => {
  const { user, api } = renderSso(off, {
    'POST /api/v1/settings/oidc/test': { issuer: 'https://idp.example.com', authorizationEndpoint: 'https://idp.example.com/auth', tokenEndpoint: 'https://idp.example.com/token', warnings: ['The provider does not list the scope "profile" as supported.'] },
  })
  await user.type(await screen.findByLabelText('Issuer URL'), 'https://idp.example.com')
  await user.click(screen.getByRole('button', { name: 'Test connection' }))
  expect(await screen.findByText(/Connected to https:\/\/idp.example.com/)).toBeInTheDocument()
  expect(screen.getByText(/does not list the scope/)).toBeInTheDocument()
  expect(api.calls.some((c) => c.method === 'PUT')).toBe(false)
})

test('shows the server error when the test fails', async () => {
  const { user } = renderSso(off, {
    'POST /api/v1/settings/oidc/test': () => reply(400, { code: 'invalid_oidc', message: 'invalid single sign-on configuration: could not read the discovery document' }),
  })
  await user.type(await screen.findByLabelText('Issuer URL'), 'https://nope.example.com')
  await user.click(screen.getByRole('button', { name: 'Test connection' }))
  expect(await screen.findByRole('alert')).toHaveTextContent('could not read the discovery document')
})

test('is read-only when the deployment sets it', async () => {
  renderSso({ ...fromConsole, source: 'helm' })
  expect(await screen.findByText('Set by Helm')).toBeInTheDocument()
  expect(screen.getByText('https://idp.example.com')).toBeInTheDocument()
  expect(screen.queryByRole('button', { name: 'Save and apply' })).not.toBeInTheDocument()
  expect(screen.queryByLabelText('Issuer URL')).not.toBeInTheDocument()
})

test('turns single sign-on off after confirming', async () => {
  const { user, api } = renderSso(fromConsole, { 'DELETE /api/v1/settings/oidc': () => reply(204) })
  await user.click(await screen.findByRole('button', { name: 'Turn off single sign-on' }))
  await user.click(await screen.findByRole('button', { name: 'Turn off' }))
  await waitFor(() => expect(api.calls.some((c) => c.method === 'DELETE')).toBe(true))
})
