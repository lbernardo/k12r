import { screen, waitFor } from '@testing-library/react'
import { RequireAuth } from '@/lib/auth'
import { admin } from '@/test/fixtures'
import { mockApi, reply } from '@/test/mockApi'
import { renderRoutes } from '@/test/render'
import type { BackupSettings as Settings } from '@/lib/types'
import { BackupPage, formatSize } from './BackupSettings'

const off: Settings = {
  readOnly: false, enabled: false, schedule: '0 3 * * *', retention: 7, running: false,
  s3: { endpoint: '', region: '', bucket: '', prefix: '', usePathStyle: false, accessKeyId: '' },
  secretAccessKeySet: false, passphraseSet: false,
}
const configured: Settings = {
  ...off, enabled: true, secretAccessKeySet: true, passphraseSet: true,
  s3: { endpoint: 'https://minio:9000', region: 'us-east-1', bucket: 'bk', prefix: 'k12r', usePathStyle: true, accessKeyId: 'AK' },
  lastResult: { time: '2026-12-11T03:00:00Z', ok: false, trigger: 'schedule', durationMs: 1500, error: 'upload archive: access denied' },
}

function renderBackup(s: Settings, extra: Record<string, unknown> = {}) {
  const api = mockApi({ 'GET /api/v1/me': admin, 'GET /api/v1/backup': s, 'GET /api/v1/backup/objects': [], ...extra })
  const view = renderRoutes([{ path: '/settings/backup', element: <RequireAuth><BackupPage /></RequireAuth> }], '/settings/backup')
  return { ...view, api }
}

test('formats sizes', () => {
  expect(formatSize(512)).toBe('512 B')
  expect(formatSize(1536)).toBe('1.5 KiB')
  expect(formatSize(5 * 1024 * 1024)).toBe('5.0 MiB')
})

test('saves a new target with the secret key and never asks for the stored one', async () => {
  const { user, api } = renderBackup(off, { 'PUT /api/v1/backup': configured })
  await user.click(await screen.findByLabelText('Back up automatically'))
  await user.type(screen.getByLabelText('Bucket'), 'bk')
  await user.type(screen.getByLabelText('Access key ID'), 'AK')
  await user.type(screen.getByLabelText('Secret access key'), 's3cret')
  await user.click(screen.getByRole('button', { name: 'Save' }))
  await waitFor(() => expect(api.calls.some((c) => c.method === 'PUT')).toBe(true))
  expect(api.calls.find((c) => c.method === 'PUT')!.body).toMatchObject({
    enabled: true, schedule: '0 3 * * *', retention: 7, secretAccessKey: 's3cret', s3: { bucket: 'bk', accessKeyId: 'AK' },
  })
})

test('keeps stored secrets when the fields stay empty and shows the last result', async () => {
  const { user, api } = renderBackup(configured, { 'PUT /api/v1/backup': configured })
  expect(await screen.findByDisplayValue('https://minio:9000')).toBeInTheDocument()
  expect(screen.getByLabelText('Secret access key')).toHaveValue('')
  expect(screen.getByText('upload archive: access denied')).toBeInTheDocument()
  expect(screen.getByText('Failed')).toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: 'Save' }))
  await waitFor(() => expect(api.calls.some((c) => c.method === 'PUT')).toBe(true))
  const body = api.calls.find((c) => c.method === 'PUT')!.body as Record<string, unknown>
  expect(body).not.toHaveProperty('secretAccessKey')
  expect(body).not.toHaveProperty('passphrase')
})

test('tests the connection and shows the failure', async () => {
  const { user } = renderBackup(configured, {
    'POST /api/v1/backup/test': () => reply(422, { code: 'invalid_backup', message: 'write to bucket: access denied' }),
  })
  await user.click(await screen.findByRole('button', { name: 'Test connection' }))
  expect(await screen.findByRole('alert')).toHaveTextContent('access denied')
})

test('backs up now', async () => {
  const { user, api } = renderBackup(configured, { 'POST /api/v1/backup/run': () => reply(202, { started: true }) })
  await user.click(await screen.findByRole('button', { name: 'Back up now' }))
  await waitFor(() => expect(api.calls.some((c) => c.path === '/api/v1/backup/run')).toBe(true))
})

test('lists the archives in the bucket', async () => {
  renderBackup(configured, {
    'GET /api/v1/backup/objects': [{ key: 'k12r/k12r-backup-20261211T030000Z.tar.gz.enc', size: 2048, createdAt: '2026-12-11T03:00:00Z', encrypted: true, status: 'complete' }],
  })
  expect(await screen.findByText('k12r/k12r-backup-20261211T030000Z.tar.gz.enc')).toBeInTheDocument()
  expect(screen.getByText('2.0 KiB')).toBeInTheDocument()
  expect(screen.getByText('Complete, encrypted')).toBeInTheDocument()
})

test('is read-only when Helm sets it', async () => {
  renderBackup({ ...configured, readOnly: true })
  expect(await screen.findByText('Set by Helm')).toBeInTheDocument()
  expect(screen.queryByRole('button', { name: 'Save' })).not.toBeInTheDocument()
  expect(screen.queryByLabelText('Bucket')).not.toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Back up now' })).toBeInTheDocument()
})
