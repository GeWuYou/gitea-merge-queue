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

  it('catches bare 100vh and magic high arbitrary z-index values while allowing 100dvh/100svh and z-50', () => {
    const bad = `
      export function BadLayout() {
        return <div className="min-h-[100vh] z-[9999] sm:z-[999]" style={{ height: '100vh' }} />
      }
    `
    const violations = checkDesignTokenFile('src/components/layout/BadLayout.tsx', bad)
    expect(violations.filter((v) => v.rule === 'no-bare-100vh')).toHaveLength(2)
    expect(violations.filter((v) => v.rule === 'no-magic-z-index')).toHaveLength(2)

    const good = `
      export function GoodLayout() {
        return <div className="min-h-dvh h-[100svh] z-50" />
      }
    `
    expect(checkDesignTokenFile('src/components/layout/GoodLayout.tsx', good)).toEqual([])
  })
})
