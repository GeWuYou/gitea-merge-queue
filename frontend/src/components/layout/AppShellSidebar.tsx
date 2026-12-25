import type { ComponentType, ReactNode } from 'react'
import { Link, NavLink } from 'react-router-dom'
import {
  ArrowUpCircle,
  FolderGit2,
  GitMerge,
  KeyRound,
  LayoutDashboard,
  ScrollText,
  Settings,
  ShieldCheck,
  Sliders,
} from 'lucide-react'
import type { ConsoleRouteId } from '@/app/routeManifest'
import { BrandMark } from '@/components/branding/BrandMark'
import { Badge } from '@/components/ui/badge'
import { AppScrollArea, Tooltip } from '@/components/ui/controls'
import { cn } from '@/lib/utils'

export const CONSOLE_ROUTE_ICONS: Record<ConsoleRouteId, ComponentType<{ className?: string }>> = {
  dashboard: LayoutDashboard,
  queues: GitMerge,
  repos: FolderGit2,
  policies: Sliders,
  events: ScrollText,
  access: KeyRound,
  audit: ShieldCheck,
  settings: Settings,
}

interface ShellNavItem {
  id: ConsoleRouteId
  to: string
  label: string
  icon: ComponentType<{ className?: string }>
  end: boolean
  badge: number
}

export interface ShellNavGroup {
  title: string
  items: ShellNavItem[]
}

export function AppShellNav({
  navGroups,
  pathname,
  collapsed,
  ariaLabel,
  onNavigate,
  itemHeightClass = 'h-10',
}: {
  navGroups: readonly ShellNavGroup[]
  pathname: string
  collapsed: boolean
  ariaLabel: string
  onNavigate?: () => void
  itemHeightClass?: string
}) {
  return (
    <AppScrollArea className="flex-1 min-h-0">
      <nav className="px-2.5 py-3 space-y-5" aria-label={ariaLabel}>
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
              const isActive = item.end ? pathname === item.to : pathname.startsWith(item.to)
              return (
                <Tooltip key={item.to} content={item.label} disabled={!collapsed}>
                  <NavLink
                    to={item.to}
                    end={item.end}
                    onClick={onNavigate}
                    aria-label={collapsed ? item.label : undefined}
                    data-active={isActive ? 'true' : 'false'}
                    className={cn(
                      'app-rail-indicator relative flex items-center rounded-xl text-sm font-medium transition-colors',
                      collapsed ? 'justify-center h-11 w-11 mx-auto' : cn('gap-3 px-3.5', itemHeightClass),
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
    </AppScrollArea>
  )
}

export function AppShellBotCard({
  botInitial,
  botLogin,
  dryRun,
  labels,
  avatarClass,
  spacingClass,
  footerRight,
}: {
  botInitial: string
  botLogin?: string
  dryRun?: boolean
  labels: { bot: string; dryRun: string; live: string }
  avatarClass: string
  spacingClass: string
  footerRight?: ReactNode
}) {
  return (
    <div
      className={cn('rounded-xl border border-[var(--app-border)] bg-[var(--app-surface-muted)]/60 p-3', spacingClass)}
    >
      <div className="flex items-center gap-2.5 min-w-0">
        <span
          className={cn(
            avatarClass,
            'shrink-0 rounded-lg bg-[var(--app-primary-soft)] border border-[var(--app-primary-border)] text-[var(--app-primary-text)] font-mono text-xs font-bold flex items-center justify-center',
          )}
        >
          {botInitial}
        </span>
        <div className="min-w-0 flex-1">
          <div className="text-[11px] text-[var(--app-fg-faint)] leading-none">{labels.bot}</div>
          <div className="text-xs font-mono font-semibold text-[var(--app-fg)] truncate mt-1">{botLogin || '—'}</div>
        </div>
      </div>
      <div className="flex items-center justify-between pt-2 border-t border-[var(--app-border)]/70">
        {dryRun ? (
          <Badge variant="warning" dot>
            {labels.dryRun}
          </Badge>
        ) : (
          <Badge variant="success" dot pulse>
            {labels.live}
          </Badge>
        )}
        {footerRight}
      </div>
    </div>
  )
}

export function AppShellSidebarBrand({
  collapsed,
  brand,
  dashboardLabel,
  displayVersion,
  hasUpdate,
  latestTag,
  updateTitle,
  checkNowLabel,
  onOpenUpdateModal,
}: {
  collapsed: boolean
  brand: string
  dashboardLabel: string
  displayVersion: string
  hasUpdate: boolean
  latestTag?: string
  updateTitle: string
  checkNowLabel: string
  onOpenUpdateModal: () => void
}) {
  return (
    <div
      className={cn(
        'h-16 border-b border-[var(--app-border)] flex items-center shrink-0',
        collapsed ? 'justify-center px-2' : 'px-4 gap-3',
      )}
    >
      {collapsed ? (
        <Tooltip content={`${brand} · ${dashboardLabel}`}>
          <Link
            to="/"
            aria-label={`${brand} - ${dashboardLabel}`}
            className="group relative flex items-center justify-center rounded-xl p-1.5 hover:bg-[var(--app-surface-muted)] transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--app-ring)]"
          >
            <BrandMark className="h-9 w-9 rounded-[10px] shadow-2xs group-hover:scale-[1.04] transition-transform" />
          </Link>
        </Tooltip>
      ) : (
        <div className="flex items-center gap-3 w-full min-w-0">
          <Link
            to="/"
            aria-label={`${brand} - ${dashboardLabel}`}
            className="group relative h-9 w-9 shrink-0 rounded-[10px] focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--app-ring)]"
          >
            <BrandMark className="h-9 w-9 rounded-[10px] shadow-2xs group-hover:scale-[1.04] transition-transform" />
          </Link>
          <div className="min-w-0 flex-1">
            <Link
              to="/"
              className="flex items-center min-h-6 text-sm font-semibold tracking-tight text-[var(--app-fg)] hover:text-[var(--app-primary-text)] truncate leading-tight transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--app-ring)] rounded"
            >
              {brand}
            </Link>
            <button
              type="button"
              onClick={onOpenUpdateModal}
              aria-label={updateTitle}
              className="inline-flex items-center gap-1.5 min-h-6 max-w-full rounded-md px-1 -ml-1 text-left hover:bg-[var(--app-surface-muted)] transition-colors cursor-pointer focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--app-ring)]"
            >
              <span className="text-[11px] font-mono text-[var(--app-fg-muted)] truncate">{displayVersion}</span>
              {hasUpdate ? (
                <span className="inline-flex items-center gap-1 rounded-full bg-[var(--app-primary-soft-strong)] text-[var(--app-primary-text)] border border-[var(--app-primary-border)] px-1.5 py-px text-[10px] font-semibold">
                  <ArrowUpCircle className="h-2.5 w-2.5" />
                  {latestTag}
                </span>
              ) : (
                <span className="text-[10px] text-[var(--app-fg-faint)] hover:text-[var(--app-primary-text)] transition-colors">
                  · {checkNowLabel}
                </span>
              )}
            </button>
          </div>
        </div>
      )}
    </div>
  )
}
