import { useSyncExternalStore } from 'react'
import { es } from './es'
import { ptBR } from './pt-BR'

export type Lang = 'en' | 'pt-BR' | 'es'

export const languages: { value: Lang; label: string }[] = [
  { value: 'en', label: 'English' },
  { value: 'pt-BR', label: 'Português (Brasil)' },
  { value: 'es', label: 'Español' },
]

const KEY = 'k12r.lang'

// English is the source language: the text in the code is the key. The other
// languages map it to their own text, and a missing entry falls back to English.
const dictionaries: Record<Lang, Record<string, string>> = { en: {}, 'pt-BR': ptBR, es }

export const isLang = (v: unknown): v is Lang => languages.some((l) => l.value === v)

/** Maps a browser language tag such as "pt-PT" or "es-MX" to a supported language. */
export function matchLang(tag: string | undefined): Lang {
  const base = (tag ?? '').toLowerCase().split('-')[0]
  if (base === 'pt') return 'pt-BR'
  if (base === 'es') return 'es'
  return 'en'
}

function stored(): string | null {
  try {
    return localStorage.getItem(KEY)
  } catch {
    return null
  }
}

export function readLang(): Lang {
  const saved = stored()
  return isLang(saved) ? saved : matchLang(typeof navigator === 'undefined' ? undefined : navigator.language)
}

let current: Lang = readLang()
const listeners = new Set<() => void>()

export const getLang = () => current

export function setLang(lang: Lang) {
  if (lang === current) return
  current = lang
  try {
    localStorage.setItem(KEY, lang)
  } catch {
    // The choice only lasts for this visit when storage is not available.
  }
  document.documentElement.lang = lang
  listeners.forEach((l) => l())
}

/** Sets <html lang> from the stored or browser language. Call once at start. */
export function applyLang() {
  current = readLang()
  document.documentElement.lang = current
}

export function useLang(): Lang {
  return useSyncExternalStore(
    (cb) => {
      listeners.add(cb)
      return () => listeners.delete(cb)
    },
    getLang,
  )
}

/** The text for the BCP 47 tag used by Intl and toLocaleString. */
export const locale = () => current

/**
 * t returns the text in the current language. The key is the English text;
 * {name} placeholders are filled from vars.
 */
export function t(key: string, vars?: Record<string, string | number>): string {
  const text = dictionaries[current][key] ?? key
  return vars ? text.replace(/\{(\w+)\}/g, (m, name: string) => (name in vars ? String(vars[name]) : m)) : text
}

/**
 * msg marks a text that is defined outside a component (a column, a menu entry).
 * It returns the English text unchanged; pass it through t() where it is shown,
 * so it is read in the current language.
 */
export const msg = (key: string): string => key

/** Test helper: the entries of a language. */
export const dictionary = (lang: Lang) => dictionaries[lang]
