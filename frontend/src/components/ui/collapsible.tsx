import { useEffect, useRef, type ReactNode, type RefObject } from 'react'
import { cn } from '@/lib/utils'

export interface AppCollapsibleProps {
  open: boolean
  children: ReactNode
  className?: string
  innerClassName?: string
  triggerRef?: RefObject<HTMLElement | null>
  id?: string
  testId?: string
}

export function AppCollapsible({
  open,
  children,
  className,
  innerClassName,
  triggerRef,
  id,
  testId,
}: AppCollapsibleProps) {
  const containerRef = useRef<HTMLDivElement | null>(null)
  const wasOpenRef = useRef(open)

  useEffect(() => {
    const el = containerRef.current
    if (!el) return

    if (wasOpenRef.current && !open) {
      const active = document.activeElement
      if (active && el.contains(active)) {
        triggerRef?.current?.focus({ preventScroll: true })
      }
    }
    wasOpenRef.current = open

    if (open) {
      el.inert = false
      el.removeAttribute('inert')
    } else {
      el.inert = true
      el.setAttribute('inert', '')
    }
  }, [open, triggerRef])

  return (
    <div
      ref={containerRef}
      id={id}
      data-testid={testId}
      data-open={open ? 'true' : 'false'}
      aria-hidden={!open || undefined}
      className={cn('app-collapsible', className)}
    >
      <div className={cn('app-collapsible-inner', innerClassName)}>{children}</div>
    </div>
  )
}
