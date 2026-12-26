import * as React from 'react'
import { cva, type VariantProps } from 'class-variance-authority'
import { cn } from '@/lib/utils'

const badgeVariants = cva(
  'inline-flex max-w-full items-center gap-1.5 rounded-full border px-2.5 py-0.5 text-xs font-medium leading-tight tabular-nums whitespace-nowrap',
  {
    variants: {
      variant: {
        neutral: 'border-[var(--app-border)] bg-[var(--app-surface-muted)] text-[var(--app-fg-muted)]',
        primary: 'border-[var(--app-primary-border)] bg-[var(--app-primary-soft)] text-[var(--app-primary-text)]',
        info: 'border-[var(--app-info-border)] bg-[var(--app-info-soft)] text-[var(--app-info)]',
        success: 'border-[var(--app-success-border)] bg-[var(--app-success-soft)] text-[var(--app-success)]',
        warning: 'border-[var(--app-warning-border)] bg-[var(--app-warning-soft)] text-[var(--app-warning)]',
        danger: 'border-[var(--app-danger-border)] bg-[var(--app-danger-soft)] text-[var(--app-danger)]',
      },
    },
    defaultVariants: {
      variant: 'neutral',
    },
  },
)

export interface BadgeProps extends React.HTMLAttributes<HTMLSpanElement>, VariantProps<typeof badgeVariants> {
  dot?: boolean
  pulse?: boolean
}

export function Badge({ className, variant, dot, pulse, children, ...props }: BadgeProps) {
  return (
    <span className={cn(badgeVariants({ variant }), className)} {...props}>
      {dot && (
        <span className="relative flex h-2 w-2 shrink-0" aria-hidden="true">
          {pulse && (
            <span className="animate-ping absolute inline-flex h-full w-full rounded-full bg-current opacity-60" />
          )}
          <span className="relative inline-flex rounded-full h-2 w-2 bg-current" />
        </span>
      )}
      {children}
    </span>
  )
}
