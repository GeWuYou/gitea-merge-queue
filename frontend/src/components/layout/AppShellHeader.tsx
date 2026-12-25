import { Link } from 'react-router-dom'
import { ArrowUpCircle, ChevronRight, Menu, PanelLeftClose, PanelLeftOpen, Search } from 'lucide-react'
import type { UserProfile } from '@/api/client'
import { BrandMark } from '@/components/branding/BrandMark'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Tooltip } from '@/components/ui/controls'
import { getMessages } from '@/locales'
import { useUIStore } from '@/stores/uiStore'
import { AppearanceMenu } from './AppearanceMenu'
import { LocaleMenu } from './LocaleMenu'
import { RealtimeStatusBadge } from './RealtimeStatusBadge'
import { UserAccountMenu } from './UserAccountMenu'

export interface AppShellHeaderProps {
  currentPageLabel: string
  dryRun?: boolean
  hasUpdate: boolean
  authRequired: boolean
  user?: UserProfile
  onOpenMobileMenu: () => void
  onOpenUpdateModal: () => void
  onOpenCommandPalette: () => void
  onLogout: () => void | Promise<void>
}

export function AppShellHeader({
  currentPageLabel,
  dryRun,
  hasUpdate,
  authRequired,
  user,
  onOpenMobileMenu,
  onOpenUpdateModal,
  onOpenCommandPalette,
  onLogout,
}: AppShellHeaderProps) {
  const { locale, sidebarCollapsed, toggleSidebar } = useUIStore()
  const t = getMessages(locale)

  return (
    <header className="h-14 sm:h-16 shrink-0 border-b border-[var(--app-border)] app-glass-header px-3 sm:px-5 lg:px-6 flex items-center justify-between gap-2 sm:gap-3 z-10">
      <div className="flex items-center gap-2 sm:gap-2.5 min-w-0 flex-1">
        {/* Mobile Drawer Trigger (< md) */}
        <Button
          variant="ghost"
          size="icon"
          className="md:hidden h-10 w-10 shrink-0"
          aria-label={t.nav.openMenu}
          onClick={onOpenMobileMenu}
        >
          <Menu className="h-4.5 w-4.5" />
        </Button>

        {/* Tablet Overlay Expand Trigger (md..lg) */}
        <Tooltip content={t.nav.expand} side="bottom">
          <Button
            variant="ghost"
            size="icon"
            className="hidden md:inline-flex lg:hidden shrink-0"
            aria-label={t.nav.expand}
            onClick={onOpenMobileMenu}
          >
            <PanelLeftOpen className="h-4.5 w-4.5" />
          </Button>
        </Tooltip>

        {/* Desktop Sidebar Collapse Toggle (>= lg) */}
        <Tooltip content={sidebarCollapsed ? t.nav.expand : t.nav.collapse} side="bottom">
          <Button
            variant="ghost"
            size="icon"
            className="hidden lg:inline-flex shrink-0"
            aria-label={sidebarCollapsed ? t.nav.expand : t.nav.collapse}
            onClick={toggleSidebar}
          >
            {sidebarCollapsed ? <PanelLeftOpen className="h-4.5 w-4.5" /> : <PanelLeftClose className="h-4.5 w-4.5" />}
          </Button>
        </Tooltip>

        {/* Mobile Compact Brand Link (< md) */}
        <Link
          to="/"
          aria-label={`${t.brand} - ${t.nav.dashboard}`}
          className="md:hidden shrink-0 rounded-lg focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--app-ring)]"
        >
          <BrandMark className="h-7 w-7 rounded-lg shadow-2xs" />
        </Link>

        {/* Breadcrumb & Active Title */}
        <div className="flex items-center gap-1.5 text-sm min-w-0 flex-1">
          <Link
            to="/"
            className="hidden xl:inline text-[var(--app-fg-muted)] hover:text-[var(--app-fg)] transition-colors truncate"
          >
            {t.brand}
          </Link>
          <ChevronRight className="hidden xl:inline h-3.5 w-3.5 text-[var(--app-fg-faint)] shrink-0" />
          <span className="font-semibold text-[var(--app-fg)] truncate">{currentPageLabel}</span>
          {dryRun && (
            <Badge variant="warning" className="ml-1 shrink-0">
              {t.status.dryRun}
            </Badge>
          )}
        </div>
      </div>

      {/* Right Utility Controls (Mobile <sm: MAX 3 controls: RealtimeStatusBadge, Search, UserAccountMenu) */}
      <div className="flex items-center gap-1.5 shrink-0">
        <RealtimeStatusBadge />

        {/* Mobile Search Icon Button (< sm) */}
        <Button
          variant="ghost"
          size="icon"
          className="sm:hidden"
          onClick={onOpenCommandPalette}
          aria-label={t.nav.quickJump}
        >
          <Search className="h-4 w-4" />
        </Button>

        {/* Command Palette Trigger (>= sm) */}
        <Button
          variant="outline"
          size="sm"
          onClick={onOpenCommandPalette}
          className="hidden sm:inline-flex text-[var(--app-fg-muted)] gap-2 px-3"
        >
          <Search className="h-3.5 w-3.5" />
          <span>{t.nav.quickJump}</span>
          <kbd className="rounded border border-[var(--app-border)] bg-[var(--app-surface-muted)] px-1.5 py-px text-[10px] font-mono text-[var(--app-fg-faint)]">
            ⌘K
          </kbd>
        </Button>

        {/* Narrow-Tablet Update Shortcut (sm..md where rail is not yet mounted) */}
        <Button
          variant={hasUpdate ? 'secondary' : 'ghost'}
          size="icon"
          className="hidden sm:inline-flex md:hidden relative"
          onClick={onOpenUpdateModal}
          aria-label={t.update.title}
        >
          <ArrowUpCircle className="h-4.5 w-4.5" />
          {hasUpdate && <span className="absolute top-1.5 right-1.5 h-2 w-2 rounded-full bg-[var(--app-primary)]" />}
        </Button>

        <AppearanceMenu showWorkspaceOptions triggerClassName="hidden sm:inline-flex" />
        <LocaleMenu triggerClassName="hidden sm:inline-flex" />
        {authRequired && <UserAccountMenu user={user} onLogout={onLogout} />}
      </div>
    </header>
  )
}
