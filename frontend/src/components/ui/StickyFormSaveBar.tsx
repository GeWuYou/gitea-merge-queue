import type { ReactElement, ReactNode } from 'react'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { cn } from '@/lib/utils'
import { getMessages } from '@/locales'
import { useUIStore } from '@/stores/uiStore'

export interface StickyFormSaveBarProps {
  visible: boolean
  versionLabel?: string
  statusLabel?: string
  statusTone?: 'warning' | 'info' | 'danger'
  saveLabel: string
  resetLabel?: string
  saving?: boolean
  saveDisabled?: boolean
  resetDisabled?: boolean
  onSave: () => void
  onReset?: () => void
  extra?: ReactNode
  className?: string
}

export function StickyFormSaveBar({
  visible,
  versionLabel,
  statusLabel,
  statusTone = 'warning',
  saveLabel,
  resetLabel,
  saving = false,
  saveDisabled = false,
  resetDisabled = false,
  onSave,
  onReset,
  extra,
  className,
}: StickyFormSaveBarProps): ReactElement | null {
  const locale = useUIStore((s) => s.locale)
  const regionLabel = getMessages(locale).status.unsavedBarLabel

  if (!visible) return null

  return (
    <div
      role="region"
      aria-label={regionLabel}
      className={cn(
        'sticky bottom-0 z-20 -mx-3 sm:-mx-6 lg:-mx-8 -mb-4 sm:-mb-6 mt-4 border-t border-[var(--app-border)] bg-[var(--app-header-bg)] backdrop-blur-md px-3 sm:px-6 lg:px-8 py-3 pb-[max(0.75rem,env(safe-area-inset-bottom))] shadow-[var(--app-shadow-header)]',
        className,
      )}
    >
      <div className="flex flex-wrap items-center justify-between gap-2.5 sm:gap-3">
        <div aria-live="polite" className="flex flex-wrap items-center gap-2 min-w-0">
          {versionLabel && (
            <Badge variant="neutral" className="font-mono">
              {versionLabel}
            </Badge>
          )}
          {statusLabel && (
            <Badge variant={statusTone} dot>
              {statusLabel}
            </Badge>
          )}
          {extra}
        </div>
        <div className="flex items-center gap-2 ml-auto shrink-0">
          {onReset && resetLabel && (
            <Button type="button" variant="outline" size="sm" disabled={saving || resetDisabled} onClick={onReset}>
              {resetLabel}
            </Button>
          )}
          <Button type="button" size="sm" disabled={saving || saveDisabled} onClick={onSave}>
            {saveLabel}
          </Button>
        </div>
      </div>
    </div>
  )
}
