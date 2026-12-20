import * as React from 'react'
import { Check } from 'lucide-react'
import { cn } from '@/lib/utils'

export interface AppCheckboxProps {
  id?: string
  checked: boolean
  onCheckedChange: (checked: boolean) => void
  disabled?: boolean
  ariaLabel?: string
  ariaLabelledBy?: string
  className?: string
  'data-testid'?: string
}

export const AppCheckbox = React.forwardRef<HTMLButtonElement, AppCheckboxProps>(
  (
    { id, checked, onCheckedChange, disabled = false, ariaLabel, ariaLabelledBy, className, 'data-testid': testId },
    ref,
  ) => {
    return (
      <button
        ref={ref}
        id={id}
        data-testid={testId}
        type="button"
        role="checkbox"
        aria-checked={checked}
        aria-label={ariaLabel}
        aria-labelledby={ariaLabelledBy}
        disabled={disabled}
        onClick={() => {
          if (!disabled) onCheckedChange(!checked)
        }}
        className={cn(
          'inline-flex h-4 w-4 shrink-0 items-center justify-center rounded border transition-colors duration-[var(--app-motion-fast)] ease-[var(--app-motion-easing)] cursor-pointer focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--app-ring)] disabled:cursor-not-allowed disabled:opacity-50',
          checked
            ? 'border-[var(--app-primary)] bg-[var(--app-primary)] text-[var(--app-on-primary)]'
            : 'border-[var(--app-border-control)] bg-[var(--app-surface)] text-transparent hover:border-[var(--app-primary)]',
          className,
        )}
      >
        <Check
          className={cn(
            'h-3 w-3 stroke-[2.75] transition-all duration-[var(--app-motion-ui)] ease-[var(--app-motion-easing)]',
            checked ? 'scale-100 opacity-100' : 'scale-50 opacity-0',
          )}
          aria-hidden="true"
        />
      </button>
    )
  },
)
AppCheckbox.displayName = 'AppCheckbox'
