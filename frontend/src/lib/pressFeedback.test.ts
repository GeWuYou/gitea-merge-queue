import { afterEach, describe, expect, it } from 'vitest'
import { installPressFeedback } from './pressFeedback'

describe('installPressFeedback', () => {
  let cleanup: (() => void) | null = null

  afterEach(() => {
    cleanup?.()
    cleanup = null
    document.body.innerHTML = ''
    document.documentElement.removeAttribute('data-app-pointer-modality')
  })

  it('sets and clears data-app-pressing on enabled buttons and links, including nested children', () => {
    cleanup = installPressFeedback(document)
    document.body.innerHTML = `
      <button id="btn"><span>Save</span></button>
      <a id="lnk" href="/queues">Queues</a>
    `
    const btn = document.getElementById('btn')!
    const span = btn.querySelector('span')!
    const lnk = document.getElementById('lnk')!

    span.dispatchEvent(new PointerEvent('pointerdown', { bubbles: true, button: 0, pointerType: 'mouse' }))
    expect(btn.getAttribute('data-app-pressing')).toBe('true')
    expect(document.documentElement.getAttribute('data-app-pointer-modality')).toBe('true')

    document.dispatchEvent(new PointerEvent('pointerup', { bubbles: true }))
    expect(btn.hasAttribute('data-app-pressing')).toBe(false)

    lnk.dispatchEvent(new PointerEvent('pointerdown', { bubbles: true, button: 0, pointerType: 'touch' }))
    expect(lnk.getAttribute('data-app-pressing')).toBe('true')

    document.dispatchEvent(new PointerEvent('pointercancel', { bubbles: true }))
    expect(lnk.hasAttribute('data-app-pressing')).toBe(false)
  })

  it('ignores disabled buttons, aria-disabled controls, secondary mouse clicks, and non-interactive elements', () => {
    cleanup = installPressFeedback(document)
    document.body.innerHTML = `
      <button id="dis" disabled>Disabled</button>
      <a id="aria-dis" href="/x" aria-disabled="true">Aria Disabled</a>
      <div id="plain">Plain</div>
      <button id="ok">OK</button>
    `

    document.getElementById('dis')!.dispatchEvent(new PointerEvent('pointerdown', { bubbles: true, button: 0 }))
    expect(document.getElementById('dis')!.hasAttribute('data-app-pressing')).toBe(false)

    document.getElementById('aria-dis')!.dispatchEvent(new PointerEvent('pointerdown', { bubbles: true, button: 0 }))
    expect(document.getElementById('aria-dis')!.hasAttribute('data-app-pressing')).toBe(false)

    document.getElementById('plain')!.dispatchEvent(new PointerEvent('pointerdown', { bubbles: true, button: 0 }))
    expect(document.getElementById('plain')!.hasAttribute('data-app-pressing')).toBe(false)

    document
      .getElementById('ok')!
      .dispatchEvent(new PointerEvent('pointerdown', { bubbles: true, button: 2, pointerType: 'mouse' }))
    expect(document.getElementById('ok')!.hasAttribute('data-app-pressing')).toBe(false)
  })

  it('clears pressing on window blur and clears pointer modality on keydown', () => {
    cleanup = installPressFeedback(document)
    document.body.innerHTML = `<button id="btn">Click</button>`
    const btn = document.getElementById('btn')!

    btn.dispatchEvent(new PointerEvent('pointerdown', { bubbles: true, button: 0 }))
    expect(btn.getAttribute('data-app-pressing')).toBe('true')
    expect(document.documentElement.getAttribute('data-app-pointer-modality')).toBe('true')

    window.dispatchEvent(new Event('blur'))
    expect(btn.hasAttribute('data-app-pressing')).toBe(false)

    document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Tab', bubbles: true }))
    expect(document.documentElement.hasAttribute('data-app-pointer-modality')).toBe(false)
  })
})
