import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { MemoryRouter, useLocation } from 'react-router-dom'
import { UserAvatar } from '@/components/ui/UserAvatar'
import { UserAccountMenu } from './UserAccountMenu'
import { useUIStore } from '@/stores/uiStore'
import type { UserProfile } from '@/api/client'

function LocationProbe() {
  const loc = useLocation()
  return <div data-testid="loc">{`${loc.pathname}${loc.search}`}</div>
}

const sampleUser: UserProfile = {
  id: '0195b4e2-3d9a-7000-8000-000000000001',
  username: 'gewuyou',
  display_name: 'Ge WuYou',
  avatar_url: 'https://example.com/avatar.png',
  source: 'gitea_oauth',
  role: 'admin',
  disabled: false,
  created_at: '2026-01-01T00:00:00Z',
}

describe('UserAvatar & UserAccountMenu', () => {
  beforeEach(() => {
    useUIStore.getState().setLocale('en')
  })

  afterEach(() => {
    cleanup()
    vi.restoreAllMocks()
  })

  it('falls back to initials when avatar image errors and resets error when avatarUrl changes', () => {
    const { rerender, container } = render(
      <UserAvatar avatarUrl="https://example.com/broken.png" displayName="Ge WuYou" username="gewuyou" size="md" />,
    )

    const img = container.querySelector('img')
    expect(img).not.toBeNull()
    fireEvent.error(img!)

    expect(container.querySelector('img')).toBeNull()
    expect(screen.getByText('GW')).toBeInTheDocument()

    // Changing avatarUrl resets error state and attempts loading the new URL.
    rerender(
      <UserAvatar avatarUrl="https://example.com/fresh.png" displayName="Ge WuYou" username="gewuyou" size="md" />,
    )
    const freshImg = container.querySelector('img')
    expect(freshImg).not.toBeNull()
    expect(freshImg?.getAttribute('src')).toBe('https://example.com/fresh.png')
  })

  it('renders account menu identity header, quick navigation links, and destructive sign out', async () => {
    const onLogout = vi.fn()
    render(
      <MemoryRouter initialEntries={['/']}>
        <UserAccountMenu user={sampleUser} onLogout={onLogout} />
        <LocationProbe />
      </MemoryRouter>,
    )

    const trigger = screen.getByRole('button', { name: 'Account menu' })
    expect(trigger).toHaveTextContent('Ge WuYou')

    fireEvent.pointerDown(trigger)
    fireEvent.click(trigger)

    await waitFor(() => {
      expect(screen.getByText('@gewuyou')).toBeInTheDocument()
      expect(screen.getByText('Admin')).toBeInTheDocument()
      expect(screen.getByText('Gitea OAuth2')).toBeInTheDocument()
    })

    // Navigate via quick link to passkeys tab
    const passkeysItem = screen.getByRole('menuitem', { name: 'Passkeys' })
    fireEvent.click(passkeysItem)
    await waitFor(() => {
      expect(screen.getByTestId('loc')).toHaveTextContent('/access?tab=passkeys')
    })

    // Re-open menu and trigger Sign Out
    fireEvent.pointerDown(trigger)
    fireEvent.click(trigger)
    const signOutItem = await screen.findByRole('menuitem', { name: 'Sign Out' })
    fireEvent.click(signOutItem)
    expect(onLogout).toHaveBeenCalledTimes(1)
  })
})
