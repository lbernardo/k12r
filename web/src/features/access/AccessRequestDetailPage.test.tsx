import { screen, within } from '@testing-library/react'
import { RequireAuth } from '@/lib/auth'
import { admin, plain, request, viewer } from '@/test/fixtures'
import { mockApi, reply } from '@/test/mockApi'
import { renderRoutes } from '@/test/render'
import { AccessRequestDetailPage } from './AccessRequestDetailPage'

const routes = [{ path: '/access/:name', element: <RequireAuth><AccessRequestDetailPage /></RequireAuth> }]
const path = '/access/alice-prod-view-x7k2'
const url = 'GET /api/v1/accessrequests/alice-prod-view-x7k2'

test('an approver approves with a comment', async () => {
  const decided = request({ state: 'Approved', reviewedBy: 'root', reviewComment: 'go ahead', reviewedAt: '2026-12-08T12:00:00Z', expiresAt: '2026-12-08T14:00:00Z', canRevoke: true })
  const { calls } = mockApi({
    'GET /api/v1/me': admin,
    [url]: request({ canReview: true, canRevoke: true }),
    'POST /api/v1/accessrequests/alice-prod-view-x7k2/approve': decided,
  })
  const { user } = renderRoutes(routes, path)
  expect(await screen.findByText('INC-1234 investigation')).toBeInTheDocument()
  expect(screen.getByText('Pending')).toBeInTheDocument()

  await user.click(screen.getByRole('button', { name: 'Approve' }))
  const dialog = await screen.findByRole('dialog')
  await user.type(within(dialog).getByLabelText('Comment (optional)'), 'go ahead')
  await user.click(within(dialog).getByRole('button', { name: 'Approve' }))

  expect(await screen.findByText('Approved')).toBeInTheDocument()
  expect(screen.getByText('go ahead')).toBeInTheDocument()
  expect(screen.queryByRole('button', { name: 'Approve' })).not.toBeInTheDocument()
  expect(calls.find((c) => c.method === 'POST')!.body).toEqual({ comment: 'go ahead' })
})

test('denying needs a comment', async () => {
  const { calls } = mockApi({
    'GET /api/v1/me': admin,
    [url]: request({ canReview: true, canRevoke: true }),
    'POST /api/v1/accessrequests/alice-prod-view-x7k2/deny': request({ state: 'Denied', reviewedBy: 'root', reviewComment: 'use staging' }),
  })
  const { user } = renderRoutes(routes, path)
  await user.click(await screen.findByRole('button', { name: 'Deny' }))
  const dialog = await screen.findByRole('dialog')
  await user.click(within(dialog).getByRole('button', { name: 'Deny' }))
  expect(await within(dialog).findByText('Say why you are denying so the requester knows what to do next')).toBeInTheDocument()
  expect(calls.filter((c) => c.method === 'POST')).toHaveLength(0)

  await user.type(within(dialog).getByLabelText('Comment'), 'use staging')
  await user.click(within(dialog).getByRole('button', { name: 'Deny' }))
  expect(await screen.findByText('Denied')).toBeInTheDocument()
  expect(calls.find((c) => c.method === 'POST')!.body).toEqual({ comment: 'use staging' })
})

test('the requester cancels a pending request', async () => {
  const { calls } = mockApi({
    'GET /api/v1/me': plain,
    [url]: request({ canRevoke: true }),
    'POST /api/v1/accessrequests/alice-prod-view-x7k2/revoke': request({ state: 'Revoked', message: 'cancelled by requester', reviewedBy: 'alice' }),
  })
  const { user } = renderRoutes(routes, path)
  expect(screen.queryByRole('button', { name: 'Approve' })).not.toBeInTheDocument()
  await user.click(await screen.findByRole('button', { name: 'Cancel request' }))
  const dialog = await screen.findByRole('dialog')
  await user.click(within(dialog).getByRole('button', { name: 'Cancel request' }))
  expect(await screen.findByText('Revoked')).toBeInTheDocument()
  expect(calls.find((c) => c.method === 'POST')!.path).toBe('/api/v1/accessrequests/alice-prod-view-x7k2/revoke')
})

test('an approver revokes active access', async () => {
  mockApi({
    'GET /api/v1/me': admin,
    [url]: request({ state: 'Approved', expiresAt: '2026-12-08T14:00:00Z', reviewedBy: 'bob', canRevoke: true }),
  })
  const { user } = renderRoutes(routes, path)
  await user.click(await screen.findByRole('button', { name: 'Revoke access' }))
  expect(await within(await screen.findByRole('dialog')).findByText(/alice loses prod-view immediately/)).toBeInTheDocument()
})

test('shows a server refusal inside the dialog', async () => {
  mockApi({
    'GET /api/v1/me': admin,
    [url]: request({ canReview: true, canRevoke: true }),
    'POST /api/v1/accessrequests/alice-prod-view-x7k2/approve': reply(409, { code: 'not_pending', message: 'this request is not waiting for a decision' }),
  })
  const { user } = renderRoutes(routes, path)
  await user.click(await screen.findByRole('button', { name: 'Approve' }))
  const dialog = await screen.findByRole('dialog')
  await user.click(within(dialog).getByRole('button', { name: 'Approve' }))
  expect(await within(dialog).findByText('this request is not waiting for a decision')).toBeInTheDocument()
})

test('viewers read a request without actions, and unknown requests say so', async () => {
  mockApi({ 'GET /api/v1/me': viewer, [url]: request() })
  renderRoutes(routes, path)
  expect(await screen.findByText('INC-1234 investigation')).toBeInTheDocument()
  expect(screen.getByRole('link', { name: 'prod-view' })).toHaveAttribute('href', '/permissions/prod-view')
  expect(screen.queryByRole('button')).not.toBeInTheDocument()
})

test('an unknown request shows the server message', async () => {
  mockApi({ 'GET /api/v1/me': plain, [url]: reply(404, { code: 'not_found', message: 'accessrequests alice-prod-view-x7k2 not found' }) })
  renderRoutes(routes, path)
  expect(await screen.findByText('accessrequests alice-prod-view-x7k2 not found')).toBeInTheDocument()
})
