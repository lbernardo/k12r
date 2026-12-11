import { t } from '@/i18n'
// Mirrors the password policy of the manager (internal/auth/passwords.go), so people
// see why a password is refused before they save. The manager still decides.

const MIN = 8
const MAX = 72
const LONG = 12

const common = new Set(
  ('password passw0rd p@ssw0rd p@ssword password1 password12 password123 password1234 senha123 senha1234 mudar123 mudar1234 ' +
    'admin123 admin1234 administrator qwerty123 qwertyuiop qwerty1234 letmein123 welcome123 iloveyou iloveyou1 changeme changeme1 ' +
    'changeme123 trustno1 abc12345 abcd1234 abcdefgh abcdefg1 12345678 123456789 1234567890 11111111 00000000 kubernetes ' +
    'kubernetes1 k12rk12r k12r1234 k12radmin monkey123 dragon123 football1 baseball1 sunshine1').split(' '),
)

const fold = (s: string) => [...s.toLowerCase()].filter((c) => /[\p{L}\p{N}@]/u.test(c)).join('')

function repeatedPattern(chars: string[]): boolean {
  for (let size = 1; size <= 4 && size * 2 <= chars.length; size++) {
    if (chars.length % size !== 0) continue
    if (chars.every((c, i) => i < size || c === chars[i - size])) return true
  }
  return false
}

function sequenceShare(chars: string[]): number {
  if (chars.length < 2) return 0
  let steps = 0
  for (let i = 1; i < chars.length; i++) {
    const d = (chars[i]?.toLowerCase().codePointAt(0) ?? 0) - (chars[i - 1]?.toLowerCase().codePointAt(0) ?? 0)
    if (d >= -1 && d <= 1) steps++
  }
  return steps / (chars.length - 1)
}

export type Strength = 'weak' | 'medium' | 'strong'

/**
 * passwordStrength grades a password for the meter: weak when the policy refuses
 * it, medium when it only just meets the policy, strong when it is clearly past it.
 */
export function passwordStrength(password: string, avoid: string[] = []): Strength {
  if (passwordProblem(password, avoid)) return 'weak'
  const bytes = new TextEncoder().encode(password).length
  const kinds = [/\p{Ll}/u, /\p{Lu}/u, /\p{Nd}/u, /[^\p{L}\p{Nd}]/u].filter((re) => [...password].some((c) => re.test(c))).length
  return bytes >= 14 || (bytes >= 12 && kinds >= 3) ? 'strong' : 'medium'
}

/** Returns why the password is too weak, or null when it meets the policy. `avoid` lists words it must not contain. */
export function passwordProblem(password: string, avoid: string[] = []): string | null {
  const bytes = new TextEncoder().encode(password).length
  if (bytes < MIN) return t('Use at least 8 characters.')
  if (bytes > MAX) return t('Use at most 72 characters.')
  const chars = [...password]
  const kinds = [/\p{Ll}/u, /\p{Lu}/u, /\p{Nd}/u, /[^\p{L}\p{Nd}]/u].filter((re) => chars.some((c) => re.test(c))).length
  const need = bytes >= LONG ? 2 : 3
  if (kinds < need) {
    return need === 3
      ? t('Mix at least three of: lower case, upper case, digits and symbols, or use 12 characters or more.')
      : t('Mix letters with digits or symbols.')
  }
  if (repeatedPattern(chars)) return t('Avoid repeating a short pattern.')
  if (new Set(chars).size < 5) return t('Use at least five different characters.')
  if (common.has(fold(password))) return t('This is a very common password.')
  if (sequenceShare(chars) > 0.5) return t('Avoid sequences such as abcd or 1234.')
  const lower = password.toLowerCase()
  if (avoid.some((w) => [...w.trim()].length >= 3 && lower.includes(w.trim().toLowerCase()))) return t('Do not include the user name.')
  return null
}
