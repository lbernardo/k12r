// stubWebAuthn fakes navigator.credentials so that WebAuthn flows run in
// jsdom: create() and get() resolve with fixed credentials.

const bytes = (s: string) => new TextEncoder().encode(s).buffer as ArrayBuffer

export function stubWebAuthn() {
  vi.stubGlobal('PublicKeyCredential', function PublicKeyCredential() {})
  const base = { id: 'Y3JlZA', rawId: bytes('cred'), type: 'public-key', authenticatorAttachment: 'platform', getClientExtensionResults: () => ({}) }
  const create = vi.fn(async (_: CredentialCreationOptions) => ({
    ...base,
    response: { clientDataJSON: bytes('cdj'), attestationObject: bytes('att'), getTransports: () => ['internal'] },
  }))
  const get = vi.fn(async (_: CredentialRequestOptions) => ({
    ...base,
    response: { clientDataJSON: bytes('cdj'), authenticatorData: bytes('ad'), signature: bytes('sig'), userHandle: null },
  }))
  Object.defineProperty(navigator, 'credentials', { value: { create, get }, configurable: true })
  return { create, get }
}

export const creationOptions = {
  publicKey: {
    rp: { id: 'localhost', name: 'k12r' },
    user: { id: 'dWlk', name: 'alice', displayName: 'alice' },
    challenge: 'Y2hhbGxlbmdl',
    pubKeyCredParams: [{ type: 'public-key', alg: -7 }],
    excludeCredentials: [{ type: 'public-key', id: 'b2xk' }],
  },
}

export const requestOptions = {
  publicKey: { challenge: 'Y2hhbGxlbmdl', rpId: 'localhost', allowCredentials: [{ type: 'public-key', id: 'Y3JlZA' }] },
}
