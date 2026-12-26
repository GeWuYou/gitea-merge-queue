import fs from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import { afterEach, describe, expect, it } from 'vitest'
import { cleanup, render } from '@testing-library/react'
import { BrandMark } from './BrandMark'
import { BRAND_MARK_PATHS, BRAND_MARK_VIEWBOX, mixHexSrgb } from './brandMarkGeometry'
import { useUIStore, type AccentPreset, type Theme } from '@/stores/uiStore'

const __dirname = path.dirname(fileURLToPath(import.meta.url))
const FRONTEND_DIR = path.resolve(__dirname, '../../..')

function extractCssBlock(css: string, selectorRegex: RegExp): string {
  const match = css.match(selectorRegex)
  if (!match || match.index === undefined) throw new Error(`Missing selector ${selectorRegex}`)
  const openIdx = css.indexOf('{', match.index)
  let depth = 0
  for (let i = openIdx; i < css.length; i += 1) {
    if (css[i] === '{') depth += 1
    else if (css[i] === '}') {
      depth -= 1
      if (depth === 0) return css.slice(openIdx + 1, i)
    }
  }
  throw new Error(`Unclosed block for ${selectorRegex}`)
}

function readCssVar(block: string, name: string): string | null {
  const re = new RegExp(`${name.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')}\\s*:\\s*([^;]+);`)
  const m = block.match(re)
  return m ? m[1].trim() : null
}

describe('BrandMark & dynamic theme favicon / lang sync', () => {
  afterEach(() => {
    cleanup()
    useUIStore.getState().setTheme('light')
    useUIStore.getState().setAccent('cobalt')
  })

  it('renders Precision Switch Rail geometric SVG bound to CSS theme variables with unique gradient IDs', () => {
    const { container } = render(
      <div>
        <BrandMark ariaLabel="MergeRail Primary" />
        <BrandMark ariaLabel="MergeRail Secondary" />
      </div>,
    )

    const svgs = container.querySelectorAll('svg')
    expect(svgs).toHaveLength(2)
    expect(svgs[0].getAttribute('viewBox')).toBe(BRAND_MARK_VIEWBOX)

    const bgGradients = container.querySelectorAll('linearGradient[id^="mergerail-brand-grad-"]')
    expect(bgGradients).toHaveLength(2)
    expect(bgGradients[0].id).toBeTruthy()
    expect(bgGradients[1].id).toBeTruthy()
    expect(bgGradients[0].id).not.toBe(bgGradients[1].id)

    const html = container.innerHTML
    expect(html).toContain('var(--app-primary)')
    expect(html).toContain('var(--app-accent-secondary)')
    expect(html).toContain('var(--app-on-primary)')
    expect(html).toContain(BRAND_MARK_PATHS.mainRail)
    expect(html).toContain(BRAND_MARK_PATHS.railhead)
    expect(html).toContain(BRAND_MARK_PATHS.switchRail)
  })

  it('syncs single HTTP SVG favicon link on theme/accent changes, strips alternate icons, and syncs documentElement.lang', () => {
    const stray = document.createElement('link')
    stray.rel = 'alternate icon'
    stray.href = '/favicon.png'
    document.head.appendChild(stray)

    useUIStore.getState().setTheme('dark')
    useUIStore.getState().setAccent('sakura')

    const allIcons = document.head.querySelectorAll<HTMLLinkElement>('link[rel*="icon"]:not([rel="apple-touch-icon"])')
    expect(allIcons).toHaveLength(1)
    const iconLink = allIcons[0]
    expect(iconLink?.type).toBe('image/svg+xml')
    expect(iconLink?.getAttribute('href')).toBe('/favicons/dark-sakura.svg')

    useUIStore.getState().setLocale('en')
    expect(document.documentElement.lang).toBe('en')

    useUIStore.getState().setLocale('zh-CN')
    expect(document.documentElement.lang).toBe('zh-CN')
  })

  it('keeps all 8 exported static themed SVG favicons synchronized with src/styles/tokens.css', () => {
    const css = fs.readFileSync(path.join(FRONTEND_DIR, 'src/styles/tokens.css'), 'utf8')
    const modes: readonly Theme[] = ['light', 'dark']
    const accents: readonly AccentPreset[] = ['cobalt', 'sakura', 'astral', 'emerald']

    for (const mode of modes) {
      const baseBlock =
        mode === 'light' ? extractCssBlock(css, /:root\s*\{/) : extractCssBlock(css, /:root\[data-theme=['"]dark['"]\]/)
      for (const accent of accents) {
        const block =
          accent === 'cobalt'
            ? baseBlock
            : extractCssBlock(
                css,
                mode === 'light'
                  ? new RegExp(`:root\\[data-accent=['"]${accent}['"]\\]\\s*\\{`)
                  : new RegExp(`:root\\[data-theme=['"]dark['"]\\]\\[data-accent=['"]${accent}['"]\\]`),
              )
        const primary = readCssVar(block, '--app-primary') ?? readCssVar(baseBlock, '--app-primary')!
        const secondary =
          readCssVar(block, '--app-accent-secondary') ?? readCssVar(baseBlock, '--app-accent-secondary')!
        const onPrimary = readCssVar(block, '--app-on-primary') ?? readCssVar(baseBlock, '--app-on-primary')!
        const expectedEnd = mixHexSrgb(primary, secondary, 0.58)

        const svgPath = path.join(FRONTEND_DIR, `public/favicons/${mode}-${accent}.svg`)
        expect(fs.existsSync(svgPath)).toBe(true)
        const svg = fs.readFileSync(svgPath, 'utf8')
        expect(svg).toContain(`stop-color="${primary}"`)
        expect(svg).toContain(`stop-color="${expectedEnd}"`)
        expect(svg).toContain(`stroke="${onPrimary}"`)
        expect(svg).toContain(BRAND_MARK_PATHS.railhead)
      }
    }
  })
})
