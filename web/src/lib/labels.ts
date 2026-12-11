import { t } from '@/i18n'
const KEY = /^([a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*\/)?[A-Za-z0-9]([-A-Za-z0-9_.]{0,61}[A-Za-z0-9])?$/
const VALUE = /^([A-Za-z0-9]([-A-Za-z0-9_.]{0,61}[A-Za-z0-9])?)?$/

export function labelError(tag: string): string | null {
  const i = tag.indexOf('=')
  if (i < 0) return t('Write labels as key=value.')
  if (!KEY.test(tag.slice(0, i))) return t('“{key}” is not a valid label key.', { key: tag.slice(0, i) })
  if (!VALUE.test(tag.slice(i + 1))) return t('“{value}” is not a valid label value.', { value: tag.slice(i + 1) })
  return null
}

export function parseLabels(tags: string[]): Record<string, string> {
  return Object.fromEntries(tags.map((t) => [t.slice(0, t.indexOf('=')), t.slice(t.indexOf('=') + 1)]))
}

/** Every key=value label already on a cluster, to suggest when writing a label. */
export function existingLabelTags(clusters: { labels?: Record<string, string> }[] | undefined): string[] {
  return [...new Set((clusters ?? []).flatMap((c) => labelTags(c.labels)))].sort()
}

export function labelTags(labels: Record<string, string> | undefined): string[] {
  return Object.entries(labels ?? {}).map(([k, v]) => `${k}=${v}`)
}
