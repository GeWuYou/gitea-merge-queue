import { NavLink } from 'react-router-dom'
import { LayoutGrid } from 'lucide-react'
import type { ConsoleRouteId } from '@/app/routeManifest'
import { cn } from '@/lib/utils'
import { getMessages } from '@/locales'
import { useUIStore } from '@/stores/uiStore'
import { CONSOLE_ROUTE_ICONS } from './AppShellSidebar'

export const MOBILE_PRIMARY_ROUTE_IDS: readonly ConsoleRouteId[] = ['dashboard', 'queues', 'repos', 'events']

export interface AppShellMobileBottomNavProps {
  allowedRouteIds: readonly ConsoleRouteId[]
  pathname: string
  liveQueueCount: number
  hasUpdate: boolean
  moreOpen: boolean
  onOpenMore: () => void
}

interface PrimaryTabMeta {
  id: ConsoleRouteId
  to: string
  end?: boolean
  label: string
}

export function AppShellMobileBottomNav({
  allowedRouteIds,
  pathname,
  liveQueueCount,
  hasUpdate,
  moreOpen,
  onOpenMore,
}: AppShellMobileBottomNavProps) {
  const locale = useUIStore((s) => s.locale)
  const t = getMessages(locale)
  const allowedSet = new Set(allowedRouteIds)

  const allPrimaryTabs: PrimaryTabMeta[] = [
    { id: 'dashboard', to: '/', end: true, label: t.nav.dashboard },
    { id: 'queues', to: '/queues', label: t.nav.tabQueues },
    { id: 'repos', to: '/repos', label: t.nav.tabRepos },
    { id: 'events', to: '/events', label: t.nav.tabEvents },
  ]
  const primaryTabs = allPrimaryTabs.filter((tab) => allowedSet.has(tab.id))

  const isOverflowRouteActive =
    pathname.startsWith('/policies') ||
    pathname.startsWith('/access') ||
    pathname.startsWith('/audit') ||
    pathname.startsWith('/settings')

  const moreActive = moreOpen || isOverflowRouteActive

  return (
    <nav
      aria-label={t.nav.mobileNavigation}
      data-testid="mobile-bottom-nav"
      className="md:hidden shrink-0 z-20 border-t border-[var(--app-border)] app-glass-header pb-[env(safe-area-inset-bottom)]"
    >
      <div
        className="grid h-[var(--app-mobile-nav-h)] px-1"
        style={{ gridTemplateColumns: `repeat(${primaryTabs.length + 1}, minmax(0, 1fr))` }}
      >
        {primaryTabs.map((tab) => {
          const Icon = CONSOLE_ROUTE_ICONS[tab.id]
          const active = tab.end ? pathname === tab.to : pathname === tab.to || pathname.startsWith(`${tab.to}/`)
          const showBadge = tab.id === 'queues' && liveQueueCount > 0

          return (
            <NavLink
              key={tab.id}
              to={tab.to}
              end={tab.end}
              data-mobile-nav={tab.id}
              data-active={active ? 'true' : 'false'}
              className={cn(
                'relative flex flex-col items-center justify-center gap-0.5 min-h-11 rounded-xl text-[11px] font-medium transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--app-ring)]',
                active ? 'text-[var(--app-primary-text)] font-semibold' : 'text-[var(--app-fg-muted)]',
              )}
            >
              <span
                className={cn(
                  'relative inline-flex h-7 w-12 items-center justify-center rounded-full transition-colors',
                  active && 'bg-[var(--app-primary-soft)]',
                )}
              >
                <Icon className="h-[18px] w-[18px] shrink-0" />
                {showBadge && (
                  <span
                    data-testid="mobile-nav-queues-badge"
                    className="absolute -top-0.5 right-1 inline-flex min-w-4 h-4 px-1 items-center justify-center rounded-full bg-[var(--app-primary)] text-[var(--app-on-primary)] text-[10px] font-semibold tabular-nums leading-none"
                  >
                    {liveQueueCount > 99 ? '99+' : liveQueueCount}
                  </span>
                )}
              </span>
              <span className="truncate max-w-full px-1 leading-tight">{tab.label}</span>
            </NavLink>
          )
        })}

        <button
          type="button"
          data-testid="mobile-nav-more-btn"
          data-active={moreActive ? 'true' : 'false'}
          aria-expanded={moreOpen}
          aria-haspopup="dialog"
          onClick={onOpenMore}
          className={cn(
            'relative flex flex-col items-center justify-center gap-0.5 min-h-11 rounded-xl text-[11px] font-medium transition-colors cursor-pointer focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--app-ring)]',
            moreActive ? 'text-[var(--app-primary-text)] font-semibold' : 'text-[var(--app-fg-muted)]',
          )}
        >
          <span
            className={cn(
              'relative inline-flex h-7 w-12 items-center justify-center rounded-full transition-colors',
              moreActive && 'bg-[var(--app-primary-soft)]',
            )}
          >
            <LayoutGrid className="h-[18px] w-[18px] shrink-0" />
            {(hasUpdate || isOverflowRouteActive) && (
              <span className="absolute top-0.5 right-2.5 h-2 w-2 rounded-full bg-[var(--app-primary)]" />
            )}
          </span>
          <span className="truncate max-w-full px-1 leading-tight">{t.nav.more}</span>
        </button>
      </div>
    </nav>
  )
}
