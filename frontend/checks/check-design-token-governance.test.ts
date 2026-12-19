import path from 'node:path'
import { fileURLToPath } from 'node:url'
import { describe, expect, it } from 'vitest'
import { checkDesignTokenFile, checkDesignTokenGovernance } from './check-design-token-governance'

const frontendRoot = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..')

describe('check-design-token-governance', () => {
  it('passes with zero violations on the real MergeRail frontend workspace', () => {
    expect(checkDesignTokenGovernance(frontendRoot)).toEqual([])
  })

  it('catches raw hex, rgb/rgba/hsl/oklch, Tailwind palette utilities, and runtime color map regressions', () => {
    const sample = `
      export function Bad() {
        return <div className="bg-white text-slate-500 border-red-400" style={{ color: '#2563eb', background: 'rgba(0,0,0,0.5)' }} />
      }
    `
    const violations = checkDesignTokenFile('src/components/ui/Bad.tsx', sample)
    const rules = new Set(violations.map((v) => v.rule))
    expect(rules.has('no-raw-hex-color')).toBe(true)
    expect(rules.has('no-raw-css-color-fn')).toBe(true)
    expect(rules.has('no-tailwind-raw-color-utility')).toBe(true)

    const contractViolations = checkDesignTokenFile('src/stores/uiStore.ts', 'const FAVICON_PALETTE = {}')
    expect(contractViolations.some((v) => v.rule === 'runtime-token-contract')).toBe(true)
  })
})
