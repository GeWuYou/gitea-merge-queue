import { useCallback, useEffect, useRef } from 'react'
import { useLocation, useNavigate } from 'react-router-dom'
import { ChevronDown, Pin, X } from 'lucide-react'
import type { ConsoleRouteId } from '@/app/routeManifest'
import { Button } from '@/components/ui/button'
import { AppScrollArea } from '@/components/ui/controls'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { cn } from '@/lib/utils'
import { getMessages } from '@/locales'
import { useUIStore } from '@/stores/uiStore'
import { matchConsoleRoute, useWorkspaceTabsStore, type WorkspaceTab } from '@/stores/workspaceTabsStore'
import { CONSOLE_ROUTE_ICONS } from './AppShellSidebar'

export interface WorkspaceTabBarProps {
  allowedRouteIds: readonly ConsoleRouteId[]
  liveQueueCount: number
}

function isEditableTarget(target: EventTarget | null): boolean {
  if (!(target instanceof HTMLElement)) return false
  const tag = target.tagName
  if (tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT') return true
  if (target.isContentEditable) return true
  return Boolean(target.closest('[contenteditable="true"]'))
}

function tabUrl(tab: WorkspaceTab): string {
  return `${tab.pathname}${tab.search}`
}

export function WorkspaceTabBar({ allowedRouteIds, liveQueueCount }: WorkspaceTabBarProps) {
  const { locale, pageTabsEnabled } = useUIStore()
  const { tabs, openOrUpdateTab, closeTab, closeOtherTabs, closeRightTabs, closeAllClosableTabs, reconcileTabs } =
    useWorkspaceTabsStore()
  const t = getMessages(locale)
  const location = useLocation()
  const navigate = useNavigate()
  const activeTabRef = useRef<HTMLDivElement | null>(null)

  const matchedRoute = matchConsoleRoute(location.pathname)
  const activeRouteId = matchedRoute?.id ?? null

  useEffect(() => {
    reconcileTabs(allowedRouteIds)
  }, [allowedRouteIds, reconcileTabs])

  useEffect(() => {
    if (!matchedRoute) return
    if (!allowedRouteIds.includes(matchedRoute.id)) return
    openOrUpdateTab(matchedRoute.id, location.pathname, location.search)
  }, [matchedRoute, allowedRouteIds, location.pathname, location.search, openOrUpdateTab])

  useEffect(() => {
    if (!pageTabsEnabled || !activeRouteId) return
    activeTabRef.current?.scrollIntoView?.({ block: 'nearest', inline: 'nearest' })
  }, [pageTabsEnabled, activeRouteId])

  const handleCloseTab = useCallback(
    (id: ConsoleRouteId) => {
      const fallback = closeTab(id)
      if (fallback && activeRouteId === id) {
        navigate(tabUrl(fallback))
      }
    },
    [closeTab, activeRouteId, navigate],
  )

  useEffect(() => {
    if (!pageTabsEnabled) return
    function onKeyDown(e: KeyboardEvent) {
      if (isEditableTarget(e.target)) return
      if (e.altKey && !e.ctrlKey && !e.metaKey && !e.shiftKey && /^Digit[1-8]$/.test(e.code)) {
        const index = Number(e.code.slice(5)) - 1
        const targetTab = tabs[index]
        if (targetTab) {
          e.preventDefault()
          navigate(tabUrl(targetTab))
        }
        return
      }
      if (e.altKey && e.shiftKey && !e.ctrlKey && !e.metaKey && e.code === 'KeyW') {
        if (!activeRouteId) return
        const current = tabs.find((tab) => tab.id === activeRouteId)
        if (current && !current.pinned) {
          e.preventDefault()
          handleCloseTab(current.id)
        }
      }
    }
    window.addEventListener('keydown', onKeyDown)
    return () => window.removeEventListener('keydown', onKeyDown)
  }, [pageTabsEnabled, tabs, activeRouteId, navigate, handleCloseTab])

  if (!pageTabsEnabled) return null

  const activeIdx = activeRouteId ? tabs.findIndex((tab) => tab.id === activeRouteId) : -1
  const activeTab = activeIdx >= 0 ? tabs[activeIdx] : null
  const canCloseCurrent = Boolean(activeTab && !activeTab.pinned)
  const canCloseOthers = tabs.some((tab) => !tab.pinned && tab.id !== activeRouteId)
  const canCloseRight = activeIdx >= 0 && tabs.slice(activeIdx + 1).some((tab) => !tab.pinned)
  const canCloseAll = tabs.some((tab) => !tab.pinned)

  return (
    <div
      data-testid="workspace-tab-bar"
      className="hidden lg:flex h-10 shrink-0 items-center border-b border-[var(--app-border)] bg-[var(--app-surface)]/85 backdrop-blur-sm px-3 lg:px-4 gap-2"
    >
      <AppScrollArea orientation="horizontal" hideScrollbar className="min-w-0 flex-1 app-edge-fade-x">
        <nav aria-label={t.workspaceTabs.ariaLabel} className="flex items-center gap-1 pr-4 py-1">
          {tabs.map((tab) => {
            const active = tab.id === activeRouteId
            const Icon = CONSOLE_ROUTE_ICONS[tab.id]
            const label = t.nav[tab.id]
            return (
              <div
                key={tab.id}
                ref={active ? activeTabRef : undefined}
                data-workspace-tab={tab.id}
                data-active={active ? 'true' : 'false'}
                onAuxClick={(e) => {
                  if (e.button === 1 && !tab.pinned) {
                    e.preventDefault()
                    handleCloseTab(tab.id)
                  }
                }}
                className={cn(
                  'group inline-flex items-center gap-0.5 rounded-lg border transition-colors shrink-0 h-8',
                  active
                    ? 'border-[var(--app-primary-border)] bg-[var(--app-primary-soft)] text-[var(--app-primary-text)] shadow-2xs'
                    : 'border-transparent text-[var(--app-fg-muted)] hover:bg-[var(--app-surface-muted)] hover:text-[var(--app-fg)]',
                )}
              >
                <button
                  type="button"
                  aria-current={active ? 'page' : undefined}
                  onClick={() => navigate(tabUrl(tab))}
                  className={cn(
                    'inline-flex items-center gap-1.5 h-full text-xs font-medium whitespace-nowrap cursor-pointer focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--app-ring)] rounded-lg',
                    tab.pinned ? 'px-2.5' : 'pl-2.5 pr-1',
                  )}
                >
                  <Icon className="h-3.5 w-3.5 shrink-0" />
                  <span>{label}</span>
                  {tab.pinned && <Pin className="h-2.5 w-2.5 shrink-0 opacity-60" aria-hidden="true" />}
                  {tab.id === 'queues' && liveQueueCount > 0 && (
                    <span className="inline-flex min-w-4 h-4 px-1 items-center justify-center rounded-full bg-[var(--app-primary-soft-strong)] text-[var(--app-primary-text)] border border-[var(--app-primary-border)] text-[10px] font-semibold tabular-nums">
                      {liveQueueCount}
                    </span>
                  )}
                </button>
                {!tab.pinned && (
                  <button
                    type="button"
                    aria-label={t.workspaceTabs.closeTab.replace('{label}', label)}
                    onClick={() => handleCloseTab(tab.id)}
                    className={cn(
                      'inline-flex h-6 w-6 mr-0.5 items-center justify-center rounded-md transition-colors cursor-pointer focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--app-ring)]',
                      active
                        ? 'text-[var(--app-primary-text)]/80 hover:bg-[var(--app-primary-soft-strong)] hover:text-[var(--app-primary-text)]'
                        : 'text-[var(--app-fg-faint)] hover:bg-[var(--app-surface-hover)] hover:text-[var(--app-fg)]',
                    )}
                  >
                    <X className="h-3 w-3" />
                  </button>
                )}
              </div>
            )
          })}
        </nav>
      </AppScrollArea>

      <DropdownMenu>
        <DropdownMenuTrigger asChild>
          <Button
            type="button"
            variant="ghost"
            size="iconSm"
            className="h-7 w-7 shrink-0"
            aria-label={t.workspaceTabs.actionsMenu}
          >
            <ChevronDown className="h-3.5 w-3.5" />
          </Button>
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end" className="min-w-[11rem]">
          <DropdownMenuItem
            disabled={!canCloseCurrent}
            onSelect={() => {
              if (activeTab && !activeTab.pinned) handleCloseTab(activeTab.id)
            }}
          >
            {t.workspaceTabs.closeCurrent}
          </DropdownMenuItem>
          <DropdownMenuItem
            disabled={!canCloseOthers}
            onSelect={() => {
              if (activeRouteId) closeOtherTabs(activeRouteId)
            }}
          >
            {t.workspaceTabs.closeOthers}
          </DropdownMenuItem>
          <DropdownMenuItem
            disabled={!canCloseRight}
            onSelect={() => {
              if (activeRouteId) closeRightTabs(activeRouteId)
            }}
          >
            {t.workspaceTabs.closeRight}
          </DropdownMenuItem>
          <DropdownMenuSeparator />
          <DropdownMenuItem
            disabled={!canCloseAll}
            onSelect={() => {
              const home = closeAllClosableTabs()
              if (activeRouteId && activeRouteId !== home.id) {
                navigate(tabUrl(home))
              }
            }}
          >
            {t.workspaceTabs.closeAll}
          </DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>
    </div>
  )
}
