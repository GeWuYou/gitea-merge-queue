import * as SelectPrimitive from '@radix-ui/react-select'
import { Check, ChevronDown } from 'lucide-react'
import { cn } from '@/lib/utils'

export interface SelectOption {
  value: string
  label: string
}

export type SelectLayout = 'compact' | 'field' | 'inline'

export interface AppSelectProps {
  value: string
  onValueChange: (value: string) => void
  options: readonly SelectOption[]
  layout: SelectLayout
  placeholder?: string
  className?: string
  disabled?: boolean
  ariaLabel?: string
}

const LAYOUT_WIDTH_CLASS: Record<SelectLayout, string> = {
  compact: 'w-full sm:w-[var(--app-select-compact-w)] max-w-full',
  field: 'w-full max-w-[var(--app-select-field-max-w)]',
  inline: 'w-[var(--app-select-inline-w)] max-w-full',
}

const EMPTY_SENTINEL = '__mq_empty__'

export function AppSelect({
  value,
  onValueChange,
  options,
  layout,
  placeholder,
  className,
  disabled,
  ariaLabel,
}: AppSelectProps) {
  const internalVal = value === '' ? EMPTY_SENTINEL : value
  return (
    <SelectPrimitive.Root
      value={internalVal}
      onValueChange={(v) => onValueChange(v === EMPTY_SENTINEL ? '' : v)}
      disabled={disabled}
    >
      <SelectPrimitive.Trigger
        aria-label={ariaLabel}
        data-select-layout={layout}
        className={cn(
          'group flex h-9 min-w-0 items-center justify-between gap-2 rounded-lg border border-[var(--app-border-control)] bg-[var(--app-surface)] px-3 py-1.5 text-left text-sm text-[var(--app-fg)] shadow-2xs transition-colors focus-visible:outline-none focus-visible:border-[var(--app-primary)] focus-visible:ring-2 focus-visible:ring-[var(--app-ring)] disabled:opacity-50 cursor-pointer [&>span]:truncate [&>span]:text-left [&>span]:min-w-0',
          LAYOUT_WIDTH_CLASS[layout],
          className,
        )}
      >
        <SelectPrimitive.Value placeholder={placeholder} />
        <SelectPrimitive.Icon asChild>
          <ChevronDown className="h-4 w-4 text-[var(--app-fg-muted)] shrink-0 transition-transform duration-[var(--app-motion-ui)] ease-[var(--app-motion-easing)] group-data-[state=open]:rotate-180" />
        </SelectPrimitive.Icon>
      </SelectPrimitive.Trigger>
      <SelectPrimitive.Portal>
        <SelectPrimitive.Content
          position="popper"
          sideOffset={6}
          className="z-50 max-h-72 min-w-[var(--radix-select-trigger-width)] max-w-[min(28rem,calc(100vw-2rem))] overflow-hidden rounded-xl border border-[var(--app-border)] bg-[var(--app-surface-raised)] text-[var(--app-fg)] shadow-[var(--app-shadow-floating)] p-1 app-popover-motion"
        >
          <SelectPrimitive.Viewport className="p-0.5">
            {options.map((opt) => {
              const itemVal = opt.value === '' ? EMPTY_SENTINEL : opt.value
              return (
                <SelectPrimitive.Item
                  key={itemVal}
                  value={itemVal}
                  className="relative flex w-full cursor-pointer select-none items-center rounded-lg py-2 pl-8 pr-3 text-sm text-[var(--app-fg)] outline-none data-[highlighted]:bg-[var(--app-primary-soft)] data-[highlighted]:text-[var(--app-primary-text)] data-[state=checked]:font-medium"
                >
                  <span className="absolute left-2.5 flex h-4 w-4 items-center justify-center">
                    <SelectPrimitive.ItemIndicator>
                      <Check className="h-3.5 w-3.5 text-[var(--app-primary)]" />
                    </SelectPrimitive.ItemIndicator>
                  </span>
                  <SelectPrimitive.ItemText>{opt.label}</SelectPrimitive.ItemText>
                </SelectPrimitive.Item>
              )
            })}
          </SelectPrimitive.Viewport>
        </SelectPrimitive.Content>
      </SelectPrimitive.Portal>
    </SelectPrimitive.Root>
  )
}
