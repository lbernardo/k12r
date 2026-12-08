import { screen } from '@testing-library/react'
import { mockApi, reply } from '@/test/mockApi'
import { renderRoutes } from '@/test/render'
import { viewer } from '@/test/fixtures'
import { loginPath, RequireAuth, RequireRole, safeNext } from './auth'

test('safeNext only keeps same-site paths', () => {
  expect(safeNext('/cli/login?port=1')).toBe('/cli/login?port=1')
  for (const bad of [null, '', 'https://evil.example', '//evil.example', '/\\evil.example', 'clusters']) {
    expect(safeNext(bad)).toBe('/')
  }
})

test('loginPath keeps where the user was going', () => {
  expect(loginPath({ pathname: '/', search: '' })).toBe('/login')
  expect(loginPath({ pathname: '/audit', search: '?user=bob' })).toBe('/login?next=%2Faudit%3Fuser%3Dbob')
})

const routes = [
  { path: '/login', element: <p>login page</p> },
  {
    path: '/',
    element: <RequireAuth><p>console</p></RequireAuth>,
  },
  {
    path: '/settings',
    element: <RequireAuth><RequireRole role="admin"><p>settings</p></RequireRole></RequireAuth>,
  },
]

test('RequireAuth sends anonymous users to the login page', async () => {
  mockApi({ 'GET /api/v1/me': reply(401, { code: 'unauthenticated', message: 'authentication required' }) })
  const { router } = renderRoutes(routes, '/settings')
  expect(await screen.findByText('login page')).toBeInTheDocument()
  expect(router.state.location.search).toBe('?next=%2Fsettings')
})

test('RequireRole explains a missing role', async () => {
  mockApi({ 'GET /api/v1/me': viewer })
  renderRoutes(routes, '/settings')
  expect(await screen.findByText("You can't open this page")).toBeInTheDocument()
  expect(screen.queryByText('settings')).not.toBeInTheDocument()
})
