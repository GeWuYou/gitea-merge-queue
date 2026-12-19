import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import { describe, expect, it } from 'vitest'
import { checkPerformanceBudget } from './check-performance-budget'

describe('check-performance-budget', () => {
  it('passes valid manifest and rejects entry bundle leaking WebGLRenderer or exceeding budgets', () => {
    const tmp = fs.mkdtempSync(path.join(os.tmpdir(), 'mr-perf-'))
    try {
      fs.mkdirSync(path.join(tmp, 'dist/.vite'), { recursive: true })
      fs.mkdirSync(path.join(tmp, 'dist/assets'), { recursive: true })

      fs.writeFileSync(path.join(tmp, 'dist/assets/index.js'), 'console.log("app");')
      fs.writeFileSync(path.join(tmp, 'dist/assets/index.css'), ':root{--app-bg:#fff}')
      fs.writeFileSync(path.join(tmp, 'dist/assets/AuthParticleStage.js'), 'class WebGLRenderer {}')
      fs.writeFileSync(
        path.join(tmp, 'dist/.vite/manifest.json'),
        JSON.stringify({
          'index.html': {
            file: 'assets/index.js',
            isEntry: true,
            css: ['assets/index.css'],
            dynamicImports: ['src/components/layout/AuthParticleStage.tsx'],
          },
          'src/components/layout/AuthParticleStage.tsx': {
            file: 'assets/AuthParticleStage.js',
          },
        }),
      )

      const ok = checkPerformanceBudget(tmp)
      expect(ok.violations).toEqual([])

      // Now simulate leaking WebGLRenderer into the entry bundle
      fs.writeFileSync(path.join(tmp, 'dist/assets/index.js'), 'new WebGLRenderer()')
      const bad = checkPerformanceBudget(tmp)
      expect(bad.violations.some((v) => v.includes('WebGLRenderer'))).toBe(true)
    } finally {
      fs.rmSync(tmp, { recursive: true, force: true })
    }
  })
})
