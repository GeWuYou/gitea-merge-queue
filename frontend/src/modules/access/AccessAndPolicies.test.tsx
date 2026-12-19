import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { MemoryRouter, useLocation } from 'react-router-dom'
import { api } from '@/api/client'
import { AccessControlPage } from './AccessControlPage'
import { PoliciesPage } from '@/modules/policies/PoliciesPage'
import { useUIStore } from '@/stores/uiStore'

function LocationProbe() {
  const loc = useLocation()
  return <div data-testid="loc">{`${loc.pathname}${loc.search}`}</div>
}

describe('AccessControlPage & PoliciesPage URL tabs and horizontal UX', () => {
  beforeEach(() => {
    useUIStore.getState().setLocale('en')
    vi.spyOn(api, 'getAuthStatus').mockResolvedValue({
      auth_required: true,
      authenticated: true,
      user: {
        id: 1,
        username: 'admin',
        display_name: 'Admin',
        role: 'admin',
        source: 'gitea_oauth',
        disabled: false,
        created_at: '2026-01-01T00:00:00Z',
      },
      capabilities: ['dashboard.read', 'policies.read', 'policies.write', 'users.manage'],
    })
  })

  afterEach(() => {
    cleanup()
    vi.restoreAllMocks()
  })

  it('syncs AccessControlPage tab with URL, renders access-users-mobile-cards, and toggles revoked tokens', async () => {
    vi.spyOn(api, 'listUsers').mockResolvedValue({
      users: [
        {
          id: 1,
          username: 'admin',
          display_name: 'Admin',
          role: 'admin',
          source: 'gitea_oauth',
          disabled: false,
          created_at: '2026-01-01T00:00:00Z',
        },
      ],
    })
    vi.spyOn(api, 'listAuthSessions').mockResolvedValue({ sessions: [] })
    vi.spyOn(api, 'listPasskeys').mockResolvedValue({ passkeys: [] })
    vi.spyOn(api, 'listAPITokens').mockResolvedValue({
      tokens: [
        {
          id: 1,
          name: 'active-token',
          user_id: 1,
          username: 'admin',
          role: 'viewer',
          scopes: ['metrics.read'],
          token_prefix: 'mrk_active',
          created_at: '2026-12-19T00:00:00Z',
        },
        {
          id: 2,
          name: 'old-revoked-token',
          user_id: 1,
          username: 'admin',
          role: 'viewer',
          scopes: [],
          token_prefix: 'mrk_old',
          created_at: '2026-12-01T00:00:00Z',
          revoked_at: '2026-12-10T00:00:00Z',
        },
      ],
    })

    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    render(
      <MemoryRouter initialEntries={['/access']}>
        <QueryClientProvider client={client}>
          <AccessControlPage />
          <LocationProbe />
        </QueryClientProvider>
      </MemoryRouter>,
    )

    expect(await screen.findByTestId('access-users-mobile-cards')).toBeInTheDocument()

    // Switch to tokens tab -> URL updates to ?tab=tokens and revoked tokens are hidden by default
    const tokensTab = screen.getByRole('tab', { name: /Service API Tokens/i })
    fireEvent.mouseDown(tokensTab)
    fireEvent.click(tokensTab)

    await waitFor(() => {
      expect(screen.getByTestId('loc')).toHaveTextContent('/access?tab=tokens')
      expect(screen.getByText('active-token')).toBeInTheDocument()
      expect(screen.queryByText('old-revoked-token')).not.toBeInTheDocument()
    })

    // Reveal revoked tokens via toggle button
    fireEvent.click(screen.getByRole('button', { name: 'Show revoked (1)' }))
    await waitFor(() => {
      expect(screen.getByText('old-revoked-token')).toBeInTheDocument()
      expect(screen.getByRole('button', { name: 'Hide revoked (1)' })).toBeInTheDocument()
    })
  })

  it('syncs PoliciesPage tabs, shows global dirty-state badge, and populates repo override editor on Edit', async () => {
    vi.spyOn(api, 'getGlobalPolicy').mockResolvedValue({
      version: 3,
      enabled: true,
      dry_run: false,
      enrollment_mode: 'label',
      merge_method: 'auto',
      update_style: 'merge',
      delete_branch_after_merge: 'repo_default',
      required_checks_mode: 'branch_protection',
      on_active_push: 'reverify',
      max_active_push_retries: 3,
      ci_timeout_min: 30,
      ci_appear_timeout_sec: 120,
      reconcile_active_sec: 10,
      reconcile_idle_sec: 60,
      cancel_superseded_main_ci: true,
      cancel_queued_pr_ci: false,
      batch_enabled: false,
      batch_max_size: 3,
      batch_min_wait_sec: 15,
      batch_fallback_strategy: 'bisect',
      batch_commit_style: 'merge',
      labels: { queue: 'merge-queue', failed: 'merge-queue:failed' },
      priority_weights: {},
      repo_allowlist: ['acme/*'],
      repo_denylist: [],
      superseded_main_workflows: ['ci.yml'],
      hold_labels: ['wip'],
    })
    vi.spyOn(api, 'listPools').mockResolvedValue({ pools: [] })
    vi.spyOn(api, 'listRepoOverrides').mockResolvedValue({
      overrides: [
        {
          repo_full_name: 'acme/core-engine',
          paused: true,
          enrollment_mode: 'auto_ready',
          merge_method: 'squash',
          dry_run: true,
          batch_enabled: true,
        },
      ],
    })

    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    render(
      <MemoryRouter initialEntries={['/policies']}>
        <QueryClientProvider client={client}>
          <PoliciesPage />
          <LocationProbe />
        </QueryClientProvider>
      </MemoryRouter>,
    )

    expect(await screen.findByText('CAS v3')).toBeInTheDocument()
    expect(screen.queryByText('Unsaved changes')).not.toBeInTheDocument()

    // Modifying a field triggers the dirty-state badge
    const allowlistInput = screen.getByDisplayValue('acme/*')
    fireEvent.change(allowlistInput, { target: { value: 'acme/*, org/*' } })
    expect(screen.getByText('Unsaved changes')).toBeInTheDocument()

    // Switch to Repo Overrides tab -> syncs URL to ?tab=repos
    const reposTab = screen.getByRole('tab', { name: /Repo Overrides/i })
    fireEvent.mouseDown(reposTab)
    fireEvent.click(reposTab)

    await waitFor(() => {
      expect(screen.getByTestId('loc')).toHaveTextContent('/policies?tab=repos')
      expect(screen.getByText('acme/core-engine')).toBeInTheDocument()
    })

    // Click Edit button on override card -> populates repo input
    fireEvent.click(screen.getByRole('button', { name: 'Edit' }))
    expect(screen.getByPlaceholderText('acme/core-engine')).toHaveValue('acme/core-engine')
  })
})
