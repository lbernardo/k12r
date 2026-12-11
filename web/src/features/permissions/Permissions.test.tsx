import { screen, within } from '@testing-library/react'
import { RequireAuth } from '@/lib/auth'
import { admin, clusters } from '@/test/fixtures'
import { mockApi, reply } from '@/test/mockApi'
import { renderRoutes } from '@/test/render'
import { PermissionDetailPage } from './PermissionDetailPage'
import { PermissionFormPage } from './PermissionFormPage'

const routes = [
  { path: '/permissions/new', element: <RequireAuth><PermissionFormPage /></RequireAuth> },
  { path: '/permissions/:name', element: <RequireAuth><PermissionDetailPage /></RequireAuth> },
]

const preview = {
  matchedClusters: ['dev'],
  grants: [{ user: 'alice', cluster: 'dev', rolePermission: 'dev-view', source: 'group:devs' }],
  objects: {
    dev: [{ apiVersion: 'rbac.authorization.k8s.io/v1', kind: 'RoleBinding', metadata: { name: 'k12r:dev-view', namespace: 'team-a' } }],
  },
}

function api() {
  return mockApi({
    'GET /api/v1/me': admin,
    'GET /api/v1/clusters': { items: clusters },
    'GET /api/v1/users': { items: [{ metadata: { name: 'carol' }, spec: { email: 'c@acme.com' } }] },
    'GET /api/v1/groups': { items: [{ metadata: { name: 'sre' }, spec: {} }] },
    'POST /api/v1/rolepermissions/preview': preview,
    'POST /api/v1/rolepermissions': (body: unknown) => reply(201, { ...(body as object), metadata: { name: 'dev-view', resourceVersion: '1' } }),
    // The detail page opened after saving refetches the object.
    'GET /api/v1/rolepermissions/dev-view': {
      metadata: { name: 'dev-view', resourceVersion: '1' },
      spec: { clusters: { names: ['dev'] }, namespaces: ['team-a'], clusterRoleRef: 'view' },
    },
  })
}

test('creates a permission that reuses a ClusterRole, after previewing it', async () => {
  const { calls } = api()
  const { user, router } = renderRoutes(routes, '/permissions/new')
  await user.type(await screen.findByLabelText('Name'), 'dev-view')
  await user.type(screen.getByLabelText('Clusters by name'), 'dev{Enter}')
  await user.type(screen.getByLabelText('Namespaces'), 'team-a{Enter}')
  await user.click(screen.getByRole('button', { name: 'Preview' }))

  const result = await screen.findByRole('region', { name: 'Preview' })
  expect(within(result).getByText(/kind: RoleBinding/)).toBeInTheDocument()
  expect(within(result).getByRole('row', { name: /alice/ })).toHaveTextContent(/group devs.*permission dev-view.*cluster dev/)
  expect(calls.find((c) => c.path === '/api/v1/rolepermissions/preview')!.body).toEqual({
    metadata: { name: 'dev-view' },
    spec: { clusters: { names: ['dev'] }, namespaces: ['team-a'], clusterRoleRef: 'view' },
  })

  await user.click(screen.getByRole('button', { name: 'Create permission' }))
  await screen.findByRole('heading', { name: 'dev-view' })
  expect(router.state.location.pathname).toBe('/permissions/dev-view')
})

test('builds inline rules', async () => {
  const { calls } = api()
  const { user } = renderRoutes(routes, '/permissions/new')
  await user.type(await screen.findByLabelText('Name'), 'pod-reader')
  await user.type(screen.getByLabelText('Clusters by label'), 'env=dev{Enter}')
  await user.click(screen.getByLabelText(/^All namespaces/))
  await user.click(screen.getByLabelText('Custom rules'))
  await user.type(screen.getByLabelText('Resources'), 'pods,pods/log{Enter}')
  await user.click(screen.getByRole('button', { name: 'Read only' }))
  await user.click(screen.getByRole('button', { name: 'Create permission' }))

  await screen.findByRole('heading', { name: 'dev-view' })
  expect(calls.find((c) => c.path === '/api/v1/rolepermissions')!.body).toEqual({
    metadata: { name: 'pod-reader' },
    spec: {
      clusters: { selector: { matchLabels: { env: 'dev' } } },
      namespaces: ['*'],
      rules: [{ apiGroups: [''], resources: ['pods', 'pods/log'], verbs: ['get', 'list', 'watch'] }],
    },
  })
})

test('refuses to submit an incomplete permission', async () => {
  const { calls } = api()
  const { user } = renderRoutes(routes, '/permissions/new')
  await user.type(await screen.findByLabelText('Name'), 'half')
  await user.click(screen.getByRole('button', { name: 'Create permission' }))
  expect(screen.getByText('Choose clusters by name, by label, or both.')).toBeInTheDocument()
  expect(calls.some((c) => c.path === '/api/v1/rolepermissions')).toBe(false)
})

test('makes a permission requestable, with a limit and approvers', async () => {
  const { calls } = api()
  const { user } = renderRoutes(routes, '/permissions/new')
  await user.type(await screen.findByLabelText('Name'), 'prod-view')
  await user.type(screen.getByLabelText('Clusters by name'), 'dev{Enter}')
  await user.click(screen.getByLabelText(/^All namespaces/))

  expect(screen.queryByLabelText('Longest request')).not.toBeInTheDocument()
  await user.click(screen.getByLabelText(/^Users can request this permission/))
  await user.type(screen.getByLabelText('Longest request'), '2h')
  await user.click(screen.getByLabelText('Approver groups'))
  await user.click(await screen.findByRole('option', { name: 'sre' }))
  await user.type(screen.getByLabelText('Approver users'), 'carol{Enter}')
  await user.click(screen.getByRole('button', { name: 'Create permission' }))

  await screen.findByRole('heading', { name: 'dev-view' })
  expect(calls.find((c) => c.path === '/api/v1/rolepermissions')!.body).toEqual({
    metadata: { name: 'prod-view' },
    spec: {
      clusters: { names: ['dev'] },
      namespaces: ['*'],
      clusterRoleRef: 'view',
      requestable: true,
      maxRequestDuration: '2h',
      approvers: { users: ['carol'], groups: ['sre'] },
    },
  })
})

test('refuses a maximum duration that is not a duration', async () => {
  const { calls } = api()
  const { user } = renderRoutes(routes, '/permissions/new')
  await user.type(await screen.findByLabelText('Name'), 'prod-view')
  await user.type(screen.getByLabelText('Clusters by name'), 'dev{Enter}')
  await user.click(screen.getByLabelText(/^All namespaces/))
  await user.click(screen.getByLabelText(/^Users can request this permission/))
  await user.type(screen.getByLabelText('Longest request'), 'soon')
  await user.click(screen.getByRole('button', { name: 'Create permission' }))
  expect(screen.getByText(/Write a duration such as/)).toBeInTheDocument()
  expect(calls.some((c) => c.path === '/api/v1/rolepermissions')).toBe(false)
})

test('shows which clusters the selection matches and offers the existing ones', async () => {
  api()
  const { user } = renderRoutes(routes, '/permissions/new')
  expect(await screen.findByText('No cluster matches yet')).toBeInTheDocument()
  await user.click(screen.getByLabelText('Clusters by name'))
  expect(screen.getAllByRole('option').map((o) => o.textContent)).toEqual(['dev', 'prod-br'])
  await user.click(screen.getByRole('option', { name: 'dev' }))
  expect(await screen.findByText('Matches 1 cluster now')).toBeInTheDocument()
  await user.click(screen.getByLabelText('Clusters by label'))
  expect(screen.getAllByRole('option').map((o) => o.textContent)).toEqual(['env=dev', 'env=prod'])
})

test('picks a level, then imports custom rules from YAML', async () => {
  const { calls } = api()
  const { user } = renderRoutes(routes, '/permissions/new')
  await user.type(await screen.findByLabelText('Name'), 'reader')
  await user.type(screen.getByLabelText('Clusters by name'), 'dev{Enter}')
  await user.click(screen.getByLabelText(/^All namespaces/))
  await user.click(screen.getByLabelText('Edit'))
  await user.click(screen.getByLabelText('Custom rules'))
  await user.click(screen.getByRole('button', { name: 'Import from YAML' }))
  await user.click(screen.getByLabelText('YAML'))
  await user.paste('kind: Role\nrules:\n- apiGroups: [""]\n  resources: [configmaps]\n  verbs: [get]\n')
  await user.click(screen.getByRole('button', { name: 'Import rules' }))
  await user.click(screen.getByRole('button', { name: 'Create permission' }))

  await screen.findByRole('heading', { name: 'dev-view' })
  expect(calls.find((c) => c.path === '/api/v1/rolepermissions')!.body).toMatchObject({
    spec: { rules: [{ apiGroups: [''], resources: ['configmaps'], verbs: ['get'] }] },
  })
})
