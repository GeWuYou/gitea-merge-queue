import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { MemoryRouter } from 'react-router-dom'
import { api } from '@/api/client'
import { useUIStore } from '@/stores/uiStore'
import { AccessControlPage } from './AccessControlPage'

describe('AccessControlPage PR 6 token allowed_repos and rotation', () => {
  beforeEach(() => {
    window.localStorage.clear()
    useUIStore.getState().setLocale('en')
    vi.spyOn(api, 'getAuthStatus').mockResolvedValue({
      auth_required: true,
      authenticated: true,
      user: {
        id: '0195b4e2-3d9a-7000-8000-000000000001',
        username: 'admin',
        display_name: 'Admin',
        role: 'admin',
        source: 'gitea_oauth',
        disabled: false,
        created_at: '2026-01-01T00:00:00Z',
      },
      capabilities: ['dashboard.read', 'users.manage'],
    })
    vi.spyOn(api, 'listUsers').mockResolvedValue({ users: [] })
    vi.spyOn(api, 'listAuthSessions').mockResolvedValue({ sessions: [] })
    vi.spyOn(api, 'listPasskeys').mockResolvedValue({ passkeys: [] })
    vi.spyOn(api, 'listAPITokens').mockResolvedValue({
      tokens: [
        {
          id: '0195b4e2-3d9a-7000-8000-000000000099',
          name: 'scoped-bot',
          user_id: '0195b4e2-3d9a-7000-8000-000000000001',
          username: 'admin',
          role: 'operator',
          scopes: ['queues.read', 'queues.operate'],
          allowed_repos: ['org/*', 'acme/api'],
          token_prefix: 'mrk_scoped',
          created_at: '2026-12-20T00:00:00Z',
        },
      ],
    })
  })

  afterEach(() => {
    cleanup()
    vi.restoreAllMocks()
  })

  it('creates an API token with allowed_repos, renders badges, and rotates an active token', async () => {
    const createSpy = vi.spyOn(api, 'createAPIToken').mockResolvedValue({
      plain_token: 'mrk_created_secret_123',
      token: {
        id: '0195b4e2-3d9a-7000-8000-000000000100',
        name: 'ci-scoped',
        user_id: '0195b4e2-3d9a-7000-8000-000000000001',
        username: 'admin',
        role: 'viewer',
        scopes: [],
        allowed_repos: ['org/*', 'acme/api'],
        token_prefix: 'mrk_creat',
        created_at: '2026-12-25T00:00:00Z',
      },
    })
    const rotateSpy = vi.spyOn(api, 'rotateAPIToken').mockResolvedValue({
      plain_token: 'mrk_rotated_secret_456',
      token: {
        id: '0195b4e2-3d9a-7000-8000-000000000101',
        name: 'scoped-bot',
        user_id: '0195b4e2-3d9a-7000-8000-000000000001',
        username: 'admin',
        role: 'operator',
        scopes: ['queues.read', 'queues.operate'],
        allowed_repos: ['org/*', 'acme/api'],
        token_prefix: 'mrk_rotat',
        created_at: '2026-12-25T01:00:00Z',
      },
    })

    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    render(
      <MemoryRouter initialEntries={['/access?tab=tokens']}>
        <QueryClientProvider client={client}>
          <AccessControlPage />
        </QueryClientProvider>
      </MemoryRouter>,
    )

    // Renders allowed_repos badges on token row
    const allowedBadges = await screen.findByTestId('token-allowed-repos-0195b4e2-3d9a-7000-8000-000000000099')
    expect(allowedBadges).toHaveTextContent('org/*')
    expect(allowedBadges).toHaveTextContent('acme/api')

    // Create token with allowed_repos input
    fireEvent.click(screen.getByTestId('open-create-token-btn'))
    fireEvent.change(await screen.findByLabelText('Token Name'), { target: { value: 'ci-scoped' } })
    fireEvent.change(screen.getByLabelText(/Allowed Repositories/i), { target: { value: 'org/*, acme/api' } })
    fireEvent.click(
      screen.getByTestId('create-token-dialog').querySelector('button[type="submit"]') as HTMLButtonElement,
    )

    await waitFor(() => {
      expect(createSpy).toHaveBeenCalledWith(
        expect.objectContaining({
          name: 'ci-scoped',
          allowed_repos: ['org/*', 'acme/api'],
        }),
      )
    })
    expect(await screen.findByTestId('created-plain-token')).toHaveTextContent('mrk_created_secret_123')
    fireEvent.click(screen.getAllByRole('button', { name: 'Close' })[0])

    // Rotate active token -> confirm -> reveal rotated secret once
    const rotateButtons = screen.getAllByRole('button', { name: 'Rotate' })
    fireEvent.click(rotateButtons[0])
    const dialog = await screen.findByRole('dialog')
    const confirmBtn = Array.from(dialog.querySelectorAll('button')).find((b) => b.textContent?.includes('Rotate'))
    expect(confirmBtn).toBeTruthy()
    fireEvent.click(confirmBtn as HTMLButtonElement)

    await waitFor(() => {
      expect(rotateSpy).toHaveBeenCalledWith('0195b4e2-3d9a-7000-8000-000000000099')
    })
    expect(await screen.findByTestId('rotated-token-dialog')).toHaveTextContent('mrk_rotated_secret_456')
  })
})
