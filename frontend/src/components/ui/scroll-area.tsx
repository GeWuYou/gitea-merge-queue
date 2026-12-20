import * as React from 'react'
import * as ScrollAreaPrimitive from '@radix-ui/react-scroll-area'
import { cn } from '@/lib/utils'

export interface AppScrollAreaProps extends React.ComponentPropsWithoutRef<typeof ScrollAreaPrimitive.Root> {
  orientation?: 'vertical' | 'horizontal' | 'both'
  hideScrollbar?: boolean
  viewportRef?: React.Ref<HTMLDivElement>
  viewportClassName?: string
  viewportTabIndex?: number
}

export const AppScrollArea = React.forwardRef<React.ComponentRef<typeof ScrollAreaPrimitive.Root>, AppScrollAreaProps>(
  (
    {
      orientation = 'vertical',
      type = 'hover',
      hideScrollbar = false,
      viewportRef,
      viewportClassName,
      viewportTabIndex,
      className,
      children,
      ...props
    },
    ref,
  ) => {
    const showVertical = !hideScrollbar && (orientation === 'vertical' || orientation === 'both')
    const showHorizontal = !hideScrollbar && (orientation === 'horizontal' || orientation === 'both')

    return (
      <ScrollAreaPrimitive.Root ref={ref} type={type} className={cn('relative overflow-hidden', className)} {...props}>
        <ScrollAreaPrimitive.Viewport
          ref={viewportRef}
          tabIndex={viewportTabIndex}
          className={cn(
            'h-full w-full rounded-[inherit] focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--app-ring)]',
            // Radix wraps viewport children in `display: table` which breaks `min-w-0`, `truncate`, and `sticky`.
            orientation === 'vertical' && '[&>div]:!block [&>div]:min-w-0',
            viewportClassName,
          )}
        >
          {children}
        </ScrollAreaPrimitive.Viewport>

        {showVertical && (
          <ScrollAreaPrimitive.Scrollbar
            orientation="vertical"
            className="flex touch-none select-none p-[1px] transition-opacity duration-[var(--app-motion-ui)] data-[state=hidden]:opacity-0 data-[state=visible]:opacity-100 w-[var(--app-scrollbar-size)]"
          >
            <ScrollAreaPrimitive.Thumb className="relative flex-1 rounded-full bg-[var(--app-scrollbar-thumb)] hover:bg-[var(--app-scrollbar-thumb-hover)] transition-colors" />
          </ScrollAreaPrimitive.Scrollbar>
        )}

        {showHorizontal && (
          <ScrollAreaPrimitive.Scrollbar
            orientation="horizontal"
            className="flex touch-none select-none flex-col p-[1px] transition-opacity duration-[var(--app-motion-ui)] data-[state=hidden]:opacity-0 data-[state=visible]:opacity-100 h-[var(--app-scrollbar-size)]"
          >
            <ScrollAreaPrimitive.Thumb className="relative flex-1 rounded-full bg-[var(--app-scrollbar-thumb)] hover:bg-[var(--app-scrollbar-thumb-hover)] transition-colors" />
          </ScrollAreaPrimitive.Scrollbar>
        )}

        {showVertical && showHorizontal && <ScrollAreaPrimitive.Corner className="bg-transparent" />}
      </ScrollAreaPrimitive.Root>
    )
  },
)
AppScrollArea.displayName = 'AppScrollArea'
