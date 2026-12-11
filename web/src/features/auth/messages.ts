import { msg, t } from '@/i18n'
import { ApiError } from '@/lib/api'
import { errorMessage } from '@/ui/ErrorBanner'

const sso: Record<string, string> = {
  sso_denied: msg('Single sign-on refused: your account is not allowed to sign in to k12r. Ask an administrator.'),
  sso_expired: msg('Your single sign-on took too long. Start again.'),
  sso_failed: msg('Single sign-on failed. Try again, or sign in with your password.'),
}

export function ssoErrorText(code: string | null): string | null {
  return code && sso[code] ? t(sso[code]) : null
}

export function authErrorText(e: unknown): string {
  if (e instanceof ApiError) {
    switch (e.code) {
      case 'invalid_credentials':
        return t('Wrong username or password.')
      case 'too_many_attempts':
        return t('Too many attempts. Wait a few minutes and try again.')
      case 'invalid_security_key':
        return t("The security key couldn't be verified. Try again, or use another key registered to your account.")
      case 'invalid_code':
        return t("That code didn't work. Enter the newest code from your authenticator app.")
      case 'mfa_expired':
        return t('Your sign-in took too long. Start again.')
      case 'cross_origin':
        return t('Open the console from the k12r server address; this page was loaded from somewhere else.')
    }
  }
  return errorMessage(e)
}
