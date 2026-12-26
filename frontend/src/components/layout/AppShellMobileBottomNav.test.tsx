import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { MemoryRouter, Route, Routes, useLocation } from 'react-router-dom'
import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import { useState } from 'react'
import { CONSOLE_ROUTES, type ConsoleRouteId } from '@/app/routeManifest'
import { getMessages } from '@/locales'
import { useUIStore } from '@/stores/uiStore'
import { AppShellMobileBottomNav } from './AppShellMobileBottomNav'
import { AppShellMoreSheet } from './AppShellMoreSheet'
import { CONSOLE_ROUTE_ICONS, type ShellNavGroup } from './AppShellSidebar'

const ALL_ROUTES: ConsoleRouteId[] = CONSOLE_ROUTES.map((r) => r.id)

function Harness({
  allowedRouteIds = ALL_ROUTES,
  liveQueueCount = 2,
  hasUpdate = false,
  onOpenUpdateModal = vi.fn(),
}: {
  allowedRouteIds?: readonly ConsoleRouteId[]
  liveQueueCount?: number
  hasUpdate?: boolean
  onOpenUpdateModal?: () => void
}) {
  const locale = useUIStore((s) => s.locale)
  const t = getMessages(locale)
  const location = useLocation()
  const [moreOpen, setMoreOpen] = useState(false)

  const allowedSet = new Set(allowedRouteIds)
  const visible = CONSOLE_ROUTES.filter((r) => allowedSet.has(r.id)).map((route) => ({
    id: route.id,
    to: route.path,
    label: t.nav[route.navKey],
    icon: CONSOLE_ROUTE_ICONS[route.id],
    end: Boolean(route.exact),
    badge: route.id === 'queues' ? liveQueueCount : 0,
    group: route.group,
  }))
  const navGroups: ShellNavGroup[] = [
    { title: t.nav.groupOps, items: visible.filter((item) => item.group === 'ops') },
    { title: t.nav.groupGov, items: visible.filter((item) => item.group === 'gov') },
  ]

  return (
    <div>
      <div data-testid="loc">{location.pathname}</div>
      <AppShellMobileBottomNav
        allowedRouteIds={allowedRouteIds}
        pathname={location.pathname}
        liveQueueCount={liveQueueCount}
        hasUpdate={hasUpdate}
        moreOpen={moreOpen}
        onOpenMore={() => setMoreOpen(true)}
      />
      <AppShellMoreSheet
        open={moreOpen}
        onOpenChange={setMoreOpen}
        navGroups={navGroups}
        pathname={location.pathname}
        displayVersion="v0.19.0"
        hasUpdate={hasUpdate}
        latestTag={hasUpdate ? 'v0.20.0' : undefined}
        botInitial="M"
        botLogin="merge-queue-bot"
        dryRun={false}
        onOpenUpdateModal={onOpenUpdateModal}
      />
    </div>
  )
}

function renderHarness(initialPath = '/', props: Parameters<typeof Harness>[0] = {}) {
  return render(
    <MemoryRouter initialEntries={[initialPath]}>
      <Routes>
        <Route path="*" element={<Harness {...props} />} />
      </Routes>
    </MemoryRouter>,
  )
}

describe('AppShellMobileBottomNav & AppShellMoreSheet', () => {
  beforeEach(() => {
    useUIStore.getState().setLocale('zh-CN')
    useUIStore.getState().setTheme('light')
    useUIStore.getState().setAccent('cobalt')
  })

  afterEach(() => {
    cleanup()
  })

  it('renders 4 primary bottom tabs with live queue badge and highlights More on overflow routes', () => {
    renderHarness('/policies', { liveQueueCount: 4 })

    expect(screen.getByTestId('mobile-bottom-nav')).toBeInTheDocument()
    expect(screen.getByTestId('mobile-nav-queues-badge')).toHaveTextContent('4')
    expect(screen.getByTestId('mobile-nav-more-btn')).toHaveAttribute('data-active', 'true')
  })

  it('opens compact More bottom sheet with overflow routes, inline preferences, bot status, and update trigger', () => {
    const onOpenUpdateModal = vi.fn()
    renderHarness('/', { hasUpdate: true, onOpenUpdateModal })

    fireEvent.click(screen.getByTestId('mobile-nav-more-btn'))
    const sheet = screen.getByTestId('mobile-more-sheet')
    expect(sheet).toBeVisible()
    expect(screen.getByRole('link', { name: '动态策略与池' })).toBeVisible()
    expect(screen.getByRole('link', { name: '系统设置' })).toBeVisible()
    expect(screen.getByRole('group', { name: '主题配色' })).toBeVisible()
    expect(screen.getByRole('group', { name: '切换语言' })).toBeVisible()
    expect(screen.getByText('merge-queue-bot')).toBeVisible()

    // Clicking an overflow route navigates and closes the sheet.
    fireEvent.click(screen.getByRole('link', { name: '动态策略与池' }))
    expect(screen.getByTestId('loc')).toHaveTextContent('/policies')
    expect(screen.queryByTestId('mobile-more-sheet')).not.toBeInTheDocument()

    // Re-open and trigger version/update dialog.
    fireEvent.click(screen.getByTestId('mobile-nav-more-btn'))
    fireEvent.click(screen.getByRole('button', { name: /系统版本与自动更新/ }))
    expect(onOpenUpdateModal).toHaveBeenCalledTimes(1)
  })
})
