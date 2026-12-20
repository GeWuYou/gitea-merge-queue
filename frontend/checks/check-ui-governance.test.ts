import path from 'node:path'
import { fileURLToPath } from 'node:url'
import { describe, expect, it } from 'vitest'
import { checkI18nParity, checkSourceFile, runGovernanceChecks } from './check-ui-governance'

const frontendRoot = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..')

describe('check-ui-governance (15 rules)', () => {
  it('passes all governance rules on the real MergeRail frontend workspace', async () => {
    const violations = await runGovernanceChecks(frontendRoot)
    expect(violations).toEqual([])
  })

  it('catches native controls, native dialogs, raw tables in modules, explicit any, button title, img alt, and direct fetch', () => {
    const bad = `
      export function Bad(x: any) {
        window.confirm('sure?')
        fetch('/api/v1/repos')
        return (
          <div>
            <input type="checkbox" />
            <dialog open />
            <img src="/x.svg" />
            <Button title={t.ok}>Ok</Button>
            <table><tbody><tr><td>x</td></tr></tbody></table>
          </div>
        )
      }
    `
    const violations = checkSourceFile('src/modules/demo/Bad.tsx', bad)
    const rules = new Set(violations.map((v) => v.rule))
    expect(rules.has('no-explicit-any')).toBe(true)
    expect(rules.has('no-native-dialogs')).toBe(true)
    expect(rules.has('no-direct-fetch-in-modules')).toBe(true)
    expect(rules.has('no-native-controls')).toBe(true)
    expect(rules.has('a11y-button-img-guard')).toBe(true)
    expect(rules.has('no-raw-table-in-modules')).toBe(true)
  })

  it('catches datetime-locale-helper violations outside src/lib/utils.ts', () => {
    const sample = `
      export function renderDate(d: Date) {
        const a = d.toLocaleString()
        const b = new Intl.DateTimeFormat('en')
        const c = formatRelativeTime(d.toISOString())
        return [a, b, c]
      }
    `
    const violations = checkSourceFile('src/modules/demo/DateView.tsx', sample)
    const dtViolations = violations.filter((v) => v.rule === 'datetime-locale-helper')
    expect(dtViolations).toHaveLength(3)

    // Allowed inside centralized utils helper
    expect(checkSourceFile('src/lib/utils.ts', sample).filter((v) => v.rule === 'datetime-locale-helper')).toEqual([])
  })

  it('catches no-static-logo-img and no-native-select', () => {
    const sample = `
      export function Header() {
        return (
          <div>
            <img src="/logo.png" alt="Logo" />
            <select><option value="1">One</option></select>
          </div>
        )
      }
    `
    const violations = checkSourceFile('src/components/layout/BadHeader.tsx', sample)
    const rules = new Set(violations.map((v) => v.rule))
    expect(rules.has('no-static-logo-img')).toBe(true)
    expect(rules.has('no-native-select')).toBe(true)
  })

  it('catches no-hardcoded-a11y-or-toast in components and modules', () => {
    const sample = `
      export function Actions() {
        showToast('success', 'Saved changes')
        return <div aria-label="Close panel" title="Dismiss" />
      }
    `
    const violations = checkSourceFile('src/components/ui/BadActions.tsx', sample)
    const a11yToast = violations.filter((v) => v.rule === 'no-hardcoded-a11y-or-toast')
    expect(a11yToast).toHaveLength(3)
  })

  it('catches shared-pagination-only, table-mobile-fallback, and no-raw-hex-in-modules', () => {
    const sample = `
      export function LegacyList() {
        const nextPage = () => {}
        const accent = '#ff00aa'
        return (
          <div style={{ color: accent }}>
            <button onClick={nextPage}>Next</button>
            <table><tbody><tr><td>row</td></tr></tbody></table>
          </div>
        )
      }
    `
    const violations = checkSourceFile('src/modules/demo/LegacyList.tsx', sample)
    const rules = new Set(violations.map((v) => v.rule))
    expect(rules.has('shared-pagination-only')).toBe(true)
    expect(rules.has('table-mobile-fallback')).toBe(true)
    expect(rules.has('no-raw-hex-in-modules')).toBe(true)
  })

  it('catches document-lang-sync when src/stores/uiStore.ts drops documentElement.lang assignment', () => {
    const badStore = `export const useUIStore = () => ({ locale: 'zh-CN' })`
    const violations = checkSourceFile('src/stores/uiStore.ts', badStore)
    expect(violations.map((v) => v.rule)).toContain('document-lang-sync')

    const goodStore = `
      export function applyLocale(locale: string) {
        document.documentElement.lang = locale
      }
    `
    expect(checkSourceFile('src/stores/uiStore.ts', goodStore)).toEqual([])
  })

  it('catches i18n key parity issues', () => {
    const violations = checkI18nParity({ a: '你好 {x}' }, { a: 'Hello {y}', b: 'Extra' })
    expect(violations).toHaveLength(2)
  })
})
