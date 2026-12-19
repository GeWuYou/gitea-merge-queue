import path from 'node:path'
import { fileURLToPath } from 'node:url'
import { describe, expect, it } from 'vitest'
import { checkModuleBoundaries, checkModuleBoundariesFile } from './check-module-boundaries'

const frontendRoot = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..')

describe('check-module-boundaries', () => {
  it('passes with zero violations on the real MergeRail frontend workspace', () => {
    expect(checkModuleBoundaries(frontendRoot)).toEqual([])
  })

  it('catches UI/data layer upward imports, static three.js imports, and cross-module deep imports', () => {
    expect(
      checkModuleBoundariesFile('src/components/data/Bad.tsx', `import { api } from '@/api/client'`).map((v) => v.rule),
    ).toEqual(['data-layer-no-modules-or-api'])

    expect(
      checkModuleBoundariesFile('src/components/layout/AppShell.tsx', `import { Scene } from 'three'`).map(
        (v) => v.rule,
      ),
    ).toEqual(['three-lazy-only'])

    expect(
      checkModuleBoundariesFile(
        'src/modules/repos/ReposPage.tsx',
        `import { AccessUsersTab } from '@/modules/access/AccessUsersTab'`,
      ).map((v) => v.rule),
    ).toEqual(['no-cross-module-deep-import'])
  })
})
