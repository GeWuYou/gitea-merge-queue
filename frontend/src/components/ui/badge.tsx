import * as React from 'react'
import { cva, type VariantProps } from 'class-variance-authority'
import { cn } from '@/lib/utils'

const badgeVariants = cva(
  'inline-flex items-center gap-1 rounded-full border px-2 py-0.5 text-[11px] font-medium leading-tight tabular-nums',
  {
    variants: {
      variant: {
        neutral: 'border-[var(--border)] bg-[var(--bg-subtle)] text-[var(--fg-muted)]',
        info: 'border-[var(--accent)]/35 bg-[var(--accent)]/12 text-[var(--accent)]',
        success: 'border-[var(--success)]/35 bg-[var(--success)]/12 text-[var(--success)]',
        warning: 'border-[var(--warning)]/35 bg-[var(--warning)]/12 text-[var(--warning)]',
        danger: 'border-[var(--danger)]/35 bg-[var(--danger)]/12 text-[var(--danger)]',
      },
    },
    defaultVariants: {
      variant: 'neutral',
    },
  },
)

export interface BadgeProps
  extends React.HTMLAttributes<HTMLSpanElement>,
    VariantProps<typeof badgeVariants> {}

export function Badge({ className, variant, ...props }: BadgeProps) {
  return <span className={cn(badgeVariants({ variant }), className)} {...props} />
}
