import { useCallback, useEffect, useRef, useState, type ReactNode } from 'react'
import * as PopoverPrimitive from '@radix-ui/react-popover'
import { cn } from '@/lib/utils'

export interface AppHoverPopoverProps {
  /** Semantic trigger element (must be a button or focusable interactive element). */
  trigger: ReactNode
  /** Rich detail content rendered inside the floating popover card. */
  content: ReactNode
  /** Optional container wrapping the trigger/anchor; hovering anywhere inside opens the popover. */
  children?: (ctx: {
    onMouseEnter: () => void
    onMouseLeave: () => void
    open: boolean
    triggerNode: ReactNode
  }) => ReactNode
  side?: 'top' | 'right' | 'bottom' | 'left'
  align?: 'start' | 'center' | 'end'
  sideOffset?: number
  openDelayMs?: number
  closeDelayMs?: number
  contentClassName?: string
  testId?: string
}

/**
 * WCAG 1.4.13 hover-or-focus popover built on Radix Popover.
 * Supports delayed hover open, hoverable content grace period, Esc dismissal, and keyboard/touch click toggle.
 */
export function AppHoverPopover({
  trigger,
  content,
  children,
  side = 'top',
  align = 'center',
  sideOffset = 8,
  openDelayMs = 150,
  closeDelayMs = 120,
  contentClassName,
  testId,
}: AppHoverPopoverProps) {
  const [open, setOpen] = useState(false)
  const openTimerRef = useRef<number | null>(null)
  const closeTimerRef = useRef<number | null>(null)

  const clearTimers = useCallback(() => {
    if (openTimerRef.current !== null) {
      window.clearTimeout(openTimerRef.current)
      openTimerRef.current = null
    }
    if (closeTimerRef.current !== null) {
      window.clearTimeout(closeTimerRef.current)
      closeTimerRef.current = null
    }
  }, [])

  useEffect(() => clearTimers, [clearTimers])

  const handleMouseEnter = useCallback(() => {
    if (closeTimerRef.current !== null) {
      window.clearTimeout(closeTimerRef.current)
      closeTimerRef.current = null
    }
    if (open) return
    if (openTimerRef.current !== null) return
    openTimerRef.current = window.setTimeout(() => {
      openTimerRef.current = null
      setOpen(true)
    }, openDelayMs)
  }, [open, openDelayMs])

  const handleMouseLeave = useCallback(() => {
    if (openTimerRef.current !== null) {
      window.clearTimeout(openTimerRef.current)
      openTimerRef.current = null
    }
    if (!open) return
    closeTimerRef.current = window.setTimeout(() => {
      closeTimerRef.current = null
      setOpen(false)
    }, closeDelayMs)
  }, [open, closeDelayMs])

  const handleOpenChange = useCallback(
    (next: boolean) => {
      clearTimers()
      setOpen(next)
    },
    [clearTimers],
  )

  return (
    <PopoverPrimitive.Root open={open} onOpenChange={handleOpenChange}>
      {children ? (
        <PopoverPrimitive.Anchor asChild>
          {children({
            onMouseEnter: handleMouseEnter,
            onMouseLeave: handleMouseLeave,
            open,
            triggerNode: <PopoverPrimitive.Trigger asChild>{trigger}</PopoverPrimitive.Trigger>,
          })}
        </PopoverPrimitive.Anchor>
      ) : (
        <PopoverPrimitive.Trigger asChild onMouseEnter={handleMouseEnter} onMouseLeave={handleMouseLeave}>
          {trigger}
        </PopoverPrimitive.Trigger>
      )}
      <PopoverPrimitive.Portal>
        <PopoverPrimitive.Content
          data-testid={testId}
          side={side}
          align={align}
          sideOffset={sideOffset}
          onOpenAutoFocus={(e) => e.preventDefault()}
          onMouseEnter={handleMouseEnter}
          onMouseLeave={handleMouseLeave}
          className={cn(
            'z-50 w-72 max-w-[min(22rem,calc(100vw-2rem))] rounded-xl border border-[var(--app-border)] bg-[var(--app-surface-raised)] p-3.5 text-xs text-[var(--app-fg)] shadow-[var(--app-shadow-floating)] focus:outline-none app-popover-motion',
            contentClassName,
          )}
        >
          {content}
        </PopoverPrimitive.Content>
      </PopoverPrimitive.Portal>
    </PopoverPrimitive.Root>
  )
}
