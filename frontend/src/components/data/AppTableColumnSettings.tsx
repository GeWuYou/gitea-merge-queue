import { ArrowDown, ArrowUp, RotateCcw, SlidersHorizontal } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { AppCheckbox } from '@/components/ui/checkbox'
import {
  AppScrollArea,
  Popover,
  PopoverContent,
  PopoverTrigger,
  Tooltip,
  TooltipProvider,
} from '@/components/ui/controls'
import { cn } from '@/lib/utils'
import { getMessages } from '@/locales'
import { useUIStore } from '@/stores/uiStore'
import type { TableColumnSettingsController } from './useTableColumnSettings'

export interface AppTableColumnSettingsProps<T> {
  controller: TableColumnSettingsController<T>
  align?: 'start' | 'center' | 'end'
  hideBelow?: 'md' | 'lg'
}

export function AppTableColumnSettings<T>({ controller, align = 'end', hideBelow }: AppTableColumnSettingsProps<T>) {
  const locale = useUIStore((s) => s.locale)
  const t = getMessages(locale).dataTable

  return (
    <TooltipProvider>
      <Popover>
        <Tooltip content={t.columnsButton} side="bottom">
          <PopoverTrigger asChild>
            <Button
              type="button"
              variant="outline"
              size="sm"
              aria-label={t.columnsButton}
              className={cn(
                'relative shrink-0',
                hideBelow === 'lg' && 'hidden lg:inline-flex',
                hideBelow === 'md' && 'hidden md:inline-flex',
              )}
            >
              <SlidersHorizontal className="h-3.5 w-3.5" />
              <span className="hidden sm:inline">{t.columnsButton}</span>
              {controller.changed && (
                <span className="h-1.5 w-1.5 rounded-full bg-[var(--app-primary)] shrink-0" aria-hidden="true" />
              )}
            </Button>
          </PopoverTrigger>
        </Tooltip>
        <PopoverContent
          align={align}
          className="w-[var(--app-table-column-popover-w)] max-w-[calc(100vw-2rem)] p-3.5 space-y-3"
        >
          <div className="flex items-center justify-between gap-2">
            <div className="min-w-0">
              <div className="text-xs font-semibold text-[var(--app-fg)]">{t.columnsTitle}</div>
              <p className="text-[11px] text-[var(--app-fg-muted)] mt-0.5 leading-snug">{t.columnsHint}</p>
            </div>
            {controller.changed && (
              <Button
                type="button"
                variant="ghost"
                size="sm"
                className="h-7 px-2 text-xs shrink-0"
                onClick={controller.reset}
              >
                <RotateCcw className="h-3 w-3" />
                <span>{t.columnsReset}</span>
              </Button>
            )}
          </div>

          <AppScrollArea viewportClassName="max-h-[var(--app-table-column-popover-max-h)]">
            <ul className="space-y-1 m-0 p-0 list-none pr-1">
              {controller.settingsItems.map((item) => (
                <li
                  key={item.key}
                  className="flex items-center justify-between gap-2 rounded-lg px-2 py-1.5 hover:bg-[var(--app-surface-hover)] transition-colors"
                >
                  <label className="flex items-center gap-2 min-w-0 flex-1 cursor-pointer select-none">
                    <AppCheckbox
                      checked={item.visible}
                      disabled={item.pinned}
                      ariaLabel={item.label}
                      onCheckedChange={(checked) => controller.setVisible(item.key, checked)}
                    />
                    <span className="text-xs text-[var(--app-fg)] truncate">{item.label}</span>
                    {item.pinned && (
                      <span className="text-[10px] text-[var(--app-fg-faint)] shrink-0">{t.columnsPinned}</span>
                    )}
                  </label>

                  {!item.pinned && (
                    <div className="inline-flex items-center gap-0.5 shrink-0">
                      <Button
                        type="button"
                        variant="ghost"
                        size="iconSm"
                        className="h-8 w-8"
                        disabled={!item.canMoveUp}
                        aria-label={t.columnsMoveUp.replace('{column}', item.label)}
                        onClick={() => controller.move(item.key, -1)}
                      >
                        <ArrowUp className="h-3.5 w-3.5" />
                      </Button>
                      <Button
                        type="button"
                        variant="ghost"
                        size="iconSm"
                        className="h-8 w-8"
                        disabled={!item.canMoveDown}
                        aria-label={t.columnsMoveDown.replace('{column}', item.label)}
                        onClick={() => controller.move(item.key, 1)}
                      >
                        <ArrowDown className="h-3.5 w-3.5" />
                      </Button>
                    </div>
                  )}
                </li>
              ))}
            </ul>
          </AppScrollArea>
        </PopoverContent>
      </Popover>
    </TooltipProvider>
  )
}
