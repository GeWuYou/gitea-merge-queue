import { afterEach, beforeEach, describe, expect, it } from 'vitest'
import { MemoryRouter, Route, Routes, useLocation, useNavigate } from 'react-router-dom'
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import type { ConsoleRouteId } from '@/app/routeManifest'
import { useUIStore } from '@/stores/uiStore'
import { useWorkspaceTabsStore } from '@/stores/workspaceTabsStore'
import { WorkspaceTabBar } from './WorkspaceTabBar'

const ALL_ROUTES: ConsoleRouteId[] = [
  'dashboard',
  'queues',
  'repos',
  'policies',
  'events',
  'access',
  'audit',
  'settings',
]

function Harness({
  allowedRouteIds = ALL_ROUTES,
  liveQueueCount = 0,
}: {
  allowedRouteIds?: readonly ConsoleRouteId[]
  liveQueueCount?: number
}) {
  const location = useLocation()
  const navigate = useNavigate()

  return (
    <div>
      <WorkspaceTabBar allowedRouteIds={allowedRouteIds} liveQueueCount={liveQueueCount} />
      <div data-testid="location">{`${location.pathname}${location.search}`}</div>
      <button type="button" onClick={() => navigate('/queues?tab=history')}>
        go-queues-history
      </button>
      <button type="button" onClick={() => navigate('/repos')}>
        go-repos
      </button>
      <button type="button" onClick={() => navigate('/audit')}>
        go-audit
      </button>
      <button type="button" onClick={() => navigate('/auth/cli?req=123')}>
        go-ceremony
      </button>
      <input aria-label="test-input" />
    </div>
  )
}

function renderTabs(initialEntries: string[] = ['/'], allowedRouteIds: readonly ConsoleRouteId[] = ALL_ROUTES) {
  return render(
    <MemoryRouter initialEntries={initialEntries}>
      <Routes>
        <Route path="*" element={<Harness allowedRouteIds={allowedRouteIds} liveQueueCount={3} />} />
      </Routes>
    </MemoryRouter>,
  )
}

describe('WorkspaceTabBar & workspaceTabsStore', () => {
  beforeEach(() => {
    window.sessionStorage.clear()
    window.localStorage.clear()
    useUIStore.getState().setLocale('en')
    useUIStore.getState().setPageTabsEnabled(true)
    useWorkspaceTabsStore.setState({
      tabs: [{ id: 'dashboard', pathname: '/', search: '', pinned: true }],
    })
  })

  afterEach(() => {
    cleanup()
    window.sessionStorage.clear()
    window.localStorage.clear()
  })

  it('defaults pageTabsEnabled to true and pins Dashboard as non-closable index 0', () => {
    expect(useUIStore.getState().pageTabsEnabled).toBe(true)
    renderTabs(['/'])

    const homeTab = screen.getByRole('button', { name: /Dashboard/i })
    expect(homeTab).toHaveAttribute('aria-current', 'page')
    expect(screen.queryByRole('button', { name: /Close Dashboard tab/i })).not.toBeInTheDocument()
  })

  it('opens visited routes with query strings, ignores ceremony routes, and switches back preserving search', () => {
    const { container } = renderTabs(['/'])

    fireEvent.click(screen.getByText('go-queues-history'))
    expect(screen.getByRole('button', { name: /^Live Queues/i })).toHaveAttribute('aria-current', 'page')
    expect(screen.getByText('3')).toBeInTheDocument()

    fireEvent.click(screen.getByText('go-repos'))
    expect(screen.getByRole('button', { name: /^Repositories$/i })).toHaveAttribute('aria-current', 'page')

    // Ceremony routes must not open workspace tabs.
    fireEvent.click(screen.getByText('go-ceremony'))
    expect(container.querySelectorAll('[data-workspace-tab]')).toHaveLength(3)

    // Clicking the Live Queues tab restores its saved ?tab=history query string.
    fireEvent.click(screen.getByRole('button', { name: /^Live Queues/i }))
    expect(screen.getByTestId('location')).toHaveTextContent('/queues?tab=history')
  })

  it('closes active tab via sibling close button or middle click and navigates to neighbor', () => {
    const { container } = renderTabs(['/'])

    fireEvent.click(screen.getByText('go-queues-history'))
    fireEvent.click(screen.getByText('go-repos'))
    expect(container.querySelectorAll('[data-workspace-tab]')).toHaveLength(3)

    // Close active Repositories tab -> falls back to neighbor Live Queues.
    fireEvent.click(screen.getByRole('button', { name: 'Close Repositories tab' }))
    expect(container.querySelectorAll('[data-workspace-tab]')).toHaveLength(2)
    expect(screen.getByTestId('location')).toHaveTextContent('/queues?tab=history')

    // Middle-click Live Queues wrapper closes it and navigates to Dashboard.
    const queuesTab = screen.getByRole('button', { name: /^Live Queues/i })
    fireEvent(queuesTab.parentElement as HTMLElement, new MouseEvent('auxclick', { bubbles: true, button: 1 }))
    expect(container.querySelectorAll('[data-workspace-tab]')).toHaveLength(1)
    expect(screen.getByTestId('location')).toHaveTextContent('/')
  })

  it('prunes unauthorized routes via reconcileTabs and supports keyboard shortcuts except in inputs', () => {
    const { rerender } = renderTabs(['/'])

    fireEvent.click(screen.getByText('go-queues-history'))
    fireEvent.click(screen.getByText('go-audit'))
    expect(screen.getByRole('button', { name: /^Security Audit$/i })).toBeInTheDocument()

    // Role downgrade removes admin-only audit route.
    rerender(
      <MemoryRouter initialEntries={['/audit']}>
        <Routes>
          <Route path="*" element={<Harness allowedRouteIds={['dashboard', 'queues']} liveQueueCount={3} />} />
        </Routes>
      </MemoryRouter>,
    )
    expect(screen.queryByRole('button', { name: /^Security Audit$/i })).not.toBeInTheDocument()

    // Alt+Digit1 switches to tab 0 (Dashboard).
    fireEvent.keyDown(window, { altKey: true, code: 'Digit1' })
    expect(screen.getByTestId('location')).toHaveTextContent('/')

    // Alt+Digit2 switches to tab 1 (Live Queues).
    fireEvent.keyDown(window, { altKey: true, code: 'Digit2' })
    expect(screen.getByTestId('location')).toHaveTextContent('/queues?tab=history')

    // Shortcut ignored while focused inside an input.
    const input = screen.getByLabelText('test-input')
    fireEvent.keyDown(input, { altKey: true, shiftKey: true, code: 'KeyW' })
    expect(screen.getByRole('button', { name: /^Live Queues/i })).toBeInTheDocument()

    // Alt+Shift+W closes active non-pinned tab when focus is not editable.
    fireEvent.keyDown(window, { altKey: true, shiftKey: true, code: 'KeyW' })
    expect(screen.queryByRole('button', { name: /^Live Queues/i })).not.toBeInTheDocument()
    expect(screen.getByTestId('location')).toHaveTextContent('/')
  })

  it('supports Close Others, Close Right, and Close All from actions menu and hides when toggled off', async () => {
    const { container } = renderTabs(['/'])

    fireEvent.click(screen.getByText('go-queues-history'))
    fireEvent.click(screen.getByText('go-repos'))
    fireEvent.click(screen.getByText('go-audit'))
    expect(container.querySelectorAll('[data-workspace-tab]')).toHaveLength(4)

    // Activate Repositories (index 2) and close right (removes Security Audit).
    fireEvent.click(screen.getByRole('button', { name: /^Repositories$/i }))
    const actionsBtn = screen.getByRole('button', { name: 'Tab bar actions' })
    fireEvent.pointerDown(actionsBtn)
    fireEvent.click(actionsBtn)
    fireEvent.click(await screen.findByRole('menuitem', { name: 'Close tabs to the right' }))
    expect(container.querySelectorAll('[data-workspace-tab]')).toHaveLength(3)
    expect(screen.queryByRole('button', { name: /^Security Audit$/i })).not.toBeInTheDocument()

    // Close Others keeps Dashboard + Repositories.
    fireEvent.pointerDown(actionsBtn)
    fireEvent.click(actionsBtn)
    fireEvent.click(await screen.findByRole('menuitem', { name: 'Close other tabs' }))
    expect(container.querySelectorAll('[data-workspace-tab]')).toHaveLength(2)
    expect(screen.queryByRole('button', { name: /^Live Queues/i })).not.toBeInTheDocument()

    // Close All leaves only pinned Dashboard and navigates home.
    fireEvent.pointerDown(actionsBtn)
    fireEvent.click(actionsBtn)
    fireEvent.click(await screen.findByRole('menuitem', { name: 'Close all tabs' }))
    expect(container.querySelectorAll('[data-workspace-tab]')).toHaveLength(1)
    expect(screen.getByTestId('location')).toHaveTextContent('/')

    // Toggling pageTabsEnabled off hides the bar.
    useUIStore.getState().setPageTabsEnabled(false)
    await waitFor(() => {
      expect(screen.queryByTestId('workspace-tab-bar')).not.toBeInTheDocument()
    })
  })
})
