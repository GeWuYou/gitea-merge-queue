import { describe, expect, it } from 'vitest'
import { auditI18nSourceFile, checkCatalogPair } from './check-i18n-governance'

describe('check-i18n-governance', () => {
  it('checks key parity, placeholder parity, and locale script purity', () => {
    expect(checkCatalogPair({ a: '你好 {name}' }, { a: 'Hello {name}' }, 'test')).toEqual([])
    expect(checkCatalogPair({ a: '你好 {name}' }, { a: 'Hello' }, 'test').some((v) => v.rule === 'placeholder-parity')).toBe(
      true,
    )
    expect(
      checkCatalogPair({ a: 'Hello world from backend' }, { a: 'Hello world from backend' }, 'test').some(
        (v) => v.rule === 'catalog-value-locale',
      ),
    ).toBe(true)
    expect(
      checkCatalogPair({ a: '你好' }, { a: '你好' }, 'test').some((v) => v.rule === 'catalog-value-locale'),
    ).toBe(true)
  })

  it('catches inline locale maps, raw API error toasts, and hardcoded JSX prose', () => {
    expect(
      auditI18nSourceFile("const m = { en: { a: 'x' }, 'zh-CN': { a: 'y' } }", 'src/modules/foo/Bar.tsx').some(
        (v) => v.rule === 'no-inline-locale-map',
      ),
    ).toBe(true)
    expect(
      auditI18nSourceFile("showToast('error', e.message)", 'src/modules/foo/Bar.tsx').some(
        (v) => v.rule === 'no-raw-api-error-toast',
      ),
    ).toBe(true)
    expect(
      auditI18nSourceFile('export const C = () => <p>Hardcoded English copy</p>', 'src/modules/foo/Bar.tsx').some(
        (v) => v.rule === 'no-hardcoded-jsx-copy',
      ),
    ).toBe(true)
    expect(auditI18nSourceFile('export const C = () => <p>{t.label}</p>', 'src/modules/foo/Bar.tsx')).toEqual([])
  })
})
