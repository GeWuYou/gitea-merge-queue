import { useEffect, useMemo, useState } from 'react'
import { Link, NavLink, Outlet, useLocation } from 'react-router-dom'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import {
  ArrowUpCircle,
  Check,
  ChevronRight,
  FolderGit2,
  GitMerge,
  KeyRound,
  Languages,
  LayoutDashboard,
  LogOut,
  Menu,
  Moon,
  Palette,
  PanelLeftClose,
  PanelLeftOpen,
  ScrollText,
  Search,
  Sliders,
  Sun,
} from 'lucide-react'
import { api, type UserProfile } from '@/api/client'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
  Popover,
  PopoverContent,
  PopoverTrigger,
  Tooltip,
  TooltipProvider,
} from '@/components/ui/controls'
import { CommandPalette } from './CommandPalette'
import { UpdateDialog } from './UpdateDialog'
import { cn } from '@/lib/utils'
import { getMessages } from '@/locales'
import { useUIStore, type AccentPreset } from '@/stores/uiStore'

interface AppShellProps {
  authRequired: boolean
  user?: UserProfile
}

const ACCENT_SWATCHES: { id: AccentPreset; color: string }[] = [
  { id: 'cobalt', color: '#2563eb' },
  { id: 'sakura', color: '#d43261' },
  { id: 'astral', color: '#6254d8' },
  { id: 'emerald', color: '#16805a' },
]

export function AppShell({ authRequired, user }: AppShellProps) {
  const {
    theme,
    setTheme,
    accent,
    setAccent,
    locale,
    toggleLocale,
    sidebarCollapsed,
    toggleSidebar,
    setUpdateModalOpen,
    setCommandOpen,
    toast,
    clearToast,
  } = useUIStore()
  const t = getMessages(locale)
  const qc = useQueryClient()
  const location = useLocation()
  const [mobileMenuOpen, setMobileMenuOpen] = useState(false)

  const { data: overview } = useQuery({
    queryKey: ['overview'],
    queryFn: api.getOverview,
    refetchInterval: 5000,
  })

  const { data: updateInfo } = useQuery({
    queryKey: ['system-update'],
    queryFn: api.getSystemUpdate,
    staleTime: 60_000,
    refetchInterval: 10 * 60_000,
  })

  // Cmd/Ctrl + K shortcut for Command Palette
  useEffect(() => {
    function onKeyDown(e: KeyboardEvent) {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') {
        e.preventDefault()
        setCommandOpen(true)
      }
    }
    window.addEventListener('keydown', onKeyDown)
    return () => window.removeEventListener('keydown', onKeyDown)
  }, [setCommandOpen])

  async function handleLogout() {
    await api.logout()
    await qc.invalidateQueries({ queryKey: ['auth'] })
  }

  const liveQueueCount = (overview?.active_heads ?? 0) + (overview?.total_queued ?? 0)

  const navGroups = useMemo(
    () => [
      {
        title: t.nav.groupOps,
        items: [
          { to: '/', label: t.nav.dashboard, icon: LayoutDashboard, end: true, badge: 0 },
          { to: '/queues', label: t.nav.queues, icon: GitMerge, end: false, badge: liveQueueCount },
        ],
      },
      {
        title: t.nav.groupGov,
        items: [
          { to: '/repos', label: t.nav.repos, icon: FolderGit2, end: false, badge: 0 },
          { to: '/policies', label: t.nav.policies, icon: Sliders, end: false, badge: 0 },
          { to: '/events', label: t.nav.events, icon: ScrollText, end: false, badge: 0 },
          ...(authRequired
            ? [{ to: '/access', label: t.nav.access, icon: KeyRound, end: false, badge: 0 }]
            : []),
        ],
      },
    ],
    [t, liveQueueCount, authRequired],
  )

  const currentPageLabel = useMemo(() => {
    for (const g of navGroups) {
      for (const item of g.items) {
        if (item.end ? location.pathname === item.to : location.pathname.startsWith(item.to)) {
          return item.label
        }
      }
    }
    return t.nav.dashboard
  }, [navGroups, location.pathname, t.nav.dashboard])

  const displayVersion = updateInfo?.current_version || overview?.version || 'dev'
  const hasUpdate = Boolean(updateInfo?.update_available)
  const botInitial = (overview?.bot_login || 'M').slice(0, 1).toUpperCase()

  function renderNavItems(collapsed: boolean, onNavigate?: () => void) {
    return (
      <nav className="flex-1 overflow-y-auto app-scroll px-2.5 py-3 space-y-5" aria-label="Main navigation">
        {navGroups.map((group, gIdx) => (
          <div key={group.title} className="space-y-1">
            {!collapsed ? (
              <div className="px-3 pb-1 text-[11px] font-semibold uppercase tracking-wider text-[var(--app-fg-faint)]">
                {group.title}
              </div>
            ) : (
              gIdx > 0 && <div className="mx-3 my-2 h-px bg-[var(--app-border)]" />
            )}
            {group.items.map((item) => {
              const Icon = item.icon
              const isActive = item.end
                ? location.pathname === item.to
                : location.pathname.startsWith(item.to)
              return (
                <Tooltip key={item.to} content={item.label} disabled={!collapsed}>
                  <NavLink
                    to={item.to}
                    end={item.end}
                    onClick={onNavigate}
                    data-active={isActive ? 'true' : 'false'}
                    className={cn(
                      'app-rail-indicator relative flex items-center rounded-xl text-sm font-medium transition-colors',
                      collapsed ? 'justify-center h-11 w-11 mx-auto' : 'gap-3 px-3.5 h-10',
                      !isActive &&
                        'text-[var(--app-fg-muted)] hover:text-[var(--app-fg)] hover:bg-[var(--app-surface-muted)]',
                    )}
                  >
                    <Icon className="h-[18px] w-[18px] shrink-0" />
                    {!collapsed && <span className="truncate flex-1">{item.label}</span>}
                    {item.badge > 0 &&
                      (collapsed ? (
                        <span className="absolute top-1.5 right-1.5 h-2 w-2 rounded-full bg-[var(--app-primary)]" />
                      ) : (
                        <span className="inline-flex min-w-5 h-5 px-1.5 items-center justify-center rounded-full bg-[var(--app-primary-soft-strong)] text-[var(--app-primary-text)] border border-[var(--app-primary-border)] text-[11px] font-semibold tabular-nums">
                          {item.badge}
                        </span>
                      ))}
                  </NavLink>
                </Tooltip>
              )
            })}
          </div>
        ))}
      </nav>
    )
  }

  return (
    <TooltipProvider>
      <div className="h-dvh w-full overflow-hidden flex app-canvas-bg text-[var(--app-fg)]">
        {/* Desktop Collapsible Sidebar */}
        <aside
          className={cn(
            'hidden lg:flex flex-col shrink-0 border-r border-[var(--app-border)] bg-[var(--app-surface)] transition-[width] duration-200 ease-out z-20',
            sidebarCollapsed ? 'w-[72px]' : 'w-[248px]',
          )}
        >
          {/* Top-left Brand Link (to /) + Independent Version / Check-Update Button */}
          <div
            className={cn(
              'h-16 border-b border-[var(--app-border)] flex items-center shrink-0',
              sidebarCollapsed ? 'justify-center px-2' : 'px-4 gap-3',
            )}
          >
            {sidebarCollapsed ? (
              <Tooltip content={`${t.brand} · ${t.nav.dashboard}`}>
                <Link
                  to="/"
                  aria-label={`${t.brand} - ${t.nav.dashboard}`}
                  className="group relative flex items-center justify-center rounded-xl p-1.5 hover:bg-[var(--app-surface-muted)] transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--app-ring)]"
                >
                  <img
                    src="/logo.png"
                    alt={t.brand}
                    className="h-9 w-9 rounded-[10px] shadow-2xs object-cover group-hover:scale-[1.04] transition-transform"
                  />
                </Link>
              </Tooltip>
            ) : (
              <div className="flex items-center gap-3 w-full min-w-0">
                <Link
                  to="/"
                  aria-label={`${t.brand} - ${t.nav.dashboard}`}
                  className="group relative h-9 w-9 shrink-0 rounded-[10px] focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--app-ring)]"
                >
                  <img
                    src="/logo.png"
                    alt={t.brand}
                    className="h-9 w-9 rounded-[10px] shadow-2xs object-cover group-hover:scale-[1.04] transition-transform"
                  />
                </Link>
                <div className="min-w-0 flex-1">
                  <Link
                    to="/"
                    className="block text-sm font-semibold tracking-tight text-[var(--app-fg)] hover:text-[var(--app-primary-text)] truncate leading-tight transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--app-ring)] rounded"
                  >
                    {t.brand}
                  </Link>
                  <button
                    type="button"
                    onClick={() => setUpdateModalOpen(true)}
                    aria-label={t.update.title}
                    className="mt-0.5 inline-flex items-center gap-1.5 max-w-full rounded-md px-1 -ml-1 py-0.5 text-left hover:bg-[var(--app-surface-muted)] transition-colors cursor-pointer focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--app-ring)]"
                  >
                    <span className="text-[11px] font-mono text-[var(--app-fg-muted)] truncate">
                      {displayVersion}
                    </span>
                    {hasUpdate ? (
                      <span className="inline-flex items-center gap-1 rounded-full bg-[var(--app-primary-soft-strong)] text-[var(--app-primary-text)] border border-[var(--app-primary-border)] px-1.5 py-px text-[10px] font-semibold">
                        <ArrowUpCircle className="h-2.5 w-2.5" />
                        {updateInfo?.latest_tag}
                      </span>
                    ) : (
                      <span className="text-[10px] text-[var(--app-fg-faint)] hover:text-[var(--app-primary-text)] transition-colors">
                        · {t.update.checkNow}
                      </span>
                    )}
                  </button>
                </div>
              </div>
            )}
          </div>

          {/* Grouped Navigation */}
          {renderNavItems(sidebarCollapsed)}

          {/* Sidebar Footer: Bot & Live Mode Card */}
          <div className="p-3 border-t border-[var(--app-border)] shrink-0">
            {sidebarCollapsed ? (
              <div className="flex flex-col items-center gap-2">
                <Tooltip content={`${t.update.title} (${displayVersion})`}>
                  <Button
                    variant={hasUpdate ? 'secondary' : 'ghost'}
                    size="icon"
                    className="relative"
                    onClick={() => setUpdateModalOpen(true)}
                    aria-label={t.update.title}
                  >
                    <ArrowUpCircle className="h-4.5 w-4.5" />
                    {hasUpdate && (
                      <span className="absolute top-1.5 right-1.5 flex h-2.5 w-2.5">
                        <span className="animate-ping absolute inline-flex h-full w-full rounded-full bg-[var(--app-primary)] opacity-75" />
                        <span className="relative inline-flex rounded-full h-2.5 w-2.5 bg-[var(--app-primary)]" />
                      </span>
                    )}
                  </Button>
                </Tooltip>
                <Tooltip content={`${overview?.bot_login || 'bot'} · ${overview?.global_dry_run ? t.status.dryRun : t.status.live}`}>
                  <div className="mx-auto h-10 w-10 rounded-xl bg-[var(--app-surface-muted)] border border-[var(--app-border)] flex items-center justify-center font-mono text-xs font-semibold text-[var(--app-fg)] relative">
                    {botInitial}
                    <span
                      className={cn(
                        'absolute -bottom-0.5 -right-0.5 h-3 w-3 rounded-full border-2 border-[var(--app-surface)]',
                        overview?.global_dry_run ? 'bg-[var(--app-warning)]' : 'bg-[var(--app-success)]',
                      )}
                    />
                  </div>
                </Tooltip>
              </div>
            ) : (
              <div className="rounded-xl border border-[var(--app-border)] bg-[var(--app-surface-muted)]/60 p-3 space-y-2.5">
                <div className="flex items-center gap-2.5 min-w-0">
                  <span className="h-8 w-8 shrink-0 rounded-lg bg-[var(--app-primary-soft)] border border-[var(--app-primary-border)] text-[var(--app-primary-text)] font-mono text-xs font-bold flex items-center justify-center">
                    {botInitial}
                  </span>
                  <div className="min-w-0 flex-1">
                    <div className="text-[11px] text-[var(--app-fg-faint)] leading-none">{t.status.bot}</div>
                    <div className="text-xs font-mono font-semibold text-[var(--app-fg)] truncate mt-1">
                      {overview?.bot_login || '—'}
                    </div>
                  </div>
                </div>
                <div className="flex items-center justify-between pt-2 border-t border-[var(--app-border)]/70">
                  {overview?.global_dry_run ? (
                    <Badge variant="warning" dot>
                      {t.status.dryRun}
                    </Badge>
                  ) : (
                    <Badge variant="success" dot pulse>
                      {t.status.live}
                    </Badge>
                  )}
                  <button
                    type="button"
                    onClick={() => setUpdateModalOpen(true)}
                    className="text-[11px] font-mono text-[var(--app-fg-muted)] hover:text-[var(--app-primary-text)] cursor-pointer transition-colors"
                  >
                    {displayVersion}
                  </button>
                </div>
              </div>
            )}
          </div>
        </aside>

        {/* Main Column */}
        <div className="flex-1 flex flex-col min-w-0 min-h-0">
          {/* Sticky Frosted Header */}
          <header className="h-14 sm:h-16 shrink-0 border-b border-[var(--app-border)] app-glass-header px-3 sm:px-5 lg:px-6 flex items-center justify-between gap-2 sm:gap-3 z-10">
            <div className="flex items-center gap-2 sm:gap-2.5 min-w-0 flex-1">
              {/* Mobile & Tablet Drawer Trigger */}
              <Button
                variant="ghost"
                size="icon"
                className="lg:hidden"
                aria-label={t.nav.openMenu}
                onClick={() => setMobileMenuOpen(true)}
              >
                <Menu className="h-4.5 w-4.5" />
              </Button>

              {/* Desktop Collapse Toggle */}
              <Tooltip content={sidebarCollapsed ? t.nav.expand : t.nav.collapse} side="bottom">
                <Button
                  variant="ghost"
                  size="icon"
                  className="hidden lg:inline-flex"
                  aria-label={sidebarCollapsed ? t.nav.expand : t.nav.collapse}
                  onClick={toggleSidebar}
                >
                  {sidebarCollapsed ? <PanelLeftOpen className="h-4.5 w-4.5" /> : <PanelLeftClose className="h-4.5 w-4.5" />}
                </Button>
              </Tooltip>

              {/* Breadcrumb */}
              <div className="flex items-center gap-1.5 text-sm min-w-0">
                <Link
                  to="/"
                  className="hidden xl:inline text-[var(--app-fg-muted)] hover:text-[var(--app-fg)] transition-colors truncate"
                >
                  {t.brand}
                </Link>
                <ChevronRight className="hidden xl:inline h-3.5 w-3.5 text-[var(--app-fg-faint)] shrink-0" />
                <span className="font-semibold text-[var(--app-fg)] truncate">{currentPageLabel}</span>
                {overview?.global_dry_run && (
                  <Badge variant="warning" className="ml-1.5 hidden md:inline-flex shrink-0">
                    {t.status.dryRun}
                  </Badge>
                )}
              </div>
            </div>

            {/* Right Utility Controls */}
            <div className="flex items-center gap-1.5 shrink-0">
              {/* Command Palette Trigger */}
              <Button
                variant="outline"
                size="sm"
                onClick={() => setCommandOpen(true)}
                className="hidden sm:inline-flex text-[var(--app-fg-muted)] gap-2 px-3"
              >
                <Search className="h-3.5 w-3.5" />
                <span>{t.nav.quickJump}</span>
                <kbd className="rounded border border-[var(--app-border)] bg-[var(--app-surface-muted)] px-1.5 py-px text-[10px] font-mono text-[var(--app-fg-faint)]">
                  ⌘K
                </kbd>
              </Button>

              {/* Mobile & Tablet Version / Update shortcut */}
              <Button
                variant={hasUpdate ? 'secondary' : 'ghost'}
                size="icon"
                className="lg:hidden relative"
                onClick={() => setUpdateModalOpen(true)}
                aria-label={t.update.title}
              >
                <ArrowUpCircle className="h-4.5 w-4.5" />
                {hasUpdate && (
                  <span className="absolute top-1.5 right-1.5 h-2 w-2 rounded-full bg-[var(--app-primary)]" />
                )}
              </Button>

              {/* Appearance & Theme Popover */}
              <Popover>
                <PopoverTrigger asChild>
                  <Button variant="ghost" size="icon" aria-label={t.appearance.title} title={t.appearance.title}>
                    <Palette className="h-4.5 w-4.5" />
                  </Button>
                </PopoverTrigger>
                <PopoverContent className="space-y-4">
                  <div className="text-sm font-semibold text-[var(--app-fg)]">{t.appearance.title}</div>

                  <div className="space-y-2">
                    <div className="text-xs font-medium text-[var(--app-fg-muted)]">{t.appearance.mode}</div>
                    <div className="grid grid-cols-2 gap-2">
                      <button
                        type="button"
                        onClick={() => setTheme('light')}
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
                            className={cn(
                              'flex items-center gap-2 rounded-lg border px-2.5 py-2 text-xs font-medium transition-all cursor-pointer',
                              active
                                ? 'border-[var(--app-primary)] bg-[var(--app-primary-soft)] text-[var(--app-primary-text)]'
                                : 'border-[var(--app-border)] bg-[var(--app-surface)] text-[var(--app-fg-muted)] hover:text-[var(--app-fg)]',
                            )}
                          >
                            <span
                              className="h-4 w-4 rounded-full shrink-0 flex items-center justify-center text-white"
                              style={{ backgroundColor: sw.color }}
                            >
                              {active && <Check className="h-2.5 w-2.5" />}
                            </span>
                            <span className="truncate">{t.appearance.presets[sw.id]}</span>
                          </button>
                        )
                      })}
                    </div>
                  </div>
                </PopoverContent>
              </Popover>

              {/* Quick Language Toggle */}
              <Button variant="ghost" size="sm" onClick={toggleLocale} title="Switch language">
                <Languages className="h-4 w-4" />
                <span className="text-xs">{locale === 'zh-CN' ? 'EN' : '中文'}</span>
              </Button>

              {authRequired && user && (
                <Link
                  to="/access"
                  className="hidden lg:inline-flex items-center gap-1.5 rounded-lg border border-[var(--app-border)] bg-[var(--app-surface-muted)]/60 px-2.5 py-1 text-xs hover:bg-[var(--app-surface-muted)] transition-colors"
                >
                  <span className="font-medium text-[var(--app-fg)] max-w-[110px] truncate">{user.username}</span>
                  <Badge
                    variant={user.role === 'admin' ? 'primary' : user.role === 'operator' ? 'info' : 'neutral'}
                    className="text-[10px] px-1.5 py-0"
                  >
                    {user.role}
                  </Badge>
                </Link>
              )}

              {authRequired && (
                <Button variant="ghost" size="sm" onClick={handleLogout} aria-label={t.status.signOut} title={t.status.signOut}>
                  <LogOut className="h-4 w-4" />
                  <span className="hidden lg:inline text-xs">{t.status.signOut}</span>
                </Button>
              )}
            </div>
          </header>

          {/* Bounded Main Scroll Area */}
          <main className="flex-1 min-h-0 overflow-y-auto overflow-x-hidden app-scroll">
            <div className="max-w-[92rem] w-full mx-auto px-3 sm:px-6 lg:px-8 py-4 sm:py-6">
              <Outlet />
            </div>
          </main>
        </div>

        {/* Mobile Navigation Drawer */}
        <Dialog open={mobileMenuOpen} onOpenChange={setMobileMenuOpen}>
          <DialogContent className="w-[min(86vw,20rem)] left-0 top-0 bottom-0 translate-x-0 translate-y-0 max-h-none rounded-none rounded-r-2xl p-4 flex flex-col gap-2">
            <DialogHeader className="pb-3 border-b border-[var(--app-border)]">
              <DialogTitle className="text-base">
                <Link
                  to="/"
                  onClick={() => setMobileMenuOpen(false)}
                  className="flex items-center gap-2.5 min-w-0 hover:opacity-90"
                >
                  <img src="/logo.png" alt={t.brand} className="h-8 w-8 rounded-lg shadow-2xs object-cover shrink-0" />
                  <span className="truncate">{t.brand}</span>
                </Link>
              </DialogTitle>
            </DialogHeader>
            {renderNavItems(false, () => setMobileMenuOpen(false))}
            <div className="pt-3 mt-auto border-t border-[var(--app-border)] shrink-0">
              <div className="rounded-xl border border-[var(--app-border)] bg-[var(--app-surface-muted)]/60 p-3 space-y-2">
                <div className="flex items-center gap-2.5 min-w-0">
                  <span className="h-7 w-7 shrink-0 rounded-lg bg-[var(--app-primary-soft)] border border-[var(--app-primary-border)] text-[var(--app-primary-text)] font-mono text-xs font-bold flex items-center justify-center">
                    {botInitial}
                  </span>
                  <div className="min-w-0 flex-1">
                    <div className="text-[11px] text-[var(--app-fg-faint)] leading-none">{t.status.bot}</div>
                    <div className="text-xs font-mono font-semibold text-[var(--app-fg)] truncate mt-1">
                      {overview?.bot_login || '—'}
                    </div>
                  </div>
                </div>
                <div className="flex items-center justify-between pt-2 border-t border-[var(--app-border)]/70">
                  {overview?.global_dry_run ? (
                    <Badge variant="warning" dot>
                      {t.status.dryRun}
                    </Badge>
                  ) : (
                    <Badge variant="success" dot pulse>
                      {t.status.live}
                    </Badge>
                  )}
                  <button
                    type="button"
                    onClick={() => {
                      setMobileMenuOpen(false)
                      setUpdateModalOpen(true)
                    }}
                    className="text-[11px] font-mono text-[var(--app-fg-muted)] hover:text-[var(--app-primary-text)] cursor-pointer transition-colors"
                  >
                    {displayVersion}
                  </button>
                </div>
              </div>
            </div>
          </DialogContent>
        </Dialog>

        <UpdateDialog />
        <CommandPalette />

        {/* Toast Notification */}
        {toast && (
          <div
            role="status"
            onClick={clearToast}
            className={cn(
              'fixed bottom-4 left-3 right-3 sm:left-auto sm:bottom-5 sm:right-5 z-50 rounded-xl border px-4 py-3 text-sm font-medium shadow-[var(--app-shadow-floating)] cursor-pointer flex items-center gap-2.5 bg-[var(--app-surface-raised)]',
              toast.kind === 'success' && 'border-[var(--app-success-border)] text-[var(--app-success)]',
              toast.kind === 'error' && 'border-[var(--app-danger-border)] text-[var(--app-danger)]',
              toast.kind === 'info' && 'border-[var(--app-primary-border)] text-[var(--app-primary-text)]',
            )}
          >
            <span className="h-2 w-2 rounded-full bg-current shrink-0" />
            <span>{toast.text}</span>
          </div>
        )}
      </div>
    </TooltipProvider>
  )
}
