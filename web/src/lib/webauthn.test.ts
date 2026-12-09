import { creationOptions as creation, requestOptions as request, stubWebAuthn } from '@/test/webauthn'
import { createCredential, creationOptions, defaultKeyName, fromBase64url, getAssertion, toBase64url, webauthnErrorText } from './webauthn'

test('base64url round-trips binary data', () => {
  const data = new Uint8Array([0, 251, 255, 62, 63, 1])
  const s = toBase64url(data)
  expect(s).toBe('APv_Pj8B')
  expect(new Uint8Array(fromBase64url(s))).toEqual(data)
})

test('creationOptions decodes the binary fields', () => {
  const o = creationOptions(creation)
  expect(new TextDecoder().decode(o.challenge as ArrayBuffer)).toBe('challenge')
  expect(new TextDecoder().decode(o.user.id as ArrayBuffer)).toBe('uid')
  expect(new TextDecoder().decode(o.excludeCredentials![0]!.id as ArrayBuffer)).toBe('old')
  expect(o.rp).toEqual({ id: 'localhost', name: 'k12r' })
})

test('createCredential and getAssertion return the JSON form', async () => {
  const { create, get } = stubWebAuthn()
  expect(await createCredential(creation)).toEqual({
    id: 'Y3JlZA',
    rawId: 'Y3JlZA',
    type: 'public-key',
    authenticatorAttachment: 'platform',
    clientExtensionResults: {},
    response: { clientDataJSON: 'Y2Rq', attestationObject: 'YXR0', transports: ['internal'] },
  })
  expect(create.mock.calls[0]![0].publicKey!.challenge).toBeInstanceOf(ArrayBuffer)

  const assertion = await getAssertion(request)
  expect(assertion.response).toEqual({ clientDataJSON: 'Y2Rq', authenticatorData: 'YWQ', signature: 'c2ln' })
  expect(get.mock.calls[0]![0].publicKey!.allowCredentials![0]!.id).toBeInstanceOf(ArrayBuffer)
})

test('defaultKeyName and error texts', () => {
  expect(defaultKeyName('Mozilla/5.0 (Macintosh; Intel Mac OS X 15_2)')).toBe('Mac (Touch ID)')
  expect(defaultKeyName('Mozilla/5.0 (Windows NT 10.0; Win64; x64)')).toBe('Windows Hello')
  expect(webauthnErrorText(new DOMException('x', 'NotAllowedError'))).toMatch(/cancelled/)
  expect(webauthnErrorText(new Error('x'))).toBeNull()
})
