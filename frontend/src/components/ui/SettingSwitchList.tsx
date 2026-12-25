import type { ReactElement, ReactNode } from 'react'
import { Switch } from '@/components/ui/controls'
import { cn } from '@/lib/utils'

export interface SettingSwitchRowItem {
  id: string
  label: string
  description?: string
  checked: boolean
  disabled?: boolean
  onCheckedChange: (checked: boolean) => void
  badge?: ReactNode
  trailing?: ReactNode
  testId?: string
}

export function SettingSwitchList({
  items,
  className,
}: {
  items: SettingSwitchRowItem[]
  className?: string
}): ReactElement {
  return (
    <div
      className={cn(
        'rounded-xl border border-[var(--app-border)] bg-[var(--app-surface)] divide-y divide-[var(--app-border)] overflow-hidden',
        className,
      )}
    >
      {items.map((item) => (
        <div
          key={item.id}
          data-testid={item.testId}
          className="flex items-center justify-between gap-3 sm:gap-4 px-3.5 py-3 sm:px-4 min-h-[44px]"
        >
          <div className={cn('min-w-0 flex-1 space-y-0.5 select-none', item.disabled && 'opacity-65')}>
            <div className="flex flex-wrap items-center gap-2">
              <label
                htmlFor={item.id}
                className={cn(
                  'text-sm font-medium text-[var(--app-fg)] leading-snug',
                  item.disabled ? 'cursor-not-allowed' : 'cursor-pointer',
                )}
              >
                {item.label}
              </label>
              {item.badge}
            </div>
            {item.description && (
              <p id={`${item.id}-desc`} className="text-xs text-[var(--app-fg-muted)] leading-relaxed">
                {item.description}
              </p>
            )}
          </div>
          <div className="flex items-center gap-2 shrink-0">
            {item.trailing}
            <Switch
              id={item.id}
              checked={item.checked}
              disabled={item.disabled}
              aria-describedby={item.description ? `${item.id}-desc` : undefined}
              onCheckedChange={item.onCheckedChange}
            />
          </div>
        </div>
      ))}
    </div>
  )
}
