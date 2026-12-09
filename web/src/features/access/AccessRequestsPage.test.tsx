import { screen, within } from '@testing-library/react'
import { RequireAuth } from '@/lib/auth'
import { requestTone } from '@/ui/Status'
import { admin, plain, request } from '@/test/fixtures'
import { mockApi } from '@/test/mockApi'
import { renderRoutes } from '@/test/render'
import { AccessRequestsPage } from './AccessRequestsPage'

const routes = [{ path: '/access', element: <RequireAuth><AccessRequestsPage /></RequireAuth> }]

const byScope = (data: Record<string, unknown[]>) => (_body: unknown, url: URL) => ({ items: data[url.searchParams.get('scope') ?? ''] ?? [] })

test('shows my requests with their state', async () => {
  mockApi({
    'GET /api/v1/me': plain,
    'GET /api/v1/accessrequests': byScope({ mine: [request({ state: 'Approved', expiresAt: '2026-12-08T14:00:00Z' })], review: [] }),
  })
  renderRoutes(routes, '/access')
  expect(await screen.findByText('prod-view')).toBeInTheDocument()
  expect(screen.getByText('2h')).toBeInTheDocument()
  expect(screen.getByText('INC-1234 investigation')).toBeInTheDocument()
  expect(within(screen.getByRole('table')).getByText('Approved')).toBeInTheDocument()
  expect(screen.getByRole('link', { name: /prod-view/ })).toHaveAttribute('href', '/access/alice-prod-view-x7k2')
  expect(screen.getByRole('link', { name: 'Request access' })).toHaveAttribute('href', '/access/new')
  expect(screen.queryByRole('tab', { name: 'All requests' })).not.toBeInTheDocument()
})

test('invites to request access when there is nothing yet', async () => {
  mockApi({ 'GET /api/v1/me': plain, 'GET /api/v1/accessrequests': byScope({}) })
  renderRoutes(routes, '/access')
  expect(await screen.findByText("You haven't requested access yet")).toBeInTheDocument()
})

test('the review tab shows pending requests first and can switch state', async () => {
  const { calls } = mockApi({
    'GET /api/v1/me': plain,
    'GET /api/v1/accessrequests': byScope({ mine: [], review: [request({ user: 'dave', canReview: true })] }),
  })
  const { user } = renderRoutes(routes, '/access?tab=review')
  expect(await screen.findByRole('tab', { name: 'To review (1)' })).toHaveAttribute('aria-selected', 'true')
  expect(await screen.findByText('dave')).toBeInTheDocument()
  expect(calls.some((c) => c.path.includes('scope=review&state=Pending'))).toBe(true)

  await user.selectOptions(screen.getByLabelText('State'), 'Approved')
  await screen.findByText('dave')
  expect(calls.some((c) => c.path.includes('scope=review&state=Approved'))).toBe(true)
})

test('admins also get the all requests tab', async () => {
  mockApi({
    'GET /api/v1/me': admin,
    'GET /api/v1/accessrequests': byScope({ mine: [], review: [], all: [request({ user: 'dave' })] }),
  })
  const { user } = renderRoutes(routes, '/access')
  await user.click(await screen.findByRole('tab', { name: 'All requests' }))
  expect(await screen.findByText('dave')).toBeInTheDocument()
})

test('request states have a tone', () => {
  expect([requestTone('Pending'), requestTone('Approved'), requestTone('Denied'), requestTone('Expired'), requestTone('Revoked')]).toEqual([
    'warn', 'ok', 'danger', 'idle', 'idle',
  ])
})
