import { describe, expect, it } from 'vitest'

import en from '../locales/en'
import zh from '../locales/zh'

type LocaleValue = Record<string, unknown>

function flattenLeafKeys(value: unknown, prefix = ''): string[] {
  if (value === null || typeof value !== 'object' || Array.isArray(value)) {
    return prefix ? [prefix] : []
  }

  return Object.entries(value as LocaleValue).flatMap(([key, child]) => {
    const path = prefix ? `${prefix}.${key}` : key
    return flattenLeafKeys(child, path)
  })
}

function collectStaticSourceKeys(source: string): string[] {
  const keys = new Set<string>()

  // Covers useI18n().t(), the global $t(), and direct i18n.t() calls in both
  // TypeScript and Vue script/template source. Dynamic suffixes are checked by
  // the runtime type of the value and cannot be proven from source text alone.
  const translationCalls = /(?:\bi18n\.t|\$t|\bt)\s*\(\s*(['"])([^'"\r\n]+)\1/g
  for (const match of source.matchAll(translationCalls)) {
    const key = match[2]
    if (!key.endsWith('.')) {
      keys.add(key)
    }
  }

  // Router metadata and i18n-t are key references without a t() call.
  const keyReferences = /(?:keypath|titleKey|descriptionKey)\s*[:=]\s*(['"])([^'"\r\n]+)\1/g
  for (const match of source.matchAll(keyReferences)) {
    keys.add(match[2])
  }

  const i18nTKeypaths = /<i18n-t\b[^>]*\bkeypath\s*=\s*(['"])([^'"\r\n]+)\1/gi
  for (const match of source.matchAll(i18nTKeypaths)) {
    keys.add(match[2])
  }

  return [...keys]
}

function sourceKeys(): string[] {
  const sourceFiles = import.meta.glob('../../**/*.{ts,vue}', {
    query: '?raw',
    import: 'default',
    eager: true
  }) as Record<string, string>

  return Object.entries(sourceFiles)
    .filter(([path]) => !path.includes('/__tests__/') && !/\.(spec|test)\.ts$/.test(path))
    .flatMap(([, source]) => collectStaticSourceKeys(source))
}

function missingKeys(usedKeys: string[], availableKeys: Set<string>): string[] {
  return usedKeys.filter((key) => !availableKeys.has(key)).sort()
}

describe('locale key completeness', () => {
  const enKeys = new Set(flattenLeafKeys(en))
  const zhKeys = new Set(flattenLeafKeys(zh))
  const usedKeys = [...new Set(sourceKeys())].sort()

  it('partitions each language once, keeping shared labels usable without admin downloads', async () => {
    const locales = [
      [zh, await Promise.all([import('virtual:lang-zh-common'), import('virtual:lang-zh-home'),
        import('virtual:lang-zh-auth'), import('virtual:lang-zh-user'), import('virtual:lang-zh-staff'), import('virtual:lang-zh-admin')])],
      [en, await Promise.all([import('virtual:lang-en-common'), import('virtual:lang-en-home'),
        import('virtual:lang-en-auth'), import('virtual:lang-en-user'), import('virtual:lang-en-staff'), import('virtual:lang-en-admin')])]
    ] as const
    for (const [original, modules] of locales) {
      const packs = modules.map(module => flattenLeafKeys(module.default))
      expect(packs.flat().sort()).toEqual(flattenLeafKeys(original).sort())
      const [common, home, auth, user, staff, admin] = packs
      expect([...common, ...home]).toEqual(expect.arrayContaining(['home.stage.title', 'auth.signUp']))
      expect([...common, ...auth]).toEqual(expect.arrayContaining(['adminCompliance.title', 'profile.totp.loginFailed']))
      expect([...common, ...user]).toEqual(expect.arrayContaining(['admin.users.roles.user', 'payment.admin.orderDetail']))
      expect(staff).toContain('adminCompliance.accept')
      expect(admin).toContain('admin.accounts.title')
    }
  })

  it('keeps English and Chinese locale schemas identical', () => {
    expect([...enKeys].filter((key) => !zhKeys.has(key)).sort()).toEqual([])
    expect([...zhKeys].filter((key) => !enKeys.has(key)).sort()).toEqual([])
  })

  it('contains a non-empty message for every locale leaf', () => {
    for (const [locale, messages] of Object.entries({ en, zh })) {
      const emptyKeys = flattenLeafKeys(messages).filter((key) => {
        let current: unknown = messages
        for (const segment of key.split('.')) {
          current = (current as LocaleValue)[segment]
        }
        return typeof current !== 'string' || current.trim() === ''
      })
      expect(emptyKeys, `${locale} has empty or non-string messages`).toEqual([])
    }
  })

  it('contains every statically referenced production key', () => {
    expect(missingKeys(usedKeys, enKeys), 'English locale is missing referenced keys').toEqual([])
    expect(missingKeys(usedKeys, zhKeys), 'Chinese locale is missing referenced keys').toEqual([])
  })

  it('defines readable Antigravity quota-window labels in both locales', () => {
    const keys = [
      'antigravityGemini5h',
      'antigravityGeminiWeekly',
      'antigravityArgon5h',
      'antigravityArgonWeekly',
      'antigravityOther5h',
      'antigravityOtherWeekly',
    ] as const

    for (const key of keys) {
      const enLabel = en.admin.accounts.usageWindow[key]
      const zhLabel = zh.admin.accounts.usageWindow[key]
      expect(enLabel).toBeTruthy()
      expect(zhLabel).toBeTruthy()
      expect(enLabel).not.toBe(`admin.accounts.usageWindow.${key}`)
      expect(zhLabel).not.toBe(`admin.accounts.usageWindow.${key}`)
    }
  })
})
