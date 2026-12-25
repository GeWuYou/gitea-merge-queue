import { Link } from 'react-router-dom'
import { ArrowUpCircle, Check, Moon, Sun } from 'lucide-react'
import { BrandMark } from '@/components/branding/BrandMark'
import { Badge } from '@/components/ui/badge'
import { Dialog, DialogContent, DialogHeader, DialogTitle } from '@/components/ui/controls'
import { cn } from '@/lib/utils'
import { getMessages } from '@/locales'
import { useUIStore } from '@/stores/uiStore'
import { ACCENT_SWATCHES } from './AppearanceMenu'
import { AppShellNav, type ShellNavGroup } from './AppShellSidebar'
import { LOCALE_OPTIONS } from './LocaleMenu'

export interface AppShellMobileDrawerProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  navGroups: readonly ShellNavGroup[]
  pathname: string
  displayVersion: string
  hasUpdate: boolean
  latestTag?: string
  botInitial: string
  botLogin?: string
  dryRun?: boolean
  onOpenUpdateModal: () => void
}

export function AppShellMobileDrawer({
  open,
  onOpenChange,
  navGroups,
  pathname,
  displayVersion,
  hasUpdate,
  latestTag,
  botInitial,
  botLogin,
  dryRun,
  onOpenUpdateModal,
}: AppShellMobileDrawerProps) {
  const { locale, setLocale, theme, setTheme, accent, setAccent } = useUIStore()
  const t = getMessages(locale)

  function handleClose() {
    onOpenChange(false)
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent motion="drawer-left" className="w-[min(80vw,var(--app-drawer-w))] p-0 flex flex-col gap-0">
        {/* Zone 1: Brand + Compact Version/Update Trigger */}
        <div className="px-4 py-3.5 border-b border-[var(--app-border)] shrink-0">
          <DialogHeader className="space-y-0 pr-10">
            <DialogTitle className="text-base">
              <Link to="/" onClick={handleClose} className="inline-flex items-center gap-2.5 min-w-0 hover:opacity-90">
                <BrandMark className="h-8 w-8 rounded-lg shadow-2xs shrink-0" />
                <span className="truncate">{t.brand}</span>
              </Link>
            </DialogTitle>
          </DialogHeader>
          <button
            type="button"
            onClick={() => {
              handleClose()
              onOpenUpdateModal()
            }}
            aria-label={t.update.title}
            className="mt-1.5 inline-flex items-center gap-1.5 min-h-7 max-w-full rounded-md px-1.5 -ml-1.5 text-left hover:bg-[var(--app-surface-muted)] transition-colors cursor-pointer focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--app-ring)]"
          >
            <span className="text-xs font-mono text-[var(--app-fg-muted)] truncate">{displayVersion}</span>
            {hasUpdate ? (
              <span className="inline-flex items-center gap-1 rounded-full bg-[var(--app-primary-soft-strong)] text-[var(--app-primary-text)] border border-[var(--app-primary-border)] px-1.5 py-px text-[10px] font-semibold">
                <ArrowUpCircle className="h-2.5 w-2.5" />
                {latestTag}
              </span>
            ) : (
              <span className="text-[11px] text-[var(--app-fg-faint)]">· {t.update.checkNow}</span>
            )}
          </button>
        </div>

        {/* Zone 2: Scrollable Navigation with 44px Touch Rows */}
        <AppShellNav
          navGroups={navGroups}
          pathname={pathname}
          collapsed={false}
          ariaLabel={t.nav.mainNavigation}
          onNavigate={handleClose}
          itemHeightClass="h-11"
        />

        {/* Zone 3: Structured Utility + Compact Bot Status Footer */}
        <div className="px-4 pt-3 pb-[max(0.75rem,env(safe-area-inset-bottom))] border-t border-[var(--app-border)] bg-[var(--app-surface-muted)]/40 space-y-3 shrink-0">
          <div className="text-[11px] font-semibold uppercase tracking-wider text-[var(--app-fg-faint)]">
            {t.nav.preferences}
          </div>

          {/* Inline Theme Mode + 4 Accent Swatches */}
          <div className="flex items-center justify-between gap-2">
            <div className="inline-flex items-center rounded-lg border border-[var(--app-border)] bg-[var(--app-surface)] p-0.5">
              <button
                type="button"
                onClick={() => setTheme('light')}
                aria-pressed={theme === 'light'}
                aria-label={t.appearance.light}
                className={cn(
                  'inline-flex h-8 w-8 items-center justify-center rounded-md transition-colors cursor-pointer',
                  theme === 'light'
                    ? 'bg-[var(--app-primary-soft)] text-[var(--app-primary-text)]'
                    : 'text-[var(--app-fg-muted)] hover:text-[var(--app-fg)]',
                )}
              >
                <Sun className="h-3.5 w-3.5" />
              </button>
              <button
                type="button"
                onClick={() => setTheme('dark')}
                aria-pressed={theme === 'dark'}
                aria-label={t.appearance.dark}
                className={cn(
                  'inline-flex h-8 w-8 items-center justify-center rounded-md transition-colors cursor-pointer',
                  theme === 'dark'
                    ? 'bg-[var(--app-primary-soft)] text-[var(--app-primary-text)]'
                    : 'text-[var(--app-fg-muted)] hover:text-[var(--app-fg)]',
                )}
              >
                <Moon className="h-3.5 w-3.5" />
              </button>
            </div>

            <div className="inline-flex items-center gap-1" role="group" aria-label={t.appearance.accent}>
              {ACCENT_SWATCHES.map((sw) => {
                const active = accent === sw.id
                return (
                  <button
                    key={sw.id}
                    type="button"
                    onClick={() => setAccent(sw.id)}
                    aria-pressed={active}
                    aria-label={t.appearance.presets[sw.id]}
                    className={cn(
                      'inline-flex h-8 w-8 items-center justify-center rounded-lg border transition-colors cursor-pointer',
                      active
                        ? 'border-[var(--app-primary)] bg-[var(--app-primary-soft)]'
                        : 'border-transparent hover:bg-[var(--app-surface-hover)]',
                    )}
                  >
                    <span
                      className="h-4 w-4 rounded-full flex items-center justify-center text-[var(--app-on-primary)]"
                      style={{ backgroundColor: sw.swatchToken }}
                    >
                      {active && <Check className="h-2.5 w-2.5" />}
                    </span>
                  </button>
                )
              })}
            </div>
          </div>

          {/* Inline Language Pill */}
          <div
            role="group"
            aria-label={t.appearance.language}
            className="grid grid-cols-2 gap-1 rounded-lg border border-[var(--app-border)] bg-[var(--app-surface)] p-0.5"
          >
            {LOCALE_OPTIONS.map((opt) => {
              const active = locale === opt.value
              return (
                <button
                  key={opt.value}
                  type="button"
                  onClick={() => setLocale(opt.value)}
                  aria-pressed={active}
                  className={cn(
                    'h-8 rounded-md text-xs font-medium transition-colors cursor-pointer',
                    active
                      ? 'bg-[var(--app-primary-soft)] text-[var(--app-primary-text)]'
                      : 'text-[var(--app-fg-muted)] hover:text-[var(--app-fg)]',
                  )}
                >
                  {opt.label}
                </button>
              )
            })}
          </div>

          {/* Compact Single-Row Bot Status Pill */}
          <div className="flex items-center justify-between gap-2 rounded-xl border border-[var(--app-border)] bg-[var(--app-surface)] px-2.5 py-2">
            <div className="flex items-center gap-2 min-w-0">
              <span className="h-6 w-6 shrink-0 rounded-md bg-[var(--app-primary-soft)] border border-[var(--app-primary-border)] text-[var(--app-primary-text)] font-mono text-[11px] font-bold flex items-center justify-center">
                {botInitial}
              </span>
              <span className="text-xs font-mono font-medium text-[var(--app-fg)] truncate">{botLogin || '—'}</span>
            </div>
            {dryRun ? (
              <Badge variant="warning" dot className="shrink-0">
                {t.status.dryRun}
              </Badge>
            ) : (
              <Badge variant="success" dot pulse className="shrink-0">
                {t.status.live}
              </Badge>
            )}
          </div>
        </div>
      </DialogContent>
    </Dialog>
  )
}
