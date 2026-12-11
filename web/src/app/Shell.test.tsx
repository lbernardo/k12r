import { screen } from '@testing-library/react'
import { RequireAuth } from '@/lib/auth'
import { admin, clusters, plain, request, viewer } from '@/test/fixtures'
import { mockApi } from '@/test/mockApi'
import { renderRoutes } from '@/test/render'
import { visibleNav } from './nav'
import { Shell } from './Shell'

test('the rail shows what each role can open', () => {
  const labels = (me: typeof admin) => visibleNav(me).map((i) => i.label)
  expect(labels(plain)).toEqual(['Overview', 'Clusters', 'Access requests', 'Audit log'])
  expect(labels(viewer)).toEqual(['Overview', 'Clusters', 'Access requests', 'Users', 'Groups', 'Permissions', 'Audit log'])
  expect(labels(admin)).toEqual(['Overview', 'Clusters', 'Access requests', 'Users', 'Groups', 'Permissions', 'Audit log', 'Settings'])
})

const routes = [
  {
    element: <RequireAuth><Shell /></RequireAuth>,
    children: [
      { index: true, element: <p>overview page</p> },
      { path: 'clusters/:name', element: <p>cluster page</p> },
    ],
  },
]

test('⌘K finds a cluster and opens it', async () => {
  mockApi({ 'GET /api/v1/me': admin, 'GET /api/v1/clusters': { items: clusters } })
  const { user, router } = renderRoutes(routes, '/')
  await screen.findByText('overview page')
  expect(screen.getByRole('navigation', { name: 'Main' })).toHaveTextContent('Settings')

  await user.keyboard('{Control>}k{/Control}')
  await user.type(await screen.findByPlaceholderText('Search clusters and pages…'), 'prod')
  await screen.findByText('prod-br')
  await user.keyboard('{Enter}')

  expect(await screen.findByText('cluster page')).toBeInTheDocument()
  expect(router.state.location.pathname).toBe('/clusters/prod-br')
})

test('the rail badges requests waiting for your review', async () => {
  mockApi({
    'GET /api/v1/me': plain,
    'GET /api/v1/clusters': { items: clusters },
    'GET /api/v1/accessrequests': { items: [request({ canReview: true }), request({ name: 'b', canReview: true })] },
  })
  renderRoutes(routes, '/')
  expect(await screen.findByText('2 to review')).toBeInTheDocument()
})

test('the sidebar collapses and remembers the choice', async () => {
  localStorage.removeItem('k12r.sidebar')
  mockApi({ 'GET /api/v1/me': admin, 'GET /api/v1/clusters': { items: clusters } })
  const { user } = renderRoutes(routes, '/')
  await screen.findByText('overview page')
  const toggle = screen.getByRole('button', { name: /sidebar/i })
  const was = toggle.getAttribute('aria-expanded')
  await user.click(toggle)
  expect(screen.getByRole('button', { name: /sidebar/i })).toHaveAttribute('aria-expanded', was === 'true' ? 'false' : 'true')
  expect(localStorage.getItem('k12r.sidebar')).toBe(was === 'true' ? 'collapsed' : 'expanded')
  localStorage.removeItem('k12r.sidebar')
})
