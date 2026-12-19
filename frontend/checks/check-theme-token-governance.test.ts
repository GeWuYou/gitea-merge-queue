import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import { describe, expect, it } from 'vitest'
import { checkThemeTokenGovernance } from './check-theme-token-governance'

const frontendRoot = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..')

describe('check-theme-token-governance', () => {
  it('passes on the real MergeRail frontend workspace', () => {
    expect(checkThemeTokenGovernance(frontendRoot)).toEqual([])
  })

  it('rejects --app-chart-* overrides inside accent selectors and undefined var(--app-*) references', () => {
    const tmp = fs.mkdtempSync(path.join(os.tmpdir(), 'mr-theme-check-'))
    try {
      const realTokens = fs.readFileSync(path.join(frontendRoot, 'src/styles/tokens.css'), 'utf8')
      fs.mkdirSync(path.join(tmp, 'src/styles'), { recursive: true })
      fs.mkdirSync(path.join(tmp, 'src/modules'), { recursive: true })
      fs.writeFileSync(
        path.join(tmp, 'src/styles/tokens.css'),
        `${realTokens}\n:root[data-accent='sakura'] { --app-chart-updates: #ff0000; }\n`,
      )
      fs.writeFileSync(
        path.join(tmp, 'src/modules/Demo.tsx'),
        'export const x = "text-[var(--app-nonexistent-color)]"\n',
      )

      const violations = checkThemeTokenGovernance(tmp)
      expect(violations.some((v) => v.rule === 'chart-token-accent-override')).toBe(true)
      expect(violations.some((v) => v.rule === 'undefined-token-reference')).toBe(true)
    } finally {
      fs.rmSync(tmp, { recursive: true, force: true })
    }
  })
})
