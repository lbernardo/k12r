import { t } from '@/i18n'
// WebAuthn helpers: the server speaks the JSON form of the options and
// responses (binary fields as base64url); the browser API wants ArrayBuffers.

type Json = Record<string, unknown>

export function webauthnSupported(): boolean {
  return typeof window !== 'undefined' && typeof window.PublicKeyCredential === 'function' && !!navigator.credentials
}

export function fromBase64url(s: string): ArrayBuffer {
  const b64 = s.replace(/-/g, '+').replace(/_/g, '/').padEnd(Math.ceil(s.length / 4) * 4, '=')
  const bin = atob(b64)
  const out = new Uint8Array(bin.length)
  for (let i = 0; i < bin.length; i++) out[i] = bin.charCodeAt(i)
  return out.buffer
}

export function toBase64url(buf: ArrayBuffer | ArrayBufferView): string {
  const bytes = ArrayBuffer.isView(buf) ? new Uint8Array(buf.buffer, buf.byteOffset, buf.byteLength) : new Uint8Array(buf)
  let bin = ''
  for (const b of bytes) bin += String.fromCharCode(b)
  return btoa(bin).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '')
}

const descriptors = (list: unknown) =>
  Array.isArray(list) ? list.map((d: Json) => ({ ...d, id: fromBase64url(d.id as string) })) : undefined

// The server wraps options as { publicKey: {...} } (CredentialCreationOptions).
const unwrap = (options: Json): Json => (options.publicKey as Json | undefined) ?? options

export function creationOptions(options: Json): PublicKeyCredentialCreationOptions {
  const o = unwrap(options)
  const user = o.user as Json
  return {
    ...o,
    challenge: fromBase64url(o.challenge as string),
    user: { ...user, id: fromBase64url(user.id as string) },
    excludeCredentials: descriptors(o.excludeCredentials),
  } as unknown as PublicKeyCredentialCreationOptions
}

export function requestOptions(options: Json): PublicKeyCredentialRequestOptions {
  const o = unwrap(options)
  return {
    ...o,
    challenge: fromBase64url(o.challenge as string),
    allowCredentials: descriptors(o.allowCredentials),
  } as unknown as PublicKeyCredentialRequestOptions
}

function credentialJSON(cred: PublicKeyCredential): Json {
  const r = cred.response
  const response: Json = { clientDataJSON: toBase64url(r.clientDataJSON) }
  if ('attestationObject' in r) {
    const att = r as AuthenticatorAttestationResponse
    response.attestationObject = toBase64url(att.attestationObject)
    response.transports = att.getTransports?.() ?? []
  } else {
    const asr = r as AuthenticatorAssertionResponse
    response.authenticatorData = toBase64url(asr.authenticatorData)
    response.signature = toBase64url(asr.signature)
    if (asr.userHandle) response.userHandle = toBase64url(asr.userHandle)
  }
  return {
    id: cred.id,
    rawId: toBase64url(cred.rawId),
    type: cred.type,
    authenticatorAttachment: cred.authenticatorAttachment ?? undefined,
    clientExtensionResults: cred.getClientExtensionResults(),
    response,
  }
}

// createCredential registers a new key: Touch ID, Windows Hello, a phone or a
// USB/NFC security key, as the browser offers.
export async function createCredential(options: Json): Promise<Json> {
  const cred = (await navigator.credentials.create({ publicKey: creationOptions(options) })) as PublicKeyCredential | null
  if (!cred) throw new DOMException(t('No credential was created.'), 'NotAllowedError')
  return credentialJSON(cred)
}

// getAssertion signs the server's challenge with one of the user's keys.
export async function getAssertion(options: Json): Promise<Json> {
  const cred = (await navigator.credentials.get({ publicKey: requestOptions(options) })) as PublicKeyCredential | null
  if (!cred) throw new DOMException(t('No credential was returned.'), 'NotAllowedError')
  return credentialJSON(cred)
}

// defaultKeyName suggests a name for a new key from the device in use.
export function defaultKeyName(ua: string = navigator.userAgent): string {
  if (/iPhone|iPad/.test(ua)) return 'iPhone or iPad'
  if (/Android/.test(ua)) return t('Android device')
  if (/Mac OS X|Macintosh/.test(ua)) return t('Mac (Touch ID)')
  if (/Windows/.test(ua)) return t('Windows Hello')
  return t('Security key')
}

// webauthnErrorText explains why the browser gave up on a ceremony.
export function webauthnErrorText(e: unknown): string | null {
  if (!(e instanceof DOMException)) return null
  switch (e.name) {
    case 'NotAllowedError':
    case 'AbortError':
      return t('The request was cancelled or timed out. Try again.')
    case 'InvalidStateError':
      return t('This security key is already registered.')
    case 'SecurityError':
      return t('Security keys need the console to be opened over HTTPS at its configured address.')
    case 'NotSupportedError':
      return t("This browser or device doesn't support security keys.")
  }
  return e.message || t('The security key request failed.')
}
