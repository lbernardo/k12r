import { screen, within } from '@testing-library/react'
import { RequireAuth } from '@/lib/auth'
import type { AuditEvent } from '@/lib/types'
import { admin } from '@/test/fixtures'
import { mockApi } from '@/test/mockApi'
import { renderRoutes } from '@/test/render'
import { AuditPage } from './AuditPage'

const event = (id: number, extra: Partial<AuditEvent> = {}): AuditEvent => ({
  id,
  time: '2026-12-08T10:00:00Z',
  type: 'kube.request',
  username: 'alice',
  groups: ['devs'],
  cluster: 'dev',
  verb: 'delete',
  resource: 'pods',
  namespace: 'team-a',
  name: `web-${id}`,
  statusCode: 403,
  latencyMs: 12,
  details: { reason: 'forbidden' },
  ...extra,
})

const routes = [{ path: '/audit', element: <RequireAuth><AuditPage /></RequireAuth> }]

test('filters through the URL and loads older events', async () => {
  const { calls } = mockApi({
    'GET /api/v1/me': admin,
    'GET /api/v1/clusters': { items: [] },
    'GET /api/v1/audit': (_: unknown, url: URL) =>
      url.searchParams.get('cursor') === 'c2' ? { items: [event(1)] } : { items: [event(3), event(2)], next: 'c2' },
  })
  const { user, router } = renderRoutes(routes, '/audit?status=403')
  const table = await screen.findByRole('table', { name: 'Audit events' })
  expect(within(table).getByText(/web-3/)).toBeInTheDocument()
  expect(calls.find((c) => c.path.startsWith('/api/v1/audit'))!.path).toBe('/api/v1/audit?status=403&limit=50')

  await user.click(screen.getByRole('button', { name: 'Load older events' }))
  expect(await within(table).findByText(/web-1/)).toBeInTheDocument()
  expect(screen.queryByRole('button', { name: 'Load older events' })).not.toBeInTheDocument()

  await user.type(screen.getByLabelText('Namespace'), 'team-a')
  await user.click(screen.getByRole('button', { name: 'Apply filters' }))
  expect(router.state.location.search).toBe('?namespace=team-a&status=403')
})

test('opens an event from the URL in the drawer', async () => {
  mockApi({
    'GET /api/v1/me': admin,
    'GET /api/v1/clusters': { items: [] },
    'GET /api/v1/audit': { items: [event(42)] },
    'GET /api/v1/audit/42': event(42, { requestID: 'req-1' }),
  })
  const { user, router } = renderRoutes(routes, '/audit?event=42')
  const drawer = await screen.findByRole('dialog')
  expect(await within(drawer).findByText('req-1')).toBeInTheDocument()
  expect(within(drawer).getByText(/"reason": "forbidden"/)).toBeInTheDocument()

  await user.keyboard('{Escape}')
  expect(router.state.location.search).toBe('')
})
