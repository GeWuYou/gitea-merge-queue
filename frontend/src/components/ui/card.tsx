import * as React from 'react'
import { cn } from '@/lib/utils'

export function Card({ className, ...props }: React.HTMLAttributes<HTMLDivElement>) {
  return <div className={cn('app-surface-card min-w-0 text-[var(--app-fg)]', className)} {...props} />
}

export function CardHeader({ className, ...props }: React.HTMLAttributes<HTMLDivElement>) {
  return (
    <div
      className={cn(
        'flex flex-wrap items-center justify-between gap-3 px-5 py-4 border-b border-[var(--app-border)]',
        className,
      )}
      {...props}
    />
  )
}

export function CardTitle({ className, ...props }: React.HTMLAttributes<HTMLHeadingElement>) {
  return <h3 className={cn('text-base font-semibold tracking-tight text-[var(--app-fg)]', className)} {...props} />
}

export function CardContent({ className, ...props }: React.HTMLAttributes<HTMLDivElement>) {
  return <div className={cn('p-5', className)} {...props} />
}

interface DomainCardProps {
  title: string
  description?: string
  icon?: React.ComponentType<{ className?: string }>
  actions?: React.ReactNode
  children: React.ReactNode
  className?: string
  contentClassName?: string
}

/**
 * DomainCard mirrors Aruhaia's AdminDomainCard: rounded elevated surface,
 * soft-tinted icon medallion, clear heading hierarchy, and optional header actions.
 */
export function DomainCard({
  title,
  description,
  icon: Icon,
  actions,
  children,
  className,
  contentClassName,
}: DomainCardProps) {
  return (
    <Card className={cn('overflow-hidden', className)}>
      <div className="flex flex-col sm:flex-row sm:flex-wrap sm:items-start sm:justify-between gap-2.5 sm:gap-3 px-4 pt-4 pb-3 sm:px-5 sm:pt-5 sm:pb-4">
        <div className="flex items-start gap-2.5 sm:gap-3 min-w-0 flex-1">
          {Icon && (
            <span
              className="inline-flex h-8 w-8 sm:h-9 sm:w-9 shrink-0 items-center justify-center rounded-lg bg-[var(--app-primary-soft)] text-[var(--app-primary-text)] border border-[var(--app-primary-border)]"
              aria-hidden="true"
            >
              <Icon className="h-4 w-4" />
            </span>
          )}
          <div className="min-w-0">
            <h2 className="text-[15px] sm:text-base font-semibold tracking-tight text-[var(--app-fg)] leading-snug break-words">
              {title}
            </h2>
            {description && (
              <p className="text-xs text-[var(--app-fg-muted)] mt-0.5 leading-relaxed">{description}</p>
            )}
          </div>
        </div>
        {actions && <div className="flex flex-wrap items-center gap-2 min-w-0 max-w-full sm:shrink-0">{actions}</div>}
      </div>
      <div className={cn('px-4 pb-4 sm:px-5 sm:pb-5', contentClassName)}>{children}</div>
    </Card>
  )
}
