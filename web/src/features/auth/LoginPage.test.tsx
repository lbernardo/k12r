import { screen } from '@testing-library/react'
import { viewer } from '@/test/fixtures'
import { mockApi, reply } from '@/test/mockApi'
import { renderRoutes } from '@/test/render'
import { creationOptions, requestOptions, stubWebAuthn } from '@/test/webauthn'
import { LoginPage } from './LoginPage'

const routes = [
  { path: '/login', element: <LoginPage /> },
  { path: '/audit', element: <p>audit page</p> },
  { path: '/', element: <p>overview page</p> },
]

function api(login: unknown, mfa: unknown = reply(500)) {
  let signedIn = false
  const mock = mockApi({
    'GET /api/v1/me': () => (signedIn ? viewer : reply(401, { code: 'unauthenticated', message: 'authentication required' })),
    'GET /api/v1/auth/providers': { local: true, oidc: true },
    'POST /api/v1/auth/login': login,
    'POST /api/v1/auth/mfa': () => {
      signedIn = true
      return mfa
    },
  })
  return { ...mock, signIn: () => (signedIn = true) }
}

test('signs in with a password and a TOTP code, then opens next', async () => {
  const { calls } = api({ status: 'mfa_required' }, { status: 'ok' })
  const { user } = renderRoutes(routes, '/login?next=%2Faudit')

  expect(await screen.findByRole('link', { name: 'Continue with single sign-on' })).toHaveAttribute(
    'href',
    '/auth/oidc/start?next=%2Faudit',
  )
  await user.type(screen.getByLabelText('Username'), 'vera')
  await user.type(screen.getByLabelText('Password'), 'correct horse battery')
  await user.click(screen.getByRole('button', { name: 'Sign in' }))

  await user.type(await screen.findByLabelText('Authentication code'), '12a3456')
  expect(screen.getByLabelText('Authentication code')).toHaveValue('123456')
  await user.click(screen.getByRole('button', { name: 'Verify' }))

  expect(await screen.findByText('audit page')).toBeInTheDocument()
  expect(calls.find((c) => c.path === '/api/v1/auth/login')!.body).toEqual({ username: 'vera', password: 'correct horse battery' })
  expect(calls.find((c) => c.path === '/api/v1/auth/mfa')!.body).toEqual({ code: '123456' })
})

test('enrolls an authenticator when the account requires one', async () => {
  api(
    {
      status: 'mfa_enrollment_required',
      enrollment: { secret: 'JBSWY3DPEHPK3PXP', uri: 'otpauth://totp/k12r:root?secret=JBSWY3DPEHPK3PXP&issuer=k12r' },
    },
    { status: 'ok' },
  )
  const { user } = renderRoutes(routes, '/login')
  await user.type(await screen.findByLabelText('Username'), 'root')
  await user.type(screen.getByLabelText('Password'), 'pw')
  await user.click(screen.getByRole('button', { name: 'Sign in' }))

  expect(await screen.findByText('Set up two-factor authentication')).toBeInTheDocument()
  expect(screen.getByText('JBSW Y3DP EHPK 3PXP')).toBeInTheDocument()
  expect(await screen.findByAltText('QR code for your authenticator app')).toHaveAttribute(
    'src',
    expect.stringMatching(/^data:image\/svg\+xml/),
  )
  await user.type(screen.getByLabelText('Authentication code'), '654321')
  await user.click(screen.getByRole('button', { name: 'Turn on and sign in' }))
  expect(await screen.findByText('overview page')).toBeInTheDocument()
})

test('explains wrong passwords and SSO refusals', async () => {
  api(reply(401, { code: 'invalid_credentials', message: 'invalid username or password' }))
  const { user } = renderRoutes(routes, '/login?error=sso_denied')
  expect(await screen.findByRole('alert')).toHaveTextContent('Single sign-on refused')

  await user.type(screen.getByLabelText('Username'), 'vera')
  await user.type(screen.getByLabelText('Password'), 'nope')
  await user.click(screen.getByRole('button', { name: 'Sign in' }))
  expect(await screen.findByText('Wrong username or password.')).toBeInTheDocument()
})

test('skips the form when already signed in', async () => {
  const { signIn } = api(reply(500))
  signIn()
  renderRoutes(routes, '/login?next=%2Faudit')
  expect(await screen.findByText('audit page')).toBeInTheDocument()
})

test('signs in with a security key, or falls back to a code', async () => {
  const { get } = stubWebAuthn()
  let signedIn = false
  const { calls } = mockApi({
    'GET /api/v1/me': () => (signedIn ? viewer : reply(401, { code: 'unauthenticated', message: 'authentication required' })),
    'GET /api/v1/auth/providers': { local: true, oidc: false, webauthn: true },
    'POST /api/v1/auth/login': { status: 'mfa_required', methods: ['totp', 'webauthn'] },
    'POST /api/v1/auth/webauthn/options': requestOptions,
    'POST /api/v1/auth/webauthn': () => {
      signedIn = true
      return { status: 'ok' }
    },
  })
  const { user } = renderRoutes(routes, '/login?next=%2Faudit')
  await user.type(await screen.findByLabelText('Username'), 'vera')
  await user.type(screen.getByLabelText('Password'), 'pw')
  await user.click(screen.getByRole('button', { name: 'Sign in' }))

  expect(await screen.findByLabelText('Authentication code')).toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: 'Use security key' }))
  expect(await screen.findByText('audit page')).toBeInTheDocument()
  expect(get).toHaveBeenCalledOnce()
  expect(calls.find((c) => c.path === '/api/v1/auth/webauthn')!.body).toMatchObject({ credential: { id: 'Y3JlZA', type: 'public-key' } })
})

test('explains a cancelled security key prompt', async () => {
  const { get } = stubWebAuthn()
  get.mockRejectedValueOnce(new DOMException('cancelled', 'NotAllowedError'))
  mockApi({
    'GET /api/v1/me': reply(401, { code: 'unauthenticated', message: 'authentication required' }),
    'GET /api/v1/auth/providers': { local: true, oidc: false, webauthn: true },
    'POST /api/v1/auth/login': { status: 'mfa_required', methods: ['webauthn'] },
    'POST /api/v1/auth/webauthn/options': requestOptions,
  })
  const { user } = renderRoutes(routes, '/login')
  await user.type(await screen.findByLabelText('Username'), 'vera')
  await user.type(screen.getByLabelText('Password'), 'pw')
  await user.click(screen.getByRole('button', { name: 'Sign in' }))
  await user.click(await screen.findByRole('button', { name: 'Use security key' }))
  expect(await screen.findByRole('alert')).toHaveTextContent('cancelled or timed out')
  expect(screen.queryByLabelText('Authentication code')).not.toBeInTheDocument()
})

test('an admin can enroll a security key instead of an app', async () => {
  const { create } = stubWebAuthn()
  let signedIn = false
  const { calls } = mockApi({
    'GET /api/v1/me': () => (signedIn ? viewer : reply(401, { code: 'unauthenticated', message: 'authentication required' })),
    'GET /api/v1/auth/providers': { local: true, oidc: false, webauthn: true },
    'POST /api/v1/auth/login': {
      status: 'mfa_enrollment_required',
      methods: ['totp', 'webauthn'],
      enrollment: { secret: 'JBSWY3DPEHPK3PXP', uri: 'otpauth://totp/k12r:root?secret=JBSWY3DPEHPK3PXP&issuer=k12r' },
    },
    'POST /api/v1/auth/webauthn/options': creationOptions,
    'POST /api/v1/auth/webauthn': () => {
      signedIn = true
      return { status: 'ok' }
    },
  })
  const { user } = renderRoutes(routes, '/login')
  await user.type(await screen.findByLabelText('Username'), 'root')
  await user.type(screen.getByLabelText('Password'), 'pw')
  await user.click(screen.getByRole('button', { name: 'Sign in' }))
  await user.click(await screen.findByRole('button', { name: 'Use Touch ID or a security key' }))
  expect(await screen.findByText('overview page')).toBeInTheDocument()
  expect(create).toHaveBeenCalledOnce()
  expect(calls.find((c) => c.path === '/api/v1/auth/webauthn')!.body).toMatchObject({ name: expect.any(String), credential: { type: 'public-key' } })
})
