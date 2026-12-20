const PRESSABLE_SELECTOR = 'button, a[href]'
const PRESSING_ATTR = 'data-app-pressing'
const POINTER_MODALITY_ATTR = 'data-app-pointer-modality'

function isElementDisabled(el: HTMLElement): boolean {
  if (el instanceof HTMLButtonElement && el.disabled) return true
  return el.hasAttribute('disabled') || el.getAttribute('aria-disabled') === 'true'
}

function findPressableTarget(target: EventTarget | null): HTMLElement | null {
  if (!(target instanceof Element)) return null
  const pressable = target.closest<HTMLElement>(PRESSABLE_SELECTOR)
  if (!pressable || isElementDisabled(pressable)) return null
  return pressable
}

/**
 * Installs document-level tactile press feedback (`data-app-pressing="true"`)
 * and pointer-modality focus suppression (`data-app-pointer-modality="true"` on `<html>`).
 */
export function installPressFeedback(doc: Document = document): () => void {
  if (typeof window === 'undefined' || !doc) return () => {}

  let activeEl: HTMLElement | null = null

  function clearPressing() {
    if (!activeEl) return
    activeEl.removeAttribute(PRESSING_ATTR)
    activeEl = null
  }

  function handlePointerDown(event: PointerEvent) {
    doc.documentElement.setAttribute(POINTER_MODALITY_ATTR, 'true')
    if (event.pointerType === 'mouse' && event.button !== 0) return

    clearPressing()
    const target = findPressableTarget(event.target)
    if (!target) return
    target.setAttribute(PRESSING_ATTR, 'true')
    activeEl = target
  }

  function handlePointerEnd() {
    clearPressing()
  }

  function handleVisibilityChange() {
    if (doc.visibilityState === 'hidden') clearPressing()
  }

  function handleKeyDown() {
    doc.documentElement.removeAttribute(POINTER_MODALITY_ATTR)
  }

  const win = doc.defaultView ?? window

  doc.addEventListener('pointerdown', handlePointerDown, { passive: true })
  doc.addEventListener('pointerup', handlePointerEnd, { passive: true })
  doc.addEventListener('pointercancel', handlePointerEnd, { passive: true })
  doc.addEventListener('visibilitychange', handleVisibilityChange)
  doc.addEventListener('keydown', handleKeyDown, { passive: true })
  win.addEventListener('blur', handlePointerEnd)

  return () => {
    doc.removeEventListener('pointerdown', handlePointerDown)
    doc.removeEventListener('pointerup', handlePointerEnd)
    doc.removeEventListener('pointercancel', handlePointerEnd)
    doc.removeEventListener('visibilitychange', handleVisibilityChange)
    doc.removeEventListener('keydown', handleKeyDown)
    win.removeEventListener('blur', handlePointerEnd)
    clearPressing()
    doc.documentElement.removeAttribute(POINTER_MODALITY_ATTR)
  }
}
