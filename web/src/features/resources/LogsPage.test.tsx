import { screen, waitFor } from '@testing-library/react'
import { RequireAuth } from '@/lib/auth'
import { plain } from '@/test/fixtures'
import { mockApi, reply } from '@/test/mockApi'
import { renderRoutes } from '@/test/render'
import { LogsPage } from './LogsPage'

const routes = [{ path: '/clusters/:name/logs/:ns/:pod', element: <RequireAuth><LogsPage /></RequireAuth> }]
const podPath = '/api/v1/clusters/dev/kube/api/v1/namespaces/default/pods/web-1'
const pod = { metadata: { name: 'web-1', namespace: 'default' }, spec: { containers: [{ name: 'app' }, { name: 'sidecar' }] } }

function textResponse(text: string) {
  const enc = new TextEncoder()
  return new Response(new ReadableStream({ start(c) { c.enqueue(enc.encode(text)); c.close() } }), { status: 200 })
}

test('shows log lines and defaults to the first container', async () => {
  const { calls } = mockApi({
    'GET /api/v1/me': plain,
    [`GET ${podPath}`]: pod,
    [`GET ${podPath}/log`]: () => textResponse('line one\nline two\n'),
  })
  renderRoutes(routes, '/clusters/dev/logs/default/web-1')
  const out = await screen.findByLabelText('Log output')
  await waitFor(() => expect(out).toHaveTextContent('line two'))
  expect(screen.getByLabelText('Container')).toHaveValue('app')
  expect(calls.some((c) => c.path.includes('/log?') && c.path.includes('container=app') && c.path.includes('follow=true'))).toBe(true)
})

test('changing the container re-requests with it', async () => {
  const { calls } = mockApi({
    'GET /api/v1/me': plain,
    [`GET ${podPath}`]: pod,
    [`GET ${podPath}/log`]: () => textResponse('x\n'),
  })
  const { user } = renderRoutes(routes, '/clusters/dev/logs/default/web-1')
  await screen.findByLabelText('Log output')
  await user.selectOptions(await screen.findByLabelText('Container'), 'sidecar')
  await waitFor(() => expect(calls.some((c) => c.path.includes('container=sidecar'))).toBe(true))
})

test('previous container adds previous=true', async () => {
  const { calls } = mockApi({
    'GET /api/v1/me': plain,
    [`GET ${podPath}`]: pod,
    [`GET ${podPath}/log`]: () => textResponse('x\n'),
  })
  const { user } = renderRoutes(routes, '/clusters/dev/logs/default/web-1')
  await user.click(await screen.findByLabelText('Previous container'))
  await waitFor(() => expect(calls.some((c) => c.path.includes('previous=true'))).toBe(true))
})

test('pause stops appending new text', async () => {
  let push: (s: string) => void = () => {}
  const enc = new TextEncoder()
  mockApi({
    'GET /api/v1/me': plain,
    [`GET ${podPath}`]: pod,
    [`GET ${podPath}/log`]: () => new Response(new ReadableStream({ start(c) { c.enqueue(enc.encode('first\n')); push = (s) => c.enqueue(enc.encode(s)) } }), { status: 200 }),
  })
  const { user } = renderRoutes(routes, '/clusters/dev/logs/default/web-1')
  const out = await screen.findByLabelText('Log output')
  await waitFor(() => expect(out).toHaveTextContent('first'))
  await user.click(screen.getByRole('button', { name: 'Pause' }))
  push('second\n')
  await user.click(screen.getByRole('button', { name: 'Resume' }))
  push('third\n')
  await waitFor(() => expect(out).toHaveTextContent('third'))
  expect(out).not.toHaveTextContent('second')
})

test('an error shows a banner', async () => {
  mockApi({
    'GET /api/v1/me': plain,
    [`GET ${podPath}`]: pod,
    [`GET ${podPath}/log`]: () => reply(403, { kind: 'Status', code: 403, reason: 'Forbidden', message: 'pods/log is forbidden' }),
  })
  renderRoutes(routes, '/clusters/dev/logs/default/web-1')
  expect(await screen.findByRole('alert')).toHaveTextContent('pods/log is forbidden')
})
