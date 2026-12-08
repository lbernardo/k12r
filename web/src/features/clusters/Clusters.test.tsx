import { screen, within } from '@testing-library/react'
import { RequireAuth } from '@/lib/auth'
import { admin, clusters, plain } from '@/test/fixtures'
import { mockApi, reply } from '@/test/mockApi'
import { renderRoutes } from '@/test/render'
import { ClusterDetailPage } from './ClusterDetailPage'
import { ClusterFormPage } from './ClusterFormPage'
import { ClustersPage } from './ClustersPage'

const routes = [
  { path: '/clusters', element: <RequireAuth><ClustersPage /></RequireAuth> },
  { path: '/clusters/new', element: <RequireAuth><ClusterFormPage /></RequireAuth> },
  { path: '/clusters/:name', element: <RequireAuth><ClusterDetailPage /></RequireAuth> },
]

test('lists clusters, filters through the URL and hides admin actions', async () => {
  mockApi({ 'GET /api/v1/me': plain, 'GET /api/v1/clusters': { items: clusters } })
  const { user, router } = renderRoutes(routes, '/clusters')
  const table = await screen.findByRole('table', { name: 'Clusters' })
  expect(within(table).getByText('Development')).toBeInTheDocument()
  expect(within(table).getByText('Disconnected')).toBeInTheDocument()
  expect(screen.queryByRole('link', { name: 'Add cluster' })).not.toBeInTheDocument()

  await user.type(screen.getByRole('searchbox', { name: 'Filter clusters' }), 'env=prod')
  expect(router.state.location.search).toBe('?q=env%3Dprod')
  expect(within(table).queryByText('Development')).not.toBeInTheDocument()
  expect(within(table).getByText('prod-br')).toBeInTheDocument()
})

test('adds a cluster and opens its agent instructions', async () => {
  const { calls } = mockApi({
    'GET /api/v1/me': admin,
    'GET /api/v1/clusters': { items: clusters },
    'POST /api/v1/clusters': (body: unknown) => reply(201, { ...(body as object), metadata: { name: 'staging', resourceVersion: '1' } }),
    'GET /api/v1/clusters/staging': { metadata: { name: 'staging', resourceVersion: '1' }, spec: {}, status: { phase: 'Pending' } },
  })
  const { user, router } = renderRoutes(routes, '/clusters/new')
  await user.type(await screen.findByLabelText('Name'), 'Bad_Name')
  await user.click(screen.getByRole('button', { name: 'Add cluster' }))
  expect(screen.getByText(/Use lowercase letters/)).toBeInTheDocument()

  await user.clear(screen.getByLabelText('Name'))
  await user.type(screen.getByLabelText('Name'), 'staging')
  await user.type(screen.getByLabelText('Display name'), 'Staging')
  await user.type(screen.getByLabelText('Labels'), 'env=stage{Enter}')
  await user.click(screen.getByRole('button', { name: 'Add cluster' }))

  await screen.findByRole('button', { name: 'Show install command' })
  expect(router.state.location.pathname + router.state.location.search).toBe('/clusters/staging?tab=agent')
  expect(calls.find((c) => c.method === 'POST')!.body).toEqual({
    metadata: { name: 'staging', labels: { env: 'stage' } },
    spec: { displayName: 'Staging' },
  })
})

test('shows who has access and reveals the agent command on request', async () => {
  const { calls } = mockApi({
    'GET /api/v1/me': admin,
    'GET /api/v1/clusters': { items: clusters },
    'GET /api/v1/clusters/dev': { metadata: { name: 'dev', resourceVersion: '7' }, spec: { displayName: 'Development' }, status: { phase: 'Connected' } },
    'GET /api/v1/clusters/dev/access': { items: [{ user: 'alice', rolePermission: 'dev-edit', source: 'group:devs' }] },
    'GET /api/v1/clusters/dev/agent': { cluster: 'dev', token: 's3cr3t', tunnelAddress: 'k12r.example.com:7443', caCert: 'PEM' },
  })
  const { user } = renderRoutes(routes, '/clusters/dev?tab=access')
  const row = await screen.findByRole('row', { name: /alice/ })
  expect(row).toHaveTextContent(/user alice.*group devs.*permission dev-edit.*cluster dev/)

  await user.click(screen.getByRole('tab', { name: 'Agent' }))
  expect(calls.some((c) => c.path.endsWith('/agent'))).toBe(false)
  await user.click(screen.getByRole('button', { name: 'Show install command' }))
  expect(await screen.findByText(/--from-literal=token=s3cr3t/)).toBeInTheDocument()
})
