import path from 'node:path'
import { fileURLToPath } from 'node:url'
import { describe, expect, it } from 'vitest'
import { checkI18nParity, checkSourceFile, runGovernanceChecks } from './check-ui-governance'

const frontendRoot = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..')

describe('check-ui-governance', () => {
  it('passes all 9 governance rules on the real frontend workspace', async () => {
    const violations = await runGovernanceChecks(frontendRoot)
    expect(violations).toEqual([])
  })

  it('catches missing keys and placeholder mismatches in i18n-key-parity', () => {
    const violations = checkI18nParity(
      { nav: { home: '首页', count: '共 {total} 条' }, extra: '额外' },
      { nav: { home: 'Home', count: '{count} items', missingInZh: 'Only EN' } },
    )
    expect(violations).toHaveLength(3)
    expect(violations.map((v) => v.rule)).toEqual(['i18n-key-parity', 'i18n-key-parity', 'i18n-key-parity'])
    expect(violations.some((v) => v.message.includes('extra'))).toBe(true)
    expect(violations.some((v) => v.message.includes('missingInZh'))).toBe(true)
    expect(violations.some((v) => v.message.includes('Placeholder mismatch'))).toBe(true)
  })

  it('catches bare date formatting, Intl.DateTimeFormat, and 1-arg formatRelativeTime', () => {
    const bad = `
      const a = new Date(x).toLocaleString()
      const b = new Date(x).toLocaleDateString('en')
      const c = new Date(x).toLocaleTimeString()
      const d = new Intl.DateTimeFormat('en')
      const e = formatRelativeTime(info.last_checked_at)
      const ok = formatRelativeTime(info.last_checked_at, locale)
    `
    const violations = checkSourceFile('src/components/layout/Example.tsx', bad)
    expect(violations.filter((v) => v.rule === 'datetime-locale-helper')).toHaveLength(5)
    // utils.ts itself is exempt
    expect(checkSourceFile('src/lib/utils.ts', bad)).toEqual([])
  })

  it('catches static /logo.png, native <select>, hardcoded a11y/toast, and ad-hoc pagination', () => {
    const bad = `
      export function Bad() {
        showToast('error', 'Clipboard unavailable')
        return (
          <div aria-label="Main navigation" title="Switch language">
            <img src="/logo.png" />
            <select><option>a</option></select>
            <span>{t.queues.prevPage}</span>
            <span>{t.queues.nextPage}</span>
          </div>
        )
      }
    `
    const violations = checkSourceFile('src/components/layout/Bad.tsx', bad)
    const rules = new Set(violations.map((v) => v.rule))
    expect(rules.has('no-static-logo-img')).toBe(true)
    expect(rules.has('no-native-select')).toBe(true)
    expect(rules.has('no-hardcoded-a11y-or-toast')).toBe(true)
    expect(rules.has('shared-pagination-only')).toBe(true)
  })

  it('catches missing mobile card fallback and raw hex colors in src/modules/', () => {
    const badTable = `
      export function TableOnly() {
        return <div style={{ color: '#2563eb' }}><table><tbody><tr><td>x</td></tr></tbody></table></div>
      }
    `
    const violations = checkSourceFile('src/modules/demo/TableOnly.tsx', badTable)
    expect(violations.some((v) => v.rule === 'table-mobile-fallback')).toBe(true)
    expect(violations.some((v) => v.rule === 'no-raw-hex-in-modules')).toBe(true)

    const goodTable = `
      export function GoodTable() {
        return (
          <div>
            <div data-testid="demo-mobile-cards" />
            <table><tbody><tr><td>x</td></tr></tbody></table>
          </div>
        )
      }
    `
    expect(checkSourceFile('src/modules/demo/GoodTable.tsx', goodTable)).toEqual([])
  })

  it('catches missing documentElement.lang sync in uiStore.ts', () => {
    const violations = checkSourceFile('src/stores/uiStore.ts', 'export const useUIStore = () => ({})')
    expect(violations).toHaveLength(1)
    expect(violations[0].rule).toBe('document-lang-sync')
  })
})
