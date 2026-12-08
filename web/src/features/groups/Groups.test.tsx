import { screen } from '@testing-library/react'
import { RequireAuth } from '@/lib/auth'
import { admin, viewer } from '@/test/fixtures'
import { mockApi, reply } from '@/test/mockApi'
import { renderRoutes } from '@/test/render'
import { GroupDetailPage } from './GroupDetailPage'
import { GroupFormPage } from './GroupFormPage'

const routes = [
  { path: '/groups/new', element: <RequireAuth><GroupFormPage /></RequireAuth> },
  { path: '/groups/:name', element: <RequireAuth><GroupDetailPage /></RequireAuth> },
]

test('creates a group from members, IdP groups and permissions', async () => {
  const { calls } = mockApi({
    'GET /api/v1/me': admin,
    'GET /api/v1/users': { items: [{ metadata: { name: 'alice' }, spec: { email: 'alice@acme.com' } }] },
    'GET /api/v1/rolepermissions': { items: [] },
    'POST /api/v1/groups': (body: unknown) => reply(201, { ...(body as object), metadata: { name: 'devs', resourceVersion: '1' } }),
    'GET /api/v1/groups/devs': { metadata: { name: 'devs', resourceVersion: '1' }, spec: { members: ['alice'] } },
  })
  const { user, router } = renderRoutes(routes, '/groups/new')
  await user.type(await screen.findByLabelText('Name'), 'devs')
  await user.type(screen.getByLabelText('Members'), 'alice{Enter}')
  await user.type(screen.getByLabelText('Identity provider groups'), 'acme:eng{Enter}')
  await user.type(screen.getByLabelText('Permissions'), 'dev-edit{Enter}')
  await user.click(screen.getByRole('button', { name: 'Add group' }))

  await screen.findByRole('link', { name: 'alice' })
  expect(router.state.location.pathname).toBe('/groups/devs')
  expect(calls.find((c) => c.method === 'POST')!.body).toEqual({
    metadata: { name: 'devs' },
    spec: { members: ['alice'], oidcGroups: ['acme:eng'], rolePermissions: ['dev-edit'] },
  })
})

test('viewers read a group without admin actions', async () => {
  mockApi({
    'GET /api/v1/me': viewer,
    'GET /api/v1/groups/devs': { metadata: { name: 'devs', resourceVersion: '1' }, spec: { displayName: 'Developers', members: ['alice'], rolePermissions: ['dev-edit'] } },
  })
  renderRoutes(routes, '/groups/devs')
  expect(await screen.findByText('Developers')).toBeInTheDocument()
  expect(screen.getByRole('link', { name: 'dev-edit' })).toHaveAttribute('href', '/permissions/dev-edit')
  expect(screen.queryByRole('button', { name: 'Delete' })).not.toBeInTheDocument()
})
