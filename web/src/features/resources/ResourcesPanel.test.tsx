import { screen, within } from '@testing-library/react'
import { RequireAuth } from '@/lib/auth'
import { plain } from '@/test/fixtures'
import { mockApi, reply } from '@/test/mockApi'
import { renderRoutes } from '@/test/render'
import { ResourcesPanel } from './ResourcesPanel'

const routes = [{ path: '/r', element: <RequireAuth><ResourcesPanel cluster="dev" /></RequireAuth> }]

const pod = (name: string, extra: Record<string, unknown> = {}, ns = 'default') => ({
  // like the items of a real list: no apiVersion or kind
  metadata: { name, namespace: ns, creationTimestamp: '2020-01-01T00:00:00Z', managedFields: [{ manager: 'kubelet' }] },
  status: { phase: 'Running', containerStatuses: [{ ready: true, restartCount: 0 }, { ready: true, restartCount: 0 }] },
  ...extra,
})
const crashing = pod('crash-1', {
  status: { phase: 'Running', containerStatuses: [{ ready: false, restartCount: 7, state: { waiting: { reason: 'CrashLoopBackOff' } } }] },
})

const base = {
  'GET /api/v1/me': plain,
  'GET /api/v1/clusters/dev/kube/api/v1/namespaces': { items: [{ metadata: { name: 'default' } }, { metadata: { name: 'prod' } }] },
  'GET /api/v1/clusters/dev/kube/api/v1/namespaces/default/pods': { items: [pod('web-1'), crashing] },
  'GET /api/v1/clusters/dev/kube/api/v1/pods': { items: [pod('web-1'), pod('api-1', {}, 'prod')] },
}

test('lists pods with their columns and the stuck status', async () => {
  mockApi(base)
  renderRoutes(routes, '/r')
  const table = await screen.findByRole('table')
  for (const h of ['Name', 'Ready', 'Status', 'Restarts', 'Age']) expect(within(table).getByRole('columnheader', { name: h })).toBeInTheDocument()
  expect(within(table).getByText('web-1')).toBeInTheDocument()
  expect(within(table).getByText('2/2')).toBeInTheDocument()
  expect(within(table).getByText('CrashLoopBackOff')).toBeInTheDocument()
})

test('all namespaces lists across the cluster and adds a namespace column', async () => {
  const { calls } = mockApi(base)
  const { user } = renderRoutes(routes, '/r')
  await screen.findByText('web-1')
  await user.selectOptions(screen.getByLabelText('Namespace'), 'All namespaces')
  expect(await screen.findByText('api-1')).toBeInTheDocument()
  expect(calls.some((c) => c.path === '/api/v1/clusters/dev/kube/api/v1/pods')).toBe(true)
  expect(screen.getByRole('columnheader', { name: 'Namespace' })).toBeInTheDocument()
})

test('the filter hides rows whose name does not match', async () => {
  mockApi(base)
  const { user } = renderRoutes(routes, '/r')
  await screen.findByText('web-1')
  await user.type(screen.getByLabelText('Filter by name'), 'crash')
  expect(screen.queryByText('web-1')).not.toBeInTheDocument()
  expect(screen.getByText('crash-1')).toBeInTheDocument()
})

test('switching the kind requests that kind', async () => {
  const { calls } = mockApi({
    ...base,
    'GET /api/v1/clusters/dev/kube/apis/apps/v1/namespaces/default/deployments': { items: [] },
  })
  const { user } = renderRoutes(routes, '/r')
  await screen.findByText('web-1')
  await user.selectOptions(screen.getByLabelText('Kind'), 'Deployments')
  expect(await screen.findByText(/No Deployments in default/)).toBeInTheDocument()
  expect(calls.some((c) => c.path === '/api/v1/clusters/dev/kube/apis/apps/v1/namespaces/default/deployments')).toBe(true)
})

test('a row opens the drawer with the YAML and pod actions', async () => {
  mockApi(base)
  const { user, router } = renderRoutes(routes, '/r')
  await user.click(await screen.findByRole('button', { name: 'web-1' }))
  expect(router.state.location.search).toBe('?obj=web-1')
  const dialog = await screen.findByRole('dialog')
  expect(dialog).toHaveTextContent('kind: Pod')
  expect(dialog).toHaveTextContent('apiVersion: v1')
  expect(dialog).not.toHaveTextContent('managedFields')
  expect(within(dialog).getByRole('link', { name: 'Logs' })).toHaveAttribute('href', '/clusters/dev/logs/default/web-1')
  const term = within(dialog).getByRole('link', { name: 'Terminal' })
  expect(term).toHaveAttribute('href', '/clusters/dev/terminal/default/web-1')
  expect(term).toHaveAttribute('target', '_blank')
})

test('a cluster refusal is shown with a retry', async () => {
  mockApi({
    ...base,
    'GET /api/v1/clusters/dev/kube/api/v1/namespaces/default/pods': () =>
      reply(403, { kind: 'Status', code: 403, reason: 'Forbidden', message: 'pods is forbidden: User cannot list pods' }),
  })
  renderRoutes(routes, '/r')
  expect(await screen.findByRole('alert')).toHaveTextContent('pods is forbidden')
  expect(screen.getByRole('button', { name: 'Try again' })).toBeInTheDocument()
})

test('without namespace listing the namespace becomes a text input', async () => {
  const { calls } = mockApi({
    ...base,
    'GET /api/v1/clusters/dev/kube/api/v1/namespaces': () => reply(403, { kind: 'Status', code: 403, reason: 'Forbidden', message: 'no' }),
    'GET /api/v1/clusters/dev/kube/api/v1/namespaces/prod/pods': { items: [pod('api-1', {}, 'prod')] },
  })
  const { user } = renderRoutes(routes, '/r')
  const input = await screen.findByRole('textbox', { name: 'Namespace' })
  await user.clear(input)
  await user.type(input, 'prod')
  expect(await screen.findByText('api-1')).toBeInTheDocument()
  expect(calls.some((c) => c.path === '/api/v1/clusters/dev/kube/api/v1/namespaces/prod/pods')).toBe(true)
})
