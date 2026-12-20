import * as React from 'react'
import { Slot } from '@radix-ui/react-slot'
import { cva, type VariantProps } from 'class-variance-authority'
import { cn } from '@/lib/utils'

const buttonVariants = cva(
  'inline-flex items-center justify-center gap-2 whitespace-nowrap rounded-lg font-medium transition-all duration-[var(--app-motion-fast)] ease-[var(--app-motion-easing)] focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--app-ring)] disabled:pointer-events-none disabled:opacity-50 active:scale-[var(--app-motion-press-scale)] cursor-pointer select-none',
  {
    variants: {
      variant: {
        default:
          'bg-[var(--app-primary)] text-[var(--app-on-primary)] hover:bg-[var(--app-primary-hover)] shadow-xs',
        secondary:
          'bg-[var(--app-surface-muted)] text-[var(--app-fg)] border border-[var(--app-border)] hover:bg-[var(--app-surface-hover)] hover:border-[var(--app-border-strong)]',
        outline:
          'border border-[var(--app-border)] bg-[var(--app-surface)] text-[var(--app-fg)] hover:bg-[var(--app-surface-hover)] hover:border-[var(--app-border-strong)] shadow-2xs',
        ghost:
          'text-[var(--app-fg-muted)] hover:text-[var(--app-fg)] hover:bg-[var(--app-surface-muted)]',
        danger:
          'bg-[var(--app-danger-soft)] text-[var(--app-danger)] border border-[var(--app-danger-border)] hover:brightness-95 dark:hover:brightness-110',
        dangerSolid:
          'bg-[var(--app-danger)] text-[var(--app-on-danger)] hover:opacity-90 shadow-xs',
      },
      size: {
        default: 'h-9 px-3.5 text-sm',
        sm: 'h-8 px-3 text-xs',
        lg: 'h-10 px-5 text-sm',
        icon: 'h-9 w-9',
        iconSm: 'h-8 w-8',
      },
    },
    defaultVariants: {
      variant: 'default',
      size: 'default',
    },
  },
)

export interface ButtonProps
  extends React.ButtonHTMLAttributes<HTMLButtonElement>,
    VariantProps<typeof buttonVariants> {
  asChild?: boolean
}

export const Button = React.forwardRef<HTMLButtonElement, ButtonProps>(
  ({ className, variant, size, asChild = false, ...props }, ref) => {
    const Comp = asChild ? Slot : 'button'
    return <Comp className={cn(buttonVariants({ variant, size, className }))} ref={ref} {...props} />
  },
)
Button.displayName = 'Button'
