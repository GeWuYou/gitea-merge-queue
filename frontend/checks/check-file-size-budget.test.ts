import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import { describe, expect, it } from 'vitest'
import { checkFileSizeBudget } from './check-file-size-budget'

const frontendRoot = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..')

describe('check-file-size-budget', () => {
  it('passes with zero violations on the real MergeRail frontend workspace', () => {
    expect(checkFileSizeBudget(frontendRoot)).toEqual([])
  })

  it('rejects new source files exceeding defaultMaxLines', () => {
    const tmp = fs.mkdtempSync(path.join(os.tmpdir(), 'mr-filesize-'))
    try {
      fs.mkdirSync(path.join(tmp, 'src/modules/demo'), { recursive: true })
      fs.mkdirSync(path.join(tmp, 'checks'), { recursive: true })
      fs.writeFileSync(
        path.join(tmp, 'checks/file-size-baseline.json'),
        JSON.stringify({ defaultMaxLines: 10, ratchetOverrides: {} }),
      )
      fs.writeFileSync(
        path.join(tmp, 'src/modules/demo/Huge.tsx'),
        Array.from({ length: 15 }, (_, i) => `export const x${i} = ${i}`).join('\n'),
      )

      const violations = checkFileSizeBudget(tmp)
      expect(violations).toHaveLength(1)
      expect(violations[0].file).toBe('src/modules/demo/Huge.tsx')
    } finally {
      fs.rmSync(tmp, { recursive: true, force: true })
    }
  })
})
