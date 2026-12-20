import { useEffect, useRef, useState } from 'react'

export interface DeferredPendingOptions {
  /** Delay before showing pending UI (prevents fast-load flicker). Default: 250ms. */
  delayMs?: number
  /** Minimum duration pending UI remains visible once shown. Default: 500ms. */
  minVisibleMs?: number
}

/**
 * Anti-flicker pending state hook:
 * - Suppresses brief pending states shorter than `delayMs`.
 * - Once visible, holds visible for at least `minVisibleMs` so spinners/skeletons do not flash.
 */
export function useDeferredPending(
  isPending: boolean,
  { delayMs = 250, minVisibleMs = 500 }: DeferredPendingOptions = {},
): boolean {
  const [visible, setVisible] = useState(false)
  const shownAtRef = useRef<number | null>(null)
  const showTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null)
  const hideTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null)

  useEffect(() => {
    if (isPending) {
      if (hideTimerRef.current !== null) {
        clearTimeout(hideTimerRef.current)
        hideTimerRef.current = null
      }
      if (visible || showTimerRef.current !== null) return

      if (delayMs <= 0) {
        shownAtRef.current = Date.now()
        setVisible(true)
        return
      }

      showTimerRef.current = setTimeout(() => {
        showTimerRef.current = null
        shownAtRef.current = Date.now()
        setVisible(true)
      }, delayMs)
      return
    }

    if (showTimerRef.current !== null) {
      clearTimeout(showTimerRef.current)
      showTimerRef.current = null
    }

    if (!visible) return

    const elapsed = shownAtRef.current !== null ? Date.now() - shownAtRef.current : minVisibleMs
    const remaining = Math.max(0, minVisibleMs - elapsed)

    if (remaining === 0) {
      shownAtRef.current = null
      setVisible(false)
      return
    }

    if (hideTimerRef.current !== null) {
      clearTimeout(hideTimerRef.current)
    }
    hideTimerRef.current = setTimeout(() => {
      hideTimerRef.current = null
      shownAtRef.current = null
      setVisible(false)
    }, remaining)
  }, [isPending, visible, delayMs, minVisibleMs])

  useEffect(() => {
    return () => {
      if (showTimerRef.current !== null) {
        clearTimeout(showTimerRef.current)
        showTimerRef.current = null
      }
      if (hideTimerRef.current !== null) {
        clearTimeout(hideTimerRef.current)
        hideTimerRef.current = null
      }
    }
  }, [])

  return visible
}
