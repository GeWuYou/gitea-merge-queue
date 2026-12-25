import { Check, Moon, Palette, Sun } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Popover, PopoverContent, PopoverTrigger, Switch, Tooltip } from '@/components/ui/controls'
import { cn } from '@/lib/utils'
import { getMessages } from '@/locales'
import { useUIStore, type AccentPreset } from '@/stores/uiStore'

export const ACCENT_SWATCHES: readonly { id: AccentPreset; swatchToken: string }[] = [
  { id: 'cobalt', swatchToken: 'var(--app-swatch-cobalt)' },
  { id: 'sakura', swatchToken: 'var(--app-swatch-sakura)' },
  { id: 'astral', swatchToken: 'var(--app-swatch-astral)' },
  { id: 'emerald', swatchToken: 'var(--app-swatch-emerald)' },
]

export interface AppearanceMenuProps {
  triggerClassName?: string
  align?: 'start' | 'center' | 'end'
  showWorkspaceOptions?: boolean
}

export function AppearanceMenu({ triggerClassName, align = 'end', showWorkspaceOptions = false }: AppearanceMenuProps) {
  const { theme, setTheme, accent, setAccent, locale, pageTabsEnabled, setPageTabsEnabled } = useUIStore()
  const t = getMessages(locale)

  return (
    <Popover>
      <Tooltip content={t.appearance.title} side="bottom">
        <PopoverTrigger asChild>
          <Button variant="ghost" size="icon" aria-label={t.appearance.title} className={triggerClassName}>
            <Palette className="h-4.5 w-4.5" />
          </Button>
        </PopoverTrigger>
      </Tooltip>
      <PopoverContent align={align} className="space-y-4">
        <div className="text-sm font-semibold text-[var(--app-fg)]">{t.appearance.title}</div>

        <div className="space-y-2">
          <div className="text-xs font-medium text-[var(--app-fg-muted)]">{t.appearance.mode}</div>
          <div className="grid grid-cols-2 gap-2">
            <button
              type="button"
              onClick={() => setTheme('light')}
              aria-pressed={theme === 'light'}
              className={cn(
                'flex items-center justify-center gap-2 rounded-lg border py-2 text-xs font-medium transition-all cursor-pointer',
                theme === 'light'
                  ? 'border-[var(--app-primary)] bg-[var(--app-primary-soft)] text-[var(--app-primary-text)]'
                  : 'border-[var(--app-border)] bg-[var(--app-surface)] text-[var(--app-fg-muted)] hover:text-[var(--app-fg)]',
              )}
            >
              <Sun className="h-3.5 w-3.5" />
              <span>{t.appearance.light}</span>
            </button>
            <button
              type="button"
              onClick={() => setTheme('dark')}
              aria-pressed={theme === 'dark'}
              className={cn(
                'flex items-center justify-center gap-2 rounded-lg border py-2 text-xs font-medium transition-all cursor-pointer',
                theme === 'dark'
                  ? 'border-[var(--app-primary)] bg-[var(--app-primary-soft)] text-[var(--app-primary-text)]'
                  : 'border-[var(--app-border)] bg-[var(--app-surface)] text-[var(--app-fg-muted)] hover:text-[var(--app-fg)]',
              )}
            >
              <Moon className="h-3.5 w-3.5" />
              <span>{t.appearance.dark}</span>
            </button>
          </div>
        </div>

        <div className="space-y-2">
          <div className="text-xs font-medium text-[var(--app-fg-muted)]">{t.appearance.accent}</div>
          <div className="grid grid-cols-2 gap-2">
            {ACCENT_SWATCHES.map((sw) => {
              const active = accent === sw.id
              return (
                <button
                  key={sw.id}
                  type="button"
                  onClick={() => setAccent(sw.id)}
                  aria-pressed={active}
                  className={cn(
                    'flex items-center gap-2 rounded-lg border px-2.5 py-2 text-xs font-medium transition-all cursor-pointer',
                    active
                      ? 'border-[var(--app-primary)] bg-[var(--app-primary-soft)] text-[var(--app-primary-text)]'
                      : 'border-[var(--app-border)] bg-[var(--app-surface)] text-[var(--app-fg-muted)] hover:text-[var(--app-fg)]',
                  )}
                >
                  <span
                    className="h-4 w-4 rounded-full shrink-0 flex items-center justify-center text-[var(--app-on-primary)]"
                    style={{ backgroundColor: sw.swatchToken }}
                  >
                    {active && <Check className="h-2.5 w-2.5" />}
                  </span>
                  <span className="truncate">{t.appearance.presets[sw.id]}</span>
                </button>
              )
            })}
          </div>
        </div>

        {showWorkspaceOptions && (
          <div className="space-y-2.5 pt-3 border-t border-[var(--app-border)]">
            <div className="text-xs font-medium text-[var(--app-fg-muted)]">{t.appearance.workspace}</div>
            <div className="flex items-start justify-between gap-3">
              <label htmlFor="appearance-page-tabs-switch" className="min-w-0 flex-1 space-y-0.5 cursor-pointer">
                <span className="block text-xs font-medium text-[var(--app-fg)] leading-snug">
                  {t.appearance.pageTabs}
                </span>
                <span className="block text-[11px] text-[var(--app-fg-muted)] leading-snug">
                  {t.appearance.pageTabsDesc}
                </span>
                <span className="block text-[10px] text-[var(--app-fg-faint)] leading-snug pt-0.5">
                  {t.appearance.pageTabsDesktopHint}
                </span>
              </label>
              <Switch id="appearance-page-tabs-switch" checked={pageTabsEnabled} onCheckedChange={setPageTabsEnabled} />
            </div>
          </div>
        )}
      </PopoverContent>
    </Popover>
  )
}
