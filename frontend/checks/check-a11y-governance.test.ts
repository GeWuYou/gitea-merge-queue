import path from 'node:path'
import { fileURLToPath } from 'node:url'
import { describe, expect, it } from 'vitest'
import { checkA11yFile, checkA11yGovernance } from './check-a11y-governance'

const frontendRoot = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..')

describe('check-a11y-governance', () => {
  it('passes with zero violations on the real MergeRail frontend workspace', () => {
    expect(checkA11yGovernance(frontendRoot)).toEqual([])
  })

  it('catches icon-only buttons without accessible labels while allowing labeled or sr-only buttons', () => {
    const bad = `
      export function Sample() {
        return (
          <div>
            <Button size="icon"><Trash2 className="h-4 w-4" /></Button>
            <button onClick={() => {}}><X /></button>
            <Button size="icon" aria-label={t.delete}><Trash2 /></Button>
            <button><Trash2 /><span className="sr-only">Delete</span></button>
            <Button><RefreshCw /><span>Reload</span></Button>
          </div>
        )
      }
    `
    const violations = checkA11yFile('src/modules/demo/Sample.tsx', bad)
    expect(violations.filter((v) => v.rule === 'icon-only-button-label')).toHaveLength(2)
  })

  it('catches nested interactive elements while allowing Radix Button asChild wrapping an anchor', () => {
    const sample = `
      export function Sample() {
        return (
          <div>
            <a href="/x"><Button>Inside link</Button></a>
            <button><button>Double button</button></button>
            <Button asChild><a href="/ok">Valid Slot Link</a></Button>
          </div>
        )
      }
    `
    const violations = checkA11yFile('src/modules/demo/Sample.tsx', sample)
    expect(violations.filter((v) => v.rule === 'no-nested-interactive')).toHaveLength(2)
  })

  it('catches clickable non-interactive elements lacking role or keyboard handler', () => {
    const sample = `
      export function Sample() {
        return (
          <div>
            <div onClick={() => {}}>Bad div</div>
            <span onClick={() => {}} role="button">Missing key handler</span>
            <tr onClick={() => {}} onKeyDown={() => {}}>Missing role</tr>
            <li onClick={() => {}} role="button" onKeyDown={() => {}}>Accessible item</li>
          </div>
        )
      }
    `
    const violations = checkA11yFile('src/modules/demo/Sample.tsx', sample)
    expect(violations.filter((v) => v.rule === 'no-clickable-non-interactive')).toHaveLength(3)
  })
})
