import { describe, expect, it } from 'vitest'

import en from '../locales/en'
import zh from '../locales/zh'

// localeKeyCompleteness.spec.ts requires both catalogs to define the same
// messages and every key that production source names literally. The build runs
// it, because a missing key renders its raw path to users.

// messages maps each leaf path to its catalog value.
function messages(value: unknown, prefix = ''): Map<string, unknown> {
  if (value === null || typeof value !== 'object' || Array.isArray(value)) {
    return new Map([[prefix, value]])
  }
  return new Map(
    Object.entries(value).flatMap(([key, child]) => [
      ...messages(child, prefix ? `${prefix}.${key}` : key),
    ]),
  )
}

// literalKeys collects dotted keys from t() calls, route metadata and i18n-t.
// Single words belong to component messages, and keys assembled at runtime end
// in a dot or use a template, so neither is checked here.
function literalKeys(source: string): string[] {
  const references = [
    /(?:\bi18n\.t|\$t|(?<![\w.$])t)\s*\(\s*(['"])([^'"\r\n]+)\1/g,
    /\b(?:keypath|titleKey|descriptionKey)\s*[:=]\s*(['"])([^'"\r\n]+)\1/g,
  ]
  return references
    .flatMap((pattern) => [...source.matchAll(pattern)].map((match) => match[2]))
    .filter((key) => key.includes('.') && !key.endsWith('.'))
}

const catalogs = { en: messages(en), zh: messages(zh) }
const sources = import.meta.glob<string>(['../../**/*.{ts,vue}', '!../../**/*.spec.ts'], {
  query: '?raw',
  import: 'default',
  eager: true,
})

describe('locale key completeness', () => {
  it('defines the same keys in English and Chinese', () => {
    expect([...catalogs.en.keys()].filter((key) => !catalogs.zh.has(key))).toEqual([])
    expect([...catalogs.zh.keys()].filter((key) => !catalogs.en.has(key))).toEqual([])
  })

  it.each(Object.entries(catalogs))('defines every referenced key in %s', (_locale, catalog) => {
    const missing = Object.entries(sources).flatMap(([path, source]) =>
      literalKeys(source)
        .filter((key) => !catalog.has(key))
        .map((key) => `${path}: ${key}`),
    )
    expect([...new Set(missing)]).toEqual([])
  })
})
