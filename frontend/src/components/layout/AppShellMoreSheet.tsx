import { NavLink } from 'react-router-dom'
import { ArrowUpCircle, Check, Moon, Sun } from 'lucide-react'
import { Badge } from '@/components/ui/badge'
import {
  AppScrollArea,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/controls'
import { cn } from '@/lib/utils'
import { getMessages } from '@/locales'
import { useUIStore } from '@/stores/uiStore'
import { ACCENT_SWATCHES } from './AppearanceMenu'
import { MOBILE_PRIMARY_ROUTE_IDS } from './AppShellMobileBottomNav'
import type { ShellNavGroup } from './AppShellSidebar'
import { LOCALE_OPTIONS } from './LocaleMenu'

export interface AppShellMoreSheetProps {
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

const PRIMARY_ROUTE_SET = new Set(MOBILE_PRIMARY_ROUTE_IDS)

export function AppShellMoreSheet({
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
}: AppShellMoreSheetProps) {
  const { locale, setLocale, theme, setTheme, accent, setAccent } = useUIStore()
  const t = getMessages(locale)

  const overflowItems = navGroups.flatMap((group) => group.items).filter((item) => !PRIMARY_ROUTE_SET.has(item.id))

  function handleClose() {
    onOpenChange(false)
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent
        mobileSheet
        scrollable={false}
        showSheetHandle
        data-testid="mobile-more-sheet"
        className="p-0 flex flex-col gap-0 max-h-[82dvh] sm:w-[min(92vw,28rem)]"
      >
        <div className="px-4 pt-2 pb-3 border-b border-[var(--app-border)] shrink-0">
          <DialogHeader className="space-y-0 pr-10">
            <DialogTitle className="text-base">{t.nav.moreNavigation}</DialogTitle>
            <DialogDescription className="sr-only">{t.nav.mainNavigation}</DialogDescription>
          </DialogHeader>
        </div>

        <AppScrollArea className="min-h-0" viewportClassName="max-h-[calc(82dvh-4.5rem)] p-4 space-y-4">
          {overflowItems.length > 0 && (
            <nav aria-label={t.nav.moreNavigation} className="grid grid-cols-2 gap-2.5">
              {overflowItems.map((item) => {
                const Icon = item.icon
                const active = item.end
                  ? pathname === item.to
                  : pathname === item.to || pathname.startsWith(`${item.to}/`)
                return (
                  <NavLink
                    key={item.to}
                    to={item.to}
                    end={item.end}
                    onClick={handleClose}
                    data-active={active ? 'true' : 'false'}
                    className={cn(
                      'flex items-center gap-2.5 min-h-12 rounded-xl border px-3 py-2.5 text-sm font-medium transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--app-ring)]',
                      active
                        ? 'border-[var(--app-primary-border)] bg-[var(--app-primary-soft)] text-[var(--app-primary-text)] font-semibold'
                        : 'border-[var(--app-border)] bg-[var(--app-surface)] text-[var(--app-fg)] hover:bg-[var(--app-surface-hover)]',
                    )}
                  >
                    <Icon className="h-[18px] w-[18px] shrink-0" />
                    <span className="truncate">{item.label}</span>
                  </NavLink>
                )
              })}
            </nav>
          )}

          {/* Compact Preferences Strip: shown only on < sm where Appearance/Locale menus are hidden from top bar */}
          <div className="sm:hidden rounded-xl border border-[var(--app-border)] bg-[var(--app-surface-muted)]/45 p-3 space-y-2.5">
            <div className="text-[11px] font-semibold uppercase tracking-wider text-[var(--app-fg-faint)]">
              {t.nav.preferences}
            </div>

            <div className="flex items-center justify-between gap-2">
              <div className="inline-flex items-center rounded-lg border border-[var(--app-border)] bg-[var(--app-surface)] p-0.5">
                <button
                  type="button"
                  onClick={() => setTheme('light')}
                  aria-pressed={theme === 'light'}
                  aria-label={t.appearance.light}
                  className={cn(
                    'inline-flex h-9 w-9 items-center justify-center rounded-md transition-colors cursor-pointer focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--app-ring)]',
                    theme === 'light'
                      ? 'bg-[var(--app-primary-soft)] text-[var(--app-primary-text)]'
                      : 'text-[var(--app-fg-muted)] hover:text-[var(--app-fg)]',
                  )}
                >
                  <Sun className="h-4 w-4" />
                </button>
                <button
                  type="button"
                  onClick={() => setTheme('dark')}
                  aria-pressed={theme === 'dark'}
                  aria-label={t.appearance.dark}
                  className={cn(
                    'inline-flex h-9 w-9 items-center justify-center rounded-md transition-colors cursor-pointer focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--app-ring)]',
                    theme === 'dark'
                      ? 'bg-[var(--app-primary-soft)] text-[var(--app-primary-text)]'
                      : 'text-[var(--app-fg-muted)] hover:text-[var(--app-fg)]',
                  )}
                >
                  <Moon className="h-4 w-4" />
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
                        'inline-flex h-9 w-9 items-center justify-center rounded-lg border transition-colors cursor-pointer focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--app-ring)]',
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
                      'h-9 rounded-md text-xs font-medium transition-colors cursor-pointer focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--app-ring)]',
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
          </div>

          {/* Compact Single-Row Runtime Status & Version/Update Strip */}
          <div className="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-[var(--app-border)] bg-[var(--app-surface)] px-3 py-2.5">
            <div className="flex items-center gap-2 min-w-0">
              <span className="h-6 w-6 shrink-0 rounded-md bg-[var(--app-primary-soft)] border border-[var(--app-primary-border)] text-[var(--app-primary-text)] font-mono text-[11px] font-bold flex items-center justify-center">
                {botInitial}
              </span>
              <span className="text-xs font-mono font-medium text-[var(--app-fg)] truncate max-w-[9rem]">
                {botLogin || '—'}
              </span>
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

            <button
              type="button"
              onClick={() => {
                handleClose()
                onOpenUpdateModal()
              }}
              aria-label={t.update.title}
              className="inline-flex items-center gap-1.5 min-h-8 rounded-lg px-2 text-xs text-[var(--app-fg-muted)] hover:bg-[var(--app-surface-muted)] hover:text-[var(--app-fg)] transition-colors cursor-pointer focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--app-ring)]"
            >
              <span className="font-mono">{displayVersion}</span>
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
        </AppScrollArea>
      </DialogContent>
    </Dialog>
  )
}
