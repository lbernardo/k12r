import { screen } from '@testing-library/react'
import { RequireAuth } from '@/lib/auth'
import { offer, plain, request } from '@/test/fixtures'
import { mockApi, reply } from '@/test/mockApi'
import { renderRoutes } from '@/test/render'
import { RequestAccessPage } from './RequestAccessPage'

const routes = [
  { path: '/access/new', element: <RequireAuth><RequestAccessPage /></RequireAuth> },
  { path: '/access/:name', element: <p>request page</p> },
]

test('asks for access and opens the new request', async () => {
  const { calls } = mockApi({
    'GET /api/v1/me': plain,
    'GET /api/v1/requestable-permissions': { items: [offer(), offer({ name: 'prod-edit', maxDuration: '1h0m0s' })] },
    'POST /api/v1/accessrequests': (body: unknown) => reply(201, request({ reason: (body as { reason: string }).reason })),
  })
  const { user, router } = renderRoutes(routes, '/access/new')
  await screen.findByLabelText('Permission')
  expect(screen.getByText('bob')).toBeInTheDocument()
  expect(screen.getByText('group:leads')).toBeInTheDocument()

  await user.clear(screen.getByLabelText('Duration'))
  await user.type(screen.getByLabelText('Duration'), '2h')
  await user.type(screen.getByLabelText('Reason'), 'INC-1234 investigation')
  await user.click(screen.getByRole('button', { name: 'Request access' }))

  await screen.findByText('request page')
  expect(router.state.location.pathname).toBe('/access/alice-prod-view-x7k2')
  expect(calls.find((c) => c.method === 'POST')!.body).toEqual({
    rolePermission: 'prod-view',
    duration: '7200s',
    reason: 'INC-1234 investigation',
  })
})

test('explains what is wrong before sending anything', async () => {
  const { calls } = mockApi({ 'GET /api/v1/me': plain, 'GET /api/v1/requestable-permissions': { items: [offer()] } })
  const { user } = renderRoutes(routes, '/access/new')
  await user.clear(await screen.findByLabelText('Duration'))
  await user.type(screen.getByLabelText('Duration'), '5h')
  await user.click(screen.getByRole('button', { name: 'Request access' }))

  expect(await screen.findByText('The longest request for prod-view is 4h')).toBeInTheDocument()
  expect(screen.getByText('Say why you need access so approvers can decide')).toBeInTheDocument()
  expect(calls.filter((c) => c.method === 'POST')).toHaveLength(0)
})

test('shows the server message when the request is refused', async () => {
  mockApi({
    'GET /api/v1/me': plain,
    'GET /api/v1/requestable-permissions': { items: [offer()] },
    'POST /api/v1/accessrequests': reply(409, { code: 'duplicate_request', message: 'you already have a pending request for prod-view' }),
  })
  const { user } = renderRoutes(routes, '/access/new')
  await user.type(await screen.findByLabelText('Reason'), 'again')
  await user.click(screen.getByRole('button', { name: 'Request access' }))
  expect(await screen.findByText('you already have a pending request for prod-view')).toBeInTheDocument()
})

test('says so when nothing can be requested', async () => {
  mockApi({ 'GET /api/v1/me': plain, 'GET /api/v1/requestable-permissions': { items: [] } })
  renderRoutes(routes, '/access/new')
  expect(await screen.findByText('Nothing can be requested yet')).toBeInTheDocument()
})
