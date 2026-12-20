import { describe, expect, it } from 'vitest'
import { auditSelectLayoutSource } from './check-select-layout-governance'

describe('check-select-layout-governance', () => {
  it('accepts AppSelect with valid layout and no unbounded width class', () => {
    expect(
      auditSelectLayoutSource(
        'export const X = () => <AppSelect layout="field" value="a" onValueChange={() => {}} options={[]} />',
        'src/modules/foo/X.tsx',
      ),
    ).toEqual([])
  })

  it('flags missing layout, unbounded w-full/flex-1, and inline 100% width', () => {
    expect(
      auditSelectLayoutSource(
        'export const X = () => <AppSelect value="a" onValueChange={() => {}} options={[]} />',
        'src/modules/foo/X.tsx',
      ),
    ).toHaveLength(1)

    expect(
      auditSelectLayoutSource(
        'export const X = () => <AppSelect layout="compact" className="w-full h-9" value="a" onValueChange={() => {}} options={[]} />',
        'src/modules/foo/X.tsx',
      ),
    ).toHaveLength(1)

    expect(
      auditSelectLayoutSource(
        'export const X = () => <AppSelect layout="field" style={{ width: "100%" }} value="a" onValueChange={() => {}} options={[]} />',
        'src/modules/foo/X.tsx',
      ),
    ).toHaveLength(1)
  })
})
