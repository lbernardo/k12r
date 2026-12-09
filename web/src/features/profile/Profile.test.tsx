import { screen, waitFor, within } from '@testing-library/react'
import { RequireAuth } from '@/lib/auth'
import { plain } from '@/test/fixtures'
import { mockApi, reply } from '@/test/mockApi'
import { renderRoutes } from '@/test/render'
import { ProfilePage } from './ProfilePage'
import { describeAgent } from './SessionsSection'

const routes = [{ path: '/profile', element: <RequireAuth><ProfilePage /></RequireAuth> }]

const sessions = {
  items: [
    { id: 's1', createdAt: '2026-12-08T08:00:00Z', expiresAt: '2026-12-08T20:00:00Z', lastSeenAt: '2026-12-08T11:59:00Z', sourceIP: '10.0.0.1', userAgent: 'Mozilla/5.0 (Macintosh; Intel Mac OS X 15_2) AppleWebKit/605.1.15 Chrome/140.0 Safari/537.36', current: true },
    { id: 's2', createdAt: '2026-12-07T08:00:00Z', expiresAt: '2026-12-08T20:00:00Z', lastSeenAt: '2026-12-07T18:00:00Z', sourceIP: '10.0.0.2', userAgent: 'Mozilla/5.0 (X11; Linux x86_64; rv:140.0) Gecko/20100101 Firefox/140.0', current: false },
  ],
}

test('describeAgent names the browser and the system', () => {
  expect(describeAgent(sessions.items[0]!.userAgent)).toBe('Chrome on macOS')
  expect(describeAgent(sessions.items[1]!.userAgent)).toBe('Firefox on Linux')
  expect(describeAgent('k12r/0.4.0')).toBe('k12r/0.4.0')
})

test('turns on two-factor authentication', async () => {
  let mfa = false
  const { calls } = mockApi({
    'GET /api/v1/me': () => ({ ...plain, mfaEnabled: mfa }),
    'GET /api/v1/clusters': { items: [] },
    'GET /api/v1/me/sessions': sessions,
    'POST /api/v1/me/mfa': { secret: 'JBSWY3DPEHPK3PXP', uri: 'otpauth://totp/k12r:alice?secret=JBSWY3DPEHPK3PXP&issuer=k12r' },
    'POST /api/v1/me/mfa/confirm': () => {
      mfa = true
      return reply(204)
    },
  })
  const { user } = renderRoutes(routes, '/profile')
  const section = await screen.findByRole('region', { name: 'Two-factor authentication' })
  await user.click(within(section).getByRole('button', { name: 'Turn on' }))
  await within(section).findByAltText('QR code for your authenticator app')
  await user.type(within(section).getByLabelText('Authentication code'), '123456')
  await user.click(within(section).getByRole('button', { name: 'Confirm and turn on' }))

  expect(await within(section).findByText('On')).toBeInTheDocument()
  expect(calls.find((c) => c.path === '/api/v1/me/mfa/confirm')!.body).toEqual({ code: '123456' })
})

test('signs out another session', async () => {
  const { calls } = mockApi({
    'GET /api/v1/me': plain,
    'GET /api/v1/clusters': { items: [] },
    'GET /api/v1/me/sessions': sessions,
    'DELETE /api/v1/me/sessions/s2': reply(204),
  })
  const { user } = renderRoutes(routes, '/profile')
  const current = await screen.findByRole('row', { name: /Chrome on macOS/ })
  expect(within(current).getByText('This session')).toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: 'Sign out Firefox on Linux' }))
  await waitFor(() => expect(calls.some((c) => c.method === 'DELETE' && c.path === '/api/v1/me/sessions/s2')).toBe(true))
})
