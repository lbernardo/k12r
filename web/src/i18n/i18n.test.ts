import { readdirSync, readFileSync, statSync } from 'node:fs'
import { join } from 'node:path'
import { afterEach, describe, expect, it } from 'vitest'
import { dictionary, matchLang, setLang, t } from './index'

// Collects the literal first argument of t(), tr() and msg() calls in the sources.
function sourceKeys(): Set<string> {
  const keys = new Set<string>()
  const walk = (dir: string) => {
    for (const name of readdirSync(dir)) {
      const path = join(dir, name)
      if (statSync(path).isDirectory()) walk(path)
      else if (/\.tsx?$/.test(path) && !/\.test\.tsx?$/.test(path) && !path.endsWith('pt-BR.ts') && !path.endsWith('es.ts')) {
        const src = readFileSync(path, 'utf8')
        for (const m of src.matchAll(/\b(?:t|tr|msg)\(\s*('(?:[^'\\]|\\.)*'|"(?:[^"\\]|\\.)*")/g)) {
          keys.add(JSON.parse(m[1]!.startsWith("'") ? `"${m[1]!.slice(1, -1).replace(/\\'/g, "'").replace(/"/g, '\\"')}"` : m[1]!))
        }
      }
    }
  }
  walk('src')
  return keys
}

describe('i18n', () => {
  afterEach(() => setLang('en'))

  it.each(['pt-BR', 'es'] as const)('%s translates every text of the console', (lang) => {
    const dict = dictionary(lang)
    const missing = [...sourceKeys()].filter((k) => !(k in dict))
    expect(missing).toEqual([])
  })

  it.each(['pt-BR', 'es'] as const)('%s keeps the placeholders of each text', (lang) => {
    const placeholders = (s: string) => (s.match(/\{\w+\}/g) ?? []).sort().join(',')
    const bad = Object.entries(dictionary(lang)).filter(([k, v]) => placeholders(k) !== placeholders(v))
    expect(bad).toEqual([])
  })

  it('falls back to English and fills placeholders', () => {
    expect(t('Not translated {x}', { x: 1 })).toBe('Not translated 1')
    setLang('pt-BR')
    expect(t('Sign in')).toBe('Entrar')
    expect(t('Hello, {v1}', { v1: 'Ana' })).toBe('Olá, Ana')
    setLang('es')
    expect(t('Sign in')).toBe('Iniciar sesión')
  })

  it('picks the language from the browser tag', () => {
    expect(matchLang('pt-PT')).toBe('pt-BR')
    expect(matchLang('es-MX')).toBe('es')
    expect(matchLang('de')).toBe('en')
    expect(matchLang(undefined)).toBe('en')
  })
})
