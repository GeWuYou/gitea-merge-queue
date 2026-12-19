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

  it('catches i18n key parity issues', () => {
    const violations = checkI18nParity({ a: '你好 {x}' }, { a: 'Hello {y}', b: 'Extra' })
    expect(violations).toHaveLength(2)
  })
})
