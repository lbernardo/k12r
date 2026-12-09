import { screen } from '@testing-library/react'
import { RequireAuth } from '@/lib/auth'
import { clusters, plain, request } from '@/test/fixtures'
import { mockApi } from '@/test/mockApi'
import { renderRoutes } from '@/test/render'
import { OverviewPage } from './OverviewPage'

const routes = [{ path: '/', element: <RequireAuth><OverviewPage /></RequireAuth> }]

test('approvers see what waits for them, linked to the request', async () => {
  mockApi({
    'GET /api/v1/me': plain,
    'GET /api/v1/clusters': { items: clusters },
    'GET /api/v1/audit': { items: [] },
    'GET /api/v1/accessrequests': { items: [request({ user: 'dave', canReview: true })] },
  })
  renderRoutes(routes, '/')
  expect(await screen.findByText('Waiting for your review')).toBeInTheDocument()
  expect(screen.getByRole('link', { name: /dave/ })).toHaveAttribute('href', '/access/alice-prod-view-x7k2')
  expect(screen.getByRole('link', { name: 'Open all' })).toHaveAttribute('href', '/access?tab=review')
})

test('without anything to review the section stays out of the way', async () => {
  mockApi({
    'GET /api/v1/me': plain,
    'GET /api/v1/clusters': { items: [{ ...clusters[1]! }] },
    'GET /api/v1/audit': { items: [] },
    'GET /api/v1/accessrequests': { items: [] },
  })
  renderRoutes(routes, '/')
  expect(await screen.findByText('No clusters for you yet')).toBeInTheDocument()
  expect(screen.queryByText('Waiting for your review')).not.toBeInTheDocument()
  expect(screen.getByRole('link', { name: 'Request access' })).toHaveAttribute('href', '/access/new')
})
