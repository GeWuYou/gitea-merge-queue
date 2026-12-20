import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import { describe, expect, it } from 'vitest'
import {
  checkMockDistOutput,
  checkMockProductionExclusion,
  checkMockSourceFile,
} from './check-mock-production-exclusion'

const frontendRoot = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..')

describe('check-mock-production-exclusion', () => {
  it('passes with zero violations on the real MergeRail frontend workspace', () => {
    expect(checkMockProductionExclusion(frontendRoot, { requireDist: false })).toEqual([])
  })

  it('catches mock/fixture files and test imports in runtime src/', () => {
    const badCode = `
      import { mockRepos } from './mocks/repos'
      import { render } from '@testing-library/react'
      export async function loadFixture() {
        return import('../fixtures/sample.fixture')
      }
    `
    const violations = checkMockSourceFile('src/modules/repos/ReposPage.tsx', badCode)
    expect(violations.filter((v) => v.rule === 'no-mock-import-in-runtime-src')).toHaveLength(3)

    const mockFileViolations = checkMockSourceFile('src/modules/repos/repos.mock.ts', 'export const x = 1')
    expect(mockFileViolations.some((v) => v.rule === 'no-mock-file-in-runtime-src')).toBe(true)

    // Test files are allowed to import mocks/testing libraries
    expect(checkMockSourceFile('src/modules/repos/ReposPage.test.tsx', badCode)).toEqual([])
  })

  it('catches leaked mock chunks and test runtime tokens in built dist/', () => {
    const tmp = fs.mkdtempSync(path.join(os.tmpdir(), 'mr-mock-dist-'))
    try {
      fs.mkdirSync(path.join(tmp, 'dist/.vite'), { recursive: true })
      fs.mkdirSync(path.join(tmp, 'dist/assets'), { recursive: true })
      fs.writeFileSync(
        path.join(tmp, 'dist/.vite/manifest.json'),
        JSON.stringify({
          'src/main.tsx': { file: 'assets/index-abc.js', src: 'src/main.tsx' },
          'src/mocks/handlers.ts': { file: 'assets/handlers-def.js', src: 'src/mocks/handlers.ts' },
        }),
      )
      fs.writeFileSync(path.join(tmp, 'dist/assets/index-abc.js'), 'console.log("ok")')
      fs.writeFileSync(path.join(tmp, 'dist/assets/handlers-def.js'), 'const w = setupWorker()')

      const violations = checkMockDistOutput(tmp, { requireDist: true })
      expect(violations.some((v) => v.rule === 'no-mock-chunk-in-dist')).toBe(true)
      expect(violations.some((v) => v.rule === 'no-mock-token-in-dist')).toBe(true)
    } finally {
      fs.rmSync(tmp, { recursive: true, force: true })
    }
  })
})
