import { screen } from '@testing-library/react'
import { RequireAuth } from '@/lib/auth'
import { admin } from '@/test/fixtures'
import { mockApi } from '@/test/mockApi'
import { renderRoutes } from '@/test/render'
import { SettingsPage } from './SettingsPage'

test('shows how the manager is configured', async () => {
  mockApi({
    'GET /api/v1/me': admin,
    'GET /api/v1/settings': {
      externalURL: 'https://k12r.example.com',
      tunnelAddress: 'k12r.example.com:7443',
      certTTL: '8h0m0s',
      sessionTTL: '12h0m0s',
      auditRetention: '2160h0m0s',
      auditFailClosed: true,
      requireAdminMFA: true,
      oidc: { enabled: true, issuerURL: 'https://idp.example.com', clientID: 'k12r', groupsClaim: 'groups', scopes: ['openid', 'email'], autoProvision: false },
    },
  })
  renderRoutes([{ path: '/settings', element: <RequireAuth><SettingsPage /></RequireAuth> }], '/settings')
  expect(await screen.findByText('https://idp.example.com')).toBeInTheDocument()
  expect(screen.getByText('Required for admins')).toBeInTheDocument()
  expect(screen.getByText('Requests are refused')).toBeInTheDocument()
  expect(screen.getByText('8h0m0s')).toBeInTheDocument()
})
