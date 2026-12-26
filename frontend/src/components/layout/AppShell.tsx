import { useEffect, useMemo, useRef, useState } from 'react'
import { Outlet, useLocation } from 'react-router-dom'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { ArrowUpCircle } from 'lucide-react'
import { api, type UserProfile } from '@/api/client'
import { CONSOLE_ROUTES } from '@/app/routeManifest'
import { Button } from '@/components/ui/button'
import { AppScrollArea, Tooltip, TooltipProvider } from '@/components/ui/controls'
import { useAuthCapabilities } from '@/lib/useAuthCapabilities'
import { useAdaptiveRefetchInterval, useRealtimeStream } from '@/lib/useRealtimeStream'
import { cn } from '@/lib/utils'
import { getMessages } from '@/locales'
import { useUIStore } from '@/stores/uiStore'
import { AppShellHeader } from './AppShellHeader'
import { AppShellMobileBottomNav } from './AppShellMobileBottomNav'
import { AppShellMobileDrawer } from './AppShellMobileDrawer'
import { AppShellMoreSheet } from './AppShellMoreSheet'
import {
  AppShellBotCard,
  AppShellNav,
  AppShellSidebarBrand,
  CONSOLE_ROUTE_ICONS,
  type ShellNavGroup,
} from './AppShellSidebar'
import { CommandPalette } from './CommandPalette'
import { ToastBanner } from './ToastBanner'
import { UpdateDialog } from './UpdateDialog'
import { WorkspaceTabBar } from './WorkspaceTabBar'

interface AppShellProps {
  authRequired: boolean
  user?: UserProfile
}

function useIsDesktopViewport(): boolean {
  const [isDesktop, setIsDesktop] = useState(
    () =>
      typeof window === 'undefined' ||
      typeof window.matchMedia !== 'function' ||
      window.matchMedia('(min-width: 1024px)').matches,
  )

  useEffect(() => {
    if (typeof window === 'undefined' || typeof window.matchMedia !== 'function') return
    const mq = window.matchMedia('(min-width: 1024px)')
    const onChange = (event: MediaQueryListEvent) => setIsDesktop(event.matches)
    setIsDesktop(mq.matches)
    mq.addEventListener('change', onChange)
    return () => mq.removeEventListener('change', onChange)
  }, [])

  return isDesktop
}

export function AppShell({ authRequired, user }: AppShellProps) {
  const { locale, sidebarCollapsed, setUpdateModalOpen, setCommandOpen, toast, clearToast } = useUIStore()
  const t = getMessages(locale)
  const qc = useQueryClient()
  const location = useLocation()
  const { isAdmin } = useAuthCapabilities()
  const isDesktop = useIsDesktopViewport()
  const [mobileMenuOpen, setMobileMenuOpen] = useState(false)
  const [moreSheetOpen, setMoreSheetOpen] = useState(false)
  const mainScrollRef = useRef<HTMLDivElement | null>(null)

  useEffect(() => {
    mainScrollRef.current?.scrollTo({ top: 0 })
  }, [location.pathname])

  useRealtimeStream(true)
  const overviewRefetchMs = useAdaptiveRefetchInterval(5000)

  const { data: overview } = useQuery({
    queryKey: ['overview'],
    queryFn: api.getOverview,
    refetchInterval: overviewRefetchMs,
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

  const visibleRoutes = useMemo(
    () => CONSOLE_ROUTES.filter((route) => (!route.requiresAuth || authRequired) && (!route.requiresAdmin || isAdmin)),
    [authRequired, isAdmin],
  )

  const allowedRouteIds = useMemo(() => visibleRoutes.map((route) => route.id), [visibleRoutes])

  const navGroups = useMemo<ShellNavGroup[]>(() => {
    const visible = visibleRoutes.map((route) => ({
      id: route.id,
      to: route.path,
      label: t.nav[route.navKey],
      icon: CONSOLE_ROUTE_ICONS[route.id],
      end: Boolean(route.exact),
      badge: route.id === 'queues' ? liveQueueCount : 0,
      group: route.group,
    }))

    return [
      { title: t.nav.groupOps, items: visible.filter((item) => item.group === 'ops') },
      { title: t.nav.groupGov, items: visible.filter((item) => item.group === 'gov') },
    ]
  }, [visibleRoutes, t, liveQueueCount])

  const currentPageLabel = useMemo(() => {
    if (location.pathname.startsWith('/cli/authorize') || location.pathname.startsWith('/auth/cli')) {
      return t.access.cliAuth.title
    }
    for (const g of navGroups) {
      for (const item of g.items) {
        if (item.end ? location.pathname === item.to : location.pathname.startsWith(item.to)) {
          return item.label
        }
      }
    }
    return t.nav.dashboard
  }, [navGroups, location.pathname, t.access.cliAuth.title, t.nav.dashboard])

  const displayVersion = updateInfo?.current_version || overview?.version || 'dev'
  const hasUpdate = Boolean(updateInfo?.update_available)
  const botInitial = (overview?.bot_login || 'M').slice(0, 1).toUpperCase()
  const railCollapsed = !isDesktop || sidebarCollapsed

  useEffect(() => {
    document.title = `${currentPageLabel} — ${t.brand}`
  }, [currentPageLabel, t.brand])

  return (
    <TooltipProvider>
      <div className="h-dvh w-full overflow-hidden flex app-canvas-bg text-[var(--app-fg)]">
        {/* Tablet Persistent Icon-Rail (md..lg: 72px) & Desktop Collapsible Sidebar (lg+: 248px / 72px) */}
        <aside
          className={cn(
            'hidden md:flex flex-col shrink-0 border-r border-[var(--app-border)] bg-[var(--app-surface)] transition-[width] duration-200 ease-out z-20',
            railCollapsed ? 'w-[72px]' : 'w-[248px]',
          )}
        >
          <AppShellSidebarBrand
            collapsed={railCollapsed}
            brand={t.brand}
            dashboardLabel={t.nav.dashboard}
            displayVersion={displayVersion}
            hasUpdate={hasUpdate}
            latestTag={updateInfo?.latest_tag}
            updateTitle={t.update.title}
            checkNowLabel={t.update.checkNow}
            onOpenUpdateModal={() => setUpdateModalOpen(true)}
          />

          {/* Grouped Navigation */}
          <AppShellNav
            navGroups={navGroups}
            pathname={location.pathname}
            collapsed={railCollapsed}
            ariaLabel={t.nav.mainNavigation}
          />

          {/* Sidebar Footer: Bot & Live Mode Card */}
          <div className="p-3 border-t border-[var(--app-border)] shrink-0">
            {railCollapsed ? (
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
                <Tooltip
                  content={`${overview?.bot_login || 'bot'} · ${overview?.global_dry_run ? t.status.dryRun : t.status.live}`}
                >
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
              <AppShellBotCard
                botInitial={botInitial}
                botLogin={overview?.bot_login}
                dryRun={overview?.global_dry_run}
                labels={t.status}
                avatarClass="h-8 w-8"
                spacingClass="space-y-2.5"
              />
            )}
          </div>
        </aside>

        {/* Main Column */}
        <div className="flex-1 flex flex-col min-w-0 min-h-0">
          <AppShellHeader
            currentPageLabel={currentPageLabel}
            dryRun={overview?.global_dry_run}
            hasUpdate={hasUpdate}
            authRequired={authRequired}
            user={user}
            onOpenMobileMenu={() => setMobileMenuOpen(true)}
            onOpenUpdateModal={() => setUpdateModalOpen(true)}
            onOpenCommandPalette={() => setCommandOpen(true)}
            onLogout={handleLogout}
          />

          <WorkspaceTabBar allowedRouteIds={allowedRouteIds} liveQueueCount={liveQueueCount} />

          {/* Bounded Main Scroll Area */}
          <main className="flex-1 min-h-0 overflow-hidden flex flex-col">
            <AppScrollArea className="flex-1 min-h-0" viewportRef={mainScrollRef}>
              <div className="@container/main max-w-[92rem] w-full mx-auto px-3 sm:px-6 lg:px-8 py-4 sm:py-6">
                <Outlet />
              </div>
            </AppScrollArea>
          </main>

          <AppShellMobileBottomNav
            allowedRouteIds={allowedRouteIds}
            pathname={location.pathname}
            liveQueueCount={liveQueueCount}
            hasUpdate={hasUpdate}
            moreOpen={moreSheetOpen}
            onOpenMore={() => setMoreSheetOpen(true)}
          />
        </div>

        <AppShellMoreSheet
          open={moreSheetOpen}
          onOpenChange={setMoreSheetOpen}
          navGroups={navGroups}
          pathname={location.pathname}
          displayVersion={displayVersion}
          hasUpdate={hasUpdate}
          latestTag={updateInfo?.latest_tag}
          botInitial={botInitial}
          botLogin={overview?.bot_login}
          dryRun={overview?.global_dry_run}
          onOpenUpdateModal={() => setUpdateModalOpen(true)}
        />

        <AppShellMobileDrawer
          open={mobileMenuOpen}
          onOpenChange={setMobileMenuOpen}
          navGroups={navGroups}
          pathname={location.pathname}
          displayVersion={displayVersion}
          hasUpdate={hasUpdate}
          latestTag={updateInfo?.latest_tag}
          onOpenUpdateModal={() => setUpdateModalOpen(true)}
        />

        <UpdateDialog />
        <CommandPalette />
        <ToastBanner toast={toast} onDismiss={clearToast} />
      </div>
    </TooltipProvider>
  )
}
