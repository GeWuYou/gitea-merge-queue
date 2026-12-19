import { afterEach, describe, expect, it } from 'vitest'
import { cleanup, render } from '@testing-library/react'
import { BrandMark } from './BrandMark'
import { BRAND_MARK_PATHS, BRAND_MARK_VIEWBOX } from './brandMarkGeometry'
import { useUIStore } from '@/stores/uiStore'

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

  it('syncs dynamic SVG favicon from live CSS tokens on theme/accent changes and documentElement.lang on locale changes', () => {
    useUIStore.getState().setTheme('dark')
    useUIStore.getState().setAccent('sakura')

    const iconLink = document.querySelector<HTMLLinkElement>('link[rel="icon"]')
    expect(iconLink).not.toBeNull()
    expect(iconLink?.type).toBe('image/svg+xml')
    expect(iconLink?.href).toContain('data:image/svg+xml')
    const decodedHref = decodeURIComponent(iconLink?.href ?? '')
    expect(decodedHref).toContain('#f67da0')
    expect(decodedHref).toContain('#7aa8ff')
    expect(decodedHref).toContain('#210711')
    expect(decodedHref).toContain(BRAND_MARK_PATHS.railhead)

    useUIStore.getState().setLocale('en')
    expect(document.documentElement.lang).toBe('en')

    useUIStore.getState().setLocale('zh-CN')
    expect(document.documentElement.lang).toBe('zh-CN')
  })
})
