import * as React from 'react'
import * as LabelPrimitive from '@radix-ui/react-label'
import * as PopoverPrimitive from '@radix-ui/react-popover'
import * as SwitchPrimitive from '@radix-ui/react-switch'
import * as TabsPrimitive from '@radix-ui/react-tabs'
import * as TooltipPrimitive from '@radix-ui/react-tooltip'
import { cn } from '@/lib/utils'

import { AppScrollArea } from './scroll-area'

export {
  ConfirmDialog,
  Dialog,
  DialogClose,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
  type DialogContentProps,
} from './dialog'
export { AppSelect, type AppSelectProps, type SelectLayout, type SelectOption } from './select'
export { AppScrollArea, type AppScrollAreaProps } from './scroll-area'
export { AppHoverPopover, type AppHoverPopoverProps } from './hover-popover'

/* ── Label ──────────────────────────────────────────────────────────────── */
export const Label = React.forwardRef<
  React.ComponentRef<typeof LabelPrimitive.Root>,
  React.ComponentPropsWithoutRef<typeof LabelPrimitive.Root>
>(({ className, ...props }, ref) => (
  <LabelPrimitive.Root
    ref={ref}
    className={cn('text-xs font-medium text-[var(--app-fg-muted)] leading-none', className)}
    {...props}
  />
))
Label.displayName = 'Label'

/* ── Input ──────────────────────────────────────────────────────────────── */
export const Input = React.forwardRef<HTMLInputElement, React.InputHTMLAttributes<HTMLInputElement>>(
  ({ className, ...props }, ref) => (
    <input
      ref={ref}
      className={cn(
        'flex h-9 w-full rounded-lg border border-[var(--app-border-control)] bg-[var(--app-surface)] px-3 py-1.5 text-sm text-[var(--app-fg)] placeholder:text-[var(--app-fg-faint)] shadow-2xs transition-colors focus-visible:outline-none focus-visible:border-[var(--app-primary)] focus-visible:ring-2 focus-visible:ring-[var(--app-ring)] disabled:opacity-50',
        className,
      )}
      {...props}
    />
  ),
)
Input.displayName = 'Input'

/* ── Switch ─────────────────────────────────────────────────────────────── */
export const Switch = React.forwardRef<
  React.ComponentRef<typeof SwitchPrimitive.Root>,
  React.ComponentPropsWithoutRef<typeof SwitchPrimitive.Root>
>(({ className, ...props }, ref) => (
  <SwitchPrimitive.Root
    ref={ref}
    className={cn(
      'peer inline-flex h-6 w-11 shrink-0 cursor-pointer items-center rounded-full border border-transparent bg-[var(--app-border-strong)] transition-colors duration-[var(--app-motion-ui)] ease-[var(--app-motion-easing)] data-[state=checked]:bg-[var(--app-primary)] focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--app-ring)] disabled:opacity-50',
      className,
    )}
    {...props}
  >
    <SwitchPrimitive.Thumb className="pointer-events-none block h-5 w-5 rounded-full bg-[var(--app-switch-thumb)] shadow-sm transition-transform duration-[var(--app-motion-ui)] ease-[var(--app-motion-easing)] data-[state=checked]:translate-x-5 data-[state=unchecked]:translate-x-0.5" />
  </SwitchPrimitive.Root>
))
Switch.displayName = 'Switch'

/* ── Tabs ───────────────────────────────────────────────────────────────── */
export const Tabs = TabsPrimitive.Root

export function TabsList({ className, ...props }: React.ComponentPropsWithoutRef<typeof TabsPrimitive.List>) {
  return (
    <AppScrollArea
      orientation="horizontal"
      hideScrollbar
      className="max-w-full w-full sm:w-auto sm:inline-block app-edge-fade-x rounded-xl"
    >
      <TabsPrimitive.List
        className={cn(
          'inline-flex flex-nowrap items-center gap-1 min-w-full sm:min-w-0 rounded-xl border border-[var(--app-border)] bg-[var(--app-surface-muted)] p-1',
          className,
        )}
        {...props}
      />
    </AppScrollArea>
  )
}

export function TabsTrigger({ className, ...props }: React.ComponentPropsWithoutRef<typeof TabsPrimitive.Trigger>) {
  return (
    <TabsPrimitive.Trigger
      className={cn(
        'flex-1 sm:flex-none shrink-0 whitespace-nowrap inline-flex items-center justify-center gap-1.5 sm:gap-2 rounded-lg px-2.5 sm:px-3.5 py-2 text-xs sm:text-sm font-medium text-[var(--app-fg-muted)] transition-all duration-[var(--app-motion-ui)] ease-[var(--app-motion-easing)] cursor-pointer hover:text-[var(--app-fg)] data-[state=active]:bg-[var(--app-surface)] data-[state=active]:text-[var(--app-primary-text)] data-[state=active]:shadow-xs',
        className,
      )}
      {...props}
    />
  )
}

export const TabsContent = React.forwardRef<
  React.ComponentRef<typeof TabsPrimitive.Content>,
  React.ComponentPropsWithoutRef<typeof TabsPrimitive.Content>
>(({ className, ...props }, ref) => (
  <TabsPrimitive.Content ref={ref} className={cn('app-tab-panel', className)} {...props} />
))
TabsContent.displayName = 'TabsContent'

/* ── Popover ────────────────────────────────────────────────────────────── */
export const Popover = PopoverPrimitive.Root
export const PopoverTrigger = PopoverPrimitive.Trigger

export function PopoverContent({
  className,
  align = 'end',
  sideOffset = 8,
  ...props
}: React.ComponentPropsWithoutRef<typeof PopoverPrimitive.Content>) {
  return (
    <PopoverPrimitive.Portal>
      <PopoverPrimitive.Content
        align={align}
        sideOffset={sideOffset}
        className={cn(
          'z-50 w-72 rounded-xl border border-[var(--app-border)] bg-[var(--app-surface-raised)] p-4 text-[var(--app-fg)] shadow-[var(--app-shadow-floating)] focus:outline-none app-popover-motion',
          className,
        )}
        {...props}
      />
    </PopoverPrimitive.Portal>
  )
}

/* ── Tooltip ────────────────────────────────────────────────────────────── */
export const TooltipProvider = TooltipPrimitive.Provider

export function Tooltip({
  content,
  children,
  side = 'right',
  disabled = false,
}: {
  content: React.ReactNode
  children: React.ReactNode
  side?: 'top' | 'right' | 'bottom' | 'left'
  disabled?: boolean
}) {
  if (disabled) return <>{children}</>
  return (
    <TooltipPrimitive.Root delayDuration={200}>
      <TooltipPrimitive.Trigger asChild>{children}</TooltipPrimitive.Trigger>
      <TooltipPrimitive.Portal>
        <TooltipPrimitive.Content
          side={side}
          sideOffset={8}
          className="z-50 rounded-lg border border-[var(--app-border)] bg-[var(--app-surface-raised)] px-2.5 py-1.5 text-xs font-medium text-[var(--app-fg)] shadow-[var(--app-shadow-floating)] app-popover-motion"
        >
          {content}
        </TooltipPrimitive.Content>
      </TooltipPrimitive.Portal>
    </TooltipPrimitive.Root>
  )
}

/* ── PageHeader, EmptyState, Skeleton ───────────────────────────────────── */
export function PageHeader({
  title,
  description,
  actions,
}: {
  title: string
  description?: string
  actions?: React.ReactNode
}) {
  return (
    <div className="grid grid-cols-1 sm:grid-cols-[minmax(0,1fr)_auto] items-end gap-3 sm:gap-4 pb-1 min-w-0">
      <div className="min-w-0 space-y-1">
        <h1 className="text-xl sm:text-2xl font-semibold tracking-tight text-[var(--app-fg)] leading-tight break-words">
          {title}
        </h1>
        {description && (
          <p className="text-xs sm:text-sm text-[var(--app-fg-muted)] max-w-3xl leading-relaxed">{description}</p>
        )}
      </div>
      {actions && <div className="flex flex-wrap items-center gap-2 min-w-0 max-w-full sm:justify-end">{actions}</div>}
    </div>
  )
}

export function EmptyState({
  icon: Icon,
  title,
  description,
  action,
}: {
  icon: React.ComponentType<{ className?: string }>
  title: string
  description?: string
  action?: React.ReactNode
}) {
  return (
    <div className="flex flex-col items-center justify-center text-center py-10 px-6 rounded-xl border border-dashed border-[var(--app-border-strong)] bg-[var(--app-surface-muted)]/45">
      <span className="inline-flex h-11 w-11 items-center justify-center rounded-xl bg-[var(--app-surface)] border border-[var(--app-border)] text-[var(--app-fg-muted)] shadow-xs mb-3">
        <Icon className="h-5 w-5" />
      </span>
      <p className="text-sm font-medium text-[var(--app-fg)]">{title}</p>
      {description && <p className="text-xs text-[var(--app-fg-muted)] mt-1 max-w-md">{description}</p>}
      {action && <div className="mt-4">{action}</div>}
    </div>
  )
}

export function Skeleton({ className }: { className?: string }) {
  return (
    <div data-slot="skeleton" className={cn('animate-pulse rounded-lg bg-[var(--app-surface-muted)]', className)} />
  )
}
