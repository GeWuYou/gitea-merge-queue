import { afterEach, describe, expect, it } from 'vitest'
import { cleanup, render } from '@testing-library/react'
import { BrandMark } from './BrandMark'
import { useUIStore } from '@/stores/uiStore'

describe('BrandMark & dynamic theme favicon / lang sync', () => {
  afterEach(() => {
    cleanup()
    useUIStore.getState().setTheme('light')
    useUIStore.getState().setAccent('cobalt')
  })

  it('renders crisp geometric SVG bound to CSS theme variables with unique gradient IDs across instances', () => {
    const { container } = render(
      <div>
        <BrandMark ariaLabel="MergeRail Primary" />
        <BrandMark ariaLabel="MergeRail Secondary" />
      </div>,
    )

    const svgs = container.querySelectorAll('svg')
    expect(svgs).toHaveLength(2)
    expect(svgs[0].getAttribute('viewBox')).toBe('0 0 36 36')

    const gradients = container.querySelectorAll('linearGradient')
    expect(gradients).toHaveLength(2)
    expect(gradients[0].id).toBeTruthy()
    expect(gradients[1].id).toBeTruthy()
    expect(gradients[0].id).not.toBe(gradients[1].id)

    const html = container.innerHTML
    expect(html).toContain('var(--app-primary)')
    expect(html).toContain('var(--app-accent-secondary)')
    expect(html).toContain('var(--app-on-primary)')
  })

  it('syncs dynamic SVG favicon on theme/accent changes and documentElement.lang on locale changes', () => {
    useUIStore.getState().setTheme('dark')
    useUIStore.getState().setAccent('sakura')

    const iconLink = document.querySelector<HTMLLinkElement>('link[rel="icon"]')
    expect(iconLink).not.toBeNull()
    expect(iconLink?.type).toBe('image/svg+xml')
    expect(iconLink?.href).toContain('data:image/svg+xml')
    const decodedHref = decodeURIComponent(iconLink?.href ?? '')
    expect(decodedHref).toContain('#f67da0')
    expect(decodedHref).toContain('#210711')

    useUIStore.getState().setLocale('en')
    expect(document.documentElement.lang).toBe('en')

    useUIStore.getState().setLocale('zh-CN')
    expect(document.documentElement.lang).toBe('zh-CN')
  })
})
