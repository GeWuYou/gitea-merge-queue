import { Link } from 'react-router-dom'
import { ArrowUpCircle } from 'lucide-react'
import { BrandMark } from '@/components/branding/BrandMark'
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from '@/components/ui/controls'
import { getMessages } from '@/locales'
import { useUIStore } from '@/stores/uiStore'
import { AppShellNav, type ShellNavGroup } from './AppShellSidebar'

export interface AppShellMobileDrawerProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  navGroups: readonly ShellNavGroup[]
  pathname: string
  displayVersion: string
  hasUpdate: boolean
  latestTag?: string
  onOpenUpdateModal: () => void
}

/**
 * Navigation-only overlay drawer for tablet (md..lg) expansion from the persistent 72px icon rail.
 * Mobile (< md) uses AppShellMobileBottomNav + AppShellMoreSheet instead.
 */
export function AppShellMobileDrawer({
  open,
  onOpenChange,
  navGroups,
  pathname,
  displayVersion,
  hasUpdate,
  latestTag,
  onOpenUpdateModal,
}: AppShellMobileDrawerProps) {
  const locale = useUIStore((s) => s.locale)
  const t = getMessages(locale)

  function handleClose() {
    onOpenChange(false)
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent motion="drawer-left" className="w-[min(80vw,var(--app-drawer-w))] p-0 flex flex-col gap-0">
        {/* Brand + Compact Version/Update Trigger */}
        <div className="px-4 py-3.5 border-b border-[var(--app-border)] shrink-0">
          <DialogHeader className="space-y-0 pr-10">
            <DialogTitle className="text-base">
              <Link to="/" onClick={handleClose} className="inline-flex items-center gap-2.5 min-w-0 hover:opacity-90">
                <BrandMark className="h-8 w-8 rounded-lg shadow-2xs shrink-0" />
                <span className="truncate">{t.brand}</span>
              </Link>
            </DialogTitle>
            <DialogDescription className="sr-only">{t.nav.mainNavigation}</DialogDescription>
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

        {/* Scrollable Navigation with 44px Touch Rows */}
        <AppShellNav
          navGroups={navGroups}
          pathname={pathname}
          collapsed={false}
          ariaLabel={t.nav.mainNavigation}
          onNavigate={handleClose}
          itemHeightClass="h-11"
        />
      </DialogContent>
    </Dialog>
  )
}
