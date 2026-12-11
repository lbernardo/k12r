import { screen, within } from '@testing-library/react'
import { RequireAuth } from '@/lib/auth'
import { admin } from '@/test/fixtures'
import { mockApi, reply } from '@/test/mockApi'
import { renderRoutes } from '@/test/render'
import { NotificationsSettings } from './NotificationsSettings'

const slack = {
  id: 'ch_1', name: 'ops-slack', kind: 'slack', enabled: true, events: ['request.created'], target: 'hooks.slack.com',
  allowPrivate: false, secretsSet: ['url'], lastOK: false, lastError: 'the server answered 500', lastAttemptAt: '2026-12-08T12:00:00Z', createdAt: '2026-12-01T00:00:00Z',
}
const list = { items: [slack], events: ['request.created', 'request.approved', 'request.denied', 'request.revoked', 'request.expired'] }

function setup(extra: Record<string, unknown> = {}) {
  const api = mockApi({ 'GET /api/v1/me': admin, 'GET /api/v1/notifications/channels': list, ...extra })
  const view = renderRoutes([{ path: '/settings/notifications', element: <RequireAuth><NotificationsSettings /></RequireAuth> }], '/settings/notifications')
  return { api, ...view }
}

test('lists channels with their last delivery error and never a secret URL', async () => {
  setup()
  expect(await screen.findByText('ops-slack')).toBeInTheDocument()
  expect(screen.getByText('Failed')).toBeInTheDocument()
  expect(screen.getByText(/the server answered 500/)).toBeInTheDocument()
  expect(screen.queryByText(/hooks\.slack\.com\/services/)).not.toBeInTheDocument()
})

test('send test reports the server answer', async () => {
  const { user, api } = setup({ 'POST /api/v1/notifications/channels/ch_1/test': () => reply(502, { code: 'delivery_failed', message: 'the server answered 403' }) })
  await user.click(await screen.findByRole('button', { name: 'Send test' }))
  expect(await screen.findByText('the server answered 403')).toBeInTheDocument()
  expect(api.calls.some((c) => c.method === 'POST' && c.path.endsWith('/ch_1/test'))).toBe(true)
})

test('creates a webhook and shows the generated secret once', async () => {
  const { user, api } = setup({
    'POST /api/v1/notifications/channels': () => reply(201, { ...slack, id: 'ch_2', name: 'siem', kind: 'webhook', generatedSecret: 'whsec_abc123' }),
  })
  await user.click(await screen.findByRole('button', { name: 'Add channel' }))
  const dialog = await screen.findByRole('dialog')
  await user.selectOptions(within(dialog).getByLabelText('Type'), 'webhook')
  await user.type(within(dialog).getByLabelText('Name'), 'siem')
  await user.type(within(dialog).getByLabelText('Webhook URL'), 'https://siem.example.com/in')
  await user.click(within(dialog).getByRole('button', { name: 'Save' }))
  expect(await screen.findByText('whsec_abc123')).toBeInTheDocument()
  const post = api.calls.find((c) => c.method === 'POST' && c.path === '/api/v1/notifications/channels')!
  expect(post.body).toMatchObject({ name: 'siem', kind: 'webhook', url: 'https://siem.example.com/in', events: ['request.created'] })
})

test('shows a field error from the server next to the input', async () => {
  const { user } = setup({
    'POST /api/v1/notifications/channels': () =>
      reply(422, { code: 'invalid', message: 'the URL must start with https://', details: { causes: [{ field: 'url', message: 'the URL must start with https://' }] } }),
  })
  await user.click(await screen.findByRole('button', { name: 'Add channel' }))
  const dialog = await screen.findByRole('dialog')
  await user.type(within(dialog).getByLabelText('Name'), 'x')
  await user.type(within(dialog).getByLabelText('Incoming webhook URL'), 'http://hooks.slack.com/x')
  await user.click(within(dialog).getByRole('button', { name: 'Save' }))
  expect(await within(dialog).findByText('the URL must start with https://')).toBeInTheDocument()
})
