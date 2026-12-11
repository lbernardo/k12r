import { t } from '@/i18n'
const DNS1123_LABEL = /^[a-z0-9]([-a-z0-9]*[a-z0-9])?$/

// nameError validates object names (users, groups, permissions, clusters).
export function nameError(name: string): string | null {
  if (!name) return t('Enter a name.')
  if (name.length > 63) return t('Use at most 63 characters.')
  if (!DNS1123_LABEL.test(name)) return t('Use lowercase letters, digits and hyphens, starting and ending with a letter or digit.')
  return null
}
