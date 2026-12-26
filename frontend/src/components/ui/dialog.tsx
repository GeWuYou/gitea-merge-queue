import * as React from 'react'
import * as DialogPrimitive from '@radix-ui/react-dialog'
import { X } from 'lucide-react'
import { Button } from './button'
import { AppScrollArea } from './scroll-area'
import { cn } from '@/lib/utils'
import { getMessages } from '@/locales'
import { useUIStore } from '@/stores/uiStore'

export const Dialog = DialogPrimitive.Root
export const DialogTrigger = DialogPrimitive.Trigger
export const DialogClose = DialogPrimitive.Close

export interface DialogContentProps extends React.ComponentPropsWithoutRef<typeof DialogPrimitive.Content> {
  showClose?: boolean
  motion?: 'dialog' | 'drawer-left'
  mobileSheet?: boolean
  scrollable?: boolean
  showSheetHandle?: boolean
}

export function DialogContent({
  className,
  children,
  showClose = true,
  motion = 'dialog',
  mobileSheet = true,
  scrollable = true,
  showSheetHandle = false,
  ...props
}: DialogContentProps) {
  const locale = useUIStore((s) => s.locale)
  const closeLabel = getMessages(locale).status.close

  const isDrawer = motion === 'drawer-left'
  const wrapScroll = scrollable && !isDrawer

  return (
    <DialogPrimitive.Portal>
      <DialogPrimitive.Overlay className="fixed inset-0 z-50 bg-[var(--app-scrim)] backdrop-blur-xs app-overlay-backdrop" />
      <DialogPrimitive.Content
        className={cn(
          'fixed z-50 flex flex-col overflow-hidden border border-[var(--app-border)] bg-[var(--app-surface-raised)] text-[var(--app-fg)] shadow-[var(--app-shadow-floating)] focus:outline-none',
          isDrawer
            ? 'left-0 top-0 bottom-0 max-h-none rounded-none rounded-r-2xl border-l-0 border-y-0 app-drawer-motion-left'
            : mobileSheet
              ? 'inset-x-0 bottom-0 top-auto translate-x-0 translate-y-0 w-full max-w-none rounded-t-2xl rounded-b-none border-x-0 border-b-0 max-h-[90dvh] pb-[env(safe-area-inset-bottom)] sm:inset-x-auto sm:bottom-auto sm:left-1/2 sm:top-1/2 sm:-translate-x-1/2 sm:-translate-y-1/2 sm:w-[min(92vw,34rem)] sm:max-h-[88dvh] sm:rounded-2xl sm:border sm:pb-0 app-sheet-motion'
              : 'left-1/2 top-1/2 w-[min(92vw,34rem)] max-h-[88dvh] -translate-x-1/2 -translate-y-1/2 rounded-2xl app-dialog-motion',
          className,
        )}
        {...props}
      >
        {showSheetHandle && mobileSheet && !isDrawer && (
          <div
            aria-hidden="true"
            className="mx-auto mt-2.5 mb-1 h-1 w-9 rounded-full bg-[var(--app-border-strong)] sm:hidden shrink-0"
          />
        )}
        {wrapScroll ? (
          <AppScrollArea className="flex-1 min-h-0" viewportClassName="p-4 sm:p-6">
            {children}
          </AppScrollArea>
        ) : (
          children
        )}
        {showClose && (
          <DialogPrimitive.Close
            aria-label={closeLabel}
            className="absolute right-3 top-3 inline-flex h-10 w-10 items-center justify-center rounded-lg text-[var(--app-fg-muted)] hover:bg-[var(--app-surface-muted)] hover:text-[var(--app-fg)] cursor-pointer transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--app-ring)]"
          >
            <X className="h-4 w-4" />
          </DialogPrimitive.Close>
        )}
      </DialogPrimitive.Content>
    </DialogPrimitive.Portal>
  )
}

export function DialogHeader({ className, ...props }: React.HTMLAttributes<HTMLDivElement>) {
  return <div className={cn('space-y-1.5 pr-10', className)} {...props} />
}

export function DialogTitle({ className, ...props }: React.ComponentPropsWithoutRef<typeof DialogPrimitive.Title>) {
  return (
    <DialogPrimitive.Title
      className={cn('text-lg font-semibold tracking-tight text-[var(--app-fg)]', className)}
      {...props}
    />
  )
}

export function DialogDescription({
  className,
  ...props
}: React.ComponentPropsWithoutRef<typeof DialogPrimitive.Description>) {
  return (
    <DialogPrimitive.Description
      className={cn('text-sm text-[var(--app-fg-muted)] leading-relaxed', className)}
      {...props}
    />
  )
}

export function DialogFooter({ className, ...props }: React.HTMLAttributes<HTMLDivElement>) {
  return <div className={cn('mt-5 flex flex-wrap items-center justify-end gap-2.5', className)} {...props} />
}

interface ConfirmDialogProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  title: string
  description: string
  confirmLabel: string
  cancelLabel: string
  danger?: boolean
  loading?: boolean
  onConfirm: () => void
}

export function ConfirmDialog({
  open,
  onOpenChange,
  title,
  description,
  confirmLabel,
  cancelLabel,
  danger,
  loading,
  onConfirm,
}: ConfirmDialogProps) {
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent mobileSheet={false} className="w-[min(92vw,28rem)]">
        <DialogHeader>
          <DialogTitle>{title}</DialogTitle>
          <DialogDescription>{description}</DialogDescription>
        </DialogHeader>
        <DialogFooter>
          <Button variant="outline" onClick={() => onOpenChange(false)} disabled={loading}>
            {cancelLabel}
          </Button>
          <Button variant={danger ? 'dangerSolid' : 'default'} onClick={onConfirm} disabled={loading}>
            {confirmLabel}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
