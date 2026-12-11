import { screen, waitFor, within } from '@testing-library/react'
import { RequireAuth } from '@/lib/auth'
import type { User } from '@/lib/types'
import { admin } from '@/test/fixtures'
import { mockApi, reply } from '@/test/mockApi'
import { renderRoutes } from '@/test/render'
import { UserDetailPage } from './UserDetailPage'
import { UserFormPage } from './UserFormPage'
import { UsersPage } from './UsersPage'

const alice: User = {
  metadata: { name: 'alice', resourceVersion: '3' },
  spec: { email: 'alice@acme.com', displayName: 'Alice', authProvider: 'local', roles: [] },
  status: {
    groups: ['devs'],
    effectivePermissions: [{ cluster: 'dev', rolePermission: 'dev-edit', source: 'group:devs' }],
    lastLogin: '2026-12-08T10:00:00Z',
    mfaEnabled: true,
  },
}

const routes = [
  { path: '/users', element: <RequireAuth><UsersPage /></RequireAuth> },
  { path: '/users/new', element: <RequireAuth><UserFormPage /></RequireAuth> },
  { path: '/users/:name', element: <RequireAuth><UserDetailPage /></RequireAuth> },
]

test('lists users with their sign-in method, roles and two-factor state', async () => {
  mockApi({ 'GET /api/v1/me': admin, 'GET /api/v1/users': { items: [alice] } })
  renderRoutes(routes, '/users')
  const row = await screen.findByRole('row', { name: /alice/ })
  expect(row).toHaveTextContent('alice@acme.com')
  expect(row).toHaveTextContent('Password')
  expect(within(row).getByText('On')).toBeInTheDocument()
  expect(within(row).getByText('Active')).toBeInTheDocument()
  expect(screen.getByRole('link', { name: 'Add user' })).toBeInTheDocument()
})

test('creates a local user with roles, permissions and a password', async () => {
  const { calls } = mockApi({
    'GET /api/v1/me': admin,
    'GET /api/v1/rolepermissions': { items: [{ metadata: { name: 'dev-edit' }, spec: { clusters: { names: ['dev'] }, namespaces: ['*'], clusterRoleRef: 'edit' } }] },
    'POST /api/v1/users': (body: unknown) => reply(201, { ...(body as object), metadata: { name: 'bob', resourceVersion: '1' } }),
    'PUT /api/v1/users/bob/password': reply(204),
    'GET /api/v1/users/bob': { metadata: { name: 'bob', resourceVersion: '1' }, spec: { email: 'bob@acme.com', authProvider: 'local' } },
  })
  const { user, router } = renderRoutes(routes, '/users/new')
  await user.type(await screen.findByLabelText('Name'), 'bob')
  await user.type(screen.getByLabelText('Email'), 'bob@acme.com')
  await user.click(screen.getByLabelText(/^Viewer/))
  await user.type(screen.getByLabelText('Permissions'), 'dev-edit{Enter}')
  await user.type(screen.getByLabelText('Initial password'), 'a long passphrase')
  await user.click(screen.getByRole('button', { name: 'Add user' }))

  await screen.findByText('bob@acme.com')
  expect(router.state.location.pathname).toBe('/users/bob')
  expect(calls.find((c) => c.method === 'POST')!.body).toEqual({
    metadata: { name: 'bob' },
    spec: { email: 'bob@acme.com', authProvider: 'local', roles: ['viewer'], rolePermissions: ['dev-edit'] },
  })
  expect(calls.find((c) => c.method === 'PUT')!.body).toEqual({ password: 'a long passphrase' })
})

test('explains effective permissions and disables a user', async () => {
  const { calls } = mockApi({
    'GET /api/v1/me': admin,
    'GET /api/v1/users/alice': alice,
    'PUT /api/v1/users/alice': (body: unknown) => body,
  })
  const { user } = renderRoutes(routes, '/users/alice')
  const row = await screen.findByRole('row', { name: /dev-edit/ })
  expect(row).toHaveTextContent(/group devs.*permission dev-edit.*cluster dev/)

  await user.click(screen.getByRole('button', { name: 'Disable user' }))
  await user.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Disable user' }))
  await waitFor(() => expect(calls.some((c) => c.method === 'PUT')).toBe(true))
  const put = calls.find((c) => c.method === 'PUT')!
  expect(put.body).toMatchObject({ metadata: { name: 'alice', resourceVersion: '3' }, spec: { disabled: true, email: 'alice@acme.com' } })
})

test('refuses a weak initial password before it creates the user', async () => {
  const { calls } = mockApi({ 'GET /api/v1/me': admin, 'GET /api/v1/rolepermissions': { items: [] } })
  const { user } = renderRoutes(routes, '/users/new')
  await user.type(await screen.findByLabelText('Name'), 'bob')
  await user.type(screen.getByLabelText('Email'), 'bob@acme.com')
  await user.type(screen.getByLabelText('Initial password'), 'password')
  expect(await screen.findByText(/Mix at least three of/)).toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: 'Add user' }))
  expect(calls.some((c) => c.method === 'POST')).toBe(false)
})
