import { ApiError } from '@/lib/api'
import { errorMessage } from '@/ui/ErrorBanner'

const sso: Record<string, string> = {
  sso_denied: 'Single sign-on refused: your account is not allowed to sign in to k12r. Ask an administrator.',
  sso_expired: 'Your single sign-on took too long. Start again.',
  sso_failed: 'Single sign-on failed. Try again, or sign in with your password.',
}

export function ssoErrorText(code: string | null): string | null {
  return code ? (sso[code] ?? null) : null
}

export function authErrorText(e: unknown): string {
  if (e instanceof ApiError) {
    switch (e.code) {
      case 'invalid_credentials':
        return 'Wrong username or password.'
      case 'too_many_attempts':
        return 'Too many attempts. Wait a few minutes and try again.'
      case 'invalid_security_key':
        return "The security key couldn't be verified. Try again, or use another key registered to your account."
      case 'invalid_code':
        return "That code didn't work. Enter the newest code from your authenticator app."
      case 'mfa_expired':
        return 'Your sign-in took too long. Start again.'
      case 'cross_origin':
        return 'Open the console from the k12r server address; this page was loaded from somewhere else.'
    }
  }
  return errorMessage(e)
}
