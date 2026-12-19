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

    const mobileCards = await screen.findByTestId('access-users-mobile-cards')
    expect(mobileCards).toBeInTheDocument()
    expect(await screen.findByRole('combobox', { name: 'Role: admin' })).toBeInTheDocument()
    expect(screen.getByRole('switch', { name: 'Status: admin' })).toBeInTheDocument()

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

  it('renders CLI/MCP vs Web sessions with caps/scopes and Browser OAuth2 CLI/MCP banner on Tokens tab', async () => {
    vi.spyOn(api, 'listUsers').mockResolvedValue({ users: [] })
    vi.spyOn(api, 'listPasskeys').mockResolvedValue({ passkeys: [] })
    vi.spyOn(api, 'listAPITokens').mockResolvedValue({ tokens: [] })
    vi.spyOn(api, 'listAuthSessions').mockResolvedValue({
      sessions: [
        {
          family_id: 'fam-cli-1',
          user_id: 1,
          username: 'admin',
          user_agent: 'mergerail-cli/1.0',
          ip: '127.0.0.1',
          created_at: '2026-12-19T10:00:00Z',
          expires_at: '2027-01-18T10:00:00Z',
          current: false,
          session_kind: 'cli',
          client_name: 'mergerail CLI (workstation)',
          role_cap: 'operator',
          scopes: ['dashboard.read', 'queues.read', 'queues.operate'],
        },
        {
          family_id: 'fam-web-1',
          user_id: 1,
          username: 'admin',
          user_agent: 'Mozilla/5.0',
          ip: '10.0.0.2',
          created_at: '2026-12-19T11:00:00Z',
          expires_at: '2026-12-26T11:00:00Z',
          current: true,
          session_kind: 'web',
        },
      ],
    })
    const revokeSpy = vi.spyOn(api, 'revokeAuthSession').mockResolvedValue({ ok: true, message: 'revoked' })

    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    render(
      <MemoryRouter initialEntries={['/access?tab=sessions']}>
        <QueryClientProvider client={client}>
          <AccessControlPage />
        </QueryClientProvider>
      </MemoryRouter>,
    )

    const cliRow = await screen.findByTestId('session-row-fam-cli-1')
    expect(cliRow).toHaveTextContent('CLI / MCP')
    expect(cliRow).toHaveTextContent('mergerail CLI (workstation)')
    expect(cliRow).toHaveTextContent('Role Cap: Operator')
    expect(cliRow).toHaveTextContent('dashboard.read, queues.read, queues.operate')

    const webRow = screen.getByTestId('session-row-fam-web-1')
    expect(webRow).toHaveTextContent('Web')
    expect(webRow).toHaveTextContent('Current')

    // Individual session revocation works on CLI session
    const revokeButtons = screen.getAllByRole('button', { name: 'Revoke' })
    fireEvent.click(revokeButtons[0])
    await waitFor(() => {
      expect(revokeSpy).toHaveBeenCalledWith('fam-cli-1')
    })

    // Tokens tab displays recommended Browser OAuth2 CLI/MCP banner with zero-secret MCP JSON
    const tokensTab = screen.getByRole('tab', { name: /Service API Tokens/i })
    fireEvent.mouseDown(tokensTab)
    fireEvent.click(tokensTab)

    const banner = await screen.findByTestId('cli-browser-oauth-banner')
    expect(banner.className).toContain('app-surface-card')
    expect(banner.className).not.toContain('bg-[var(--app-primary-soft)]')
    expect(banner).toHaveTextContent('mergerail auth login --url')
    expect(banner).toHaveTextContent('"command": "mergerail"')
    expect(banner).toHaveTextContent('"mcp"')
    expect(banner).toHaveTextContent('Requires CLI v0.10.0+')
    expect(banner).toHaveTextContent('no static secrets')
    expect(banner).not.toHaveTextContent('MERGERAIL_TOKEN')

    const cmdStep = screen.getByTestId('cli-oauth-step-cmd')
    const mcpStep = screen.getByTestId('cli-oauth-step-mcp')
    expect(cmdStep.className).toContain('flex-col')
    expect(mcpStep.className).toContain('flex-col')
    expect(cmdStep.parentElement?.className).toContain('items-stretch')
    const mcpPre = mcpStep.querySelector('pre')
    expect(mcpPre).not.toBeNull()
    const mcpText = mcpPre?.textContent ?? ''
    expect(mcpText.split('\n').length).toBeLessThanOrEqual(4)
    expect(JSON.parse(mcpText)).toEqual({ command: 'mergerail', args: ['mcp'] })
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
          merge_method: 'fast-forward-only',
          update_style: 'rebase',
          required_checks_mode: 'explicit',
          ci_timeout_min: 45,
          batch_max_size: 5,
          dry_run: true,
          batch_enabled: true,
        },
      ],
    })
    const upsertSpy = vi.spyOn(api, 'upsertRepoOverride').mockImplementation(async (_o, _r, ov) => ov)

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

    // Click Edit button on override card -> populates repo input and preserves untouched fields on PUT
    fireEvent.click(screen.getByRole('button', { name: 'Edit' }))
    const repoInput = screen.getByPlaceholderText('acme/core-engine')
    expect(repoInput).toHaveValue('acme/core-engine')

    fireEvent.click(screen.getByRole('button', { name: 'Save Repo Override' }))
    await waitFor(() => {
      expect(upsertSpy).toHaveBeenCalledWith(
        'acme',
        'core-engine',
        expect.objectContaining({
          repo_full_name: 'acme/core-engine',
          merge_method: 'fast-forward-only',
          update_style: 'rebase',
          required_checks_mode: 'explicit',
          ci_timeout_min: 45,
          batch_max_size: 5,
          paused: true,
          dry_run: true,
          batch_enabled: true,
        }),
      )
    })

    // Form resets cleanly after save
    await waitFor(() => {
      expect(repoInput).toHaveValue('')
    })

    // Rejects malformed a/b/c format
    fireEvent.change(repoInput, { target: { value: 'a/b/c' } })
    fireEvent.click(screen.getByRole('button', { name: 'Save Repo Override' }))
    expect(upsertSpy).toHaveBeenCalledTimes(1)
  })

  it('edits collapsible Advanced Policy Settings and expanded RepoOverride fields including pr_status_comment_enabled', async () => {
    vi.spyOn(api, 'getGlobalPolicy').mockResolvedValue({
      version: 5,
      enabled: true,
      dry_run: false,
      enrollment_mode: 'label',
      merge_method: 'auto',
      update_style: 'merge',
      delete_branch_after_merge: 'repo_default',
      required_checks_mode: 'explicit',
      explicit_required_checks: ['ci / test'],
      on_active_push: 'reverify',
      max_active_push_retries: 2,
      ci_timeout_min: 30,
      ci_appear_timeout_sec: 120,
      reconcile_active_sec: 10,
      reconcile_idle_sec: 60,
      cancel_superseded_main_ci: true,
      cancel_queued_pr_ci: false,
      pr_status_comment_enabled: false,
      batch_enabled: false,
      batch_max_size: 3,
      batch_min_wait_sec: 15,
      batch_fallback_strategy: 'bisect',
      batch_commit_style: 'merge',
      labels: { queue: 'merge-queue', failed: 'merge-queue:failed', paused: 'merge-queue:paused' },
      priority_weights: { 'priority/urgent': 0 },
      repo_allowlist: ['*'],
      repo_denylist: [],
      superseded_main_workflows: ['ci.yml'],
      hold_labels: ['wip'],
    })
    vi.spyOn(api, 'listPools').mockResolvedValue({ pools: [] })
    vi.spyOn(api, 'listRepoOverrides').mockResolvedValue({
      overrides: [
        {
          repo_full_name: 'acme/api',
          paused: false,
          ci_timeout_min: 45,
          update_style: 'rebase',
          delete_branch_after_merge: 'true',
          batch_max_size: 4,
          pr_status_comment_enabled: true,
        },
      ],
    })
    const updateGlobalSpy = vi.spyOn(api, 'updateGlobalPolicy').mockImplementation(async (p) => p)
    const upsertOverrideSpy = vi.spyOn(api, 'upsertRepoOverride').mockImplementation(async (_o, _r, ov) => ov)

    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    render(
      <MemoryRouter initialEntries={['/policies']}>
        <QueryClientProvider client={client}>
          <PoliciesPage />
        </QueryClientProvider>
      </MemoryRouter>,
    )

    // Expand collapsible Advanced Policy Settings
    const toggleBtn = await screen.findByTestId('toggle-advanced-policy')
    expect(screen.queryByTestId('advanced-policy-fields')).not.toBeInTheDocument()
    fireEvent.click(toggleBtn)
    expect(await screen.findByTestId('advanced-policy-fields')).toBeInTheDocument()

    fireEvent.click(screen.getByRole('switch', { name: 'Live PR Status Comments' }))
    fireEvent.change(screen.getByLabelText(/Queue Enrollment Label/i), { target: { value: 'mq:ready' } })
    fireEvent.change(screen.getByLabelText(/Ejected \/ Failed Label/i), { target: { value: 'mq:failed' } })
    fireEvent.change(screen.getByLabelText(/Paused \/ Hold Label/i), { target: { value: 'mq:paused' } })
    fireEvent.change(screen.getByLabelText(/Max Active Push Retries/i), { target: { value: '5' } })
    fireEvent.change(screen.getByLabelText(/Explicit Required Checks/i), { target: { value: 'ci / test, ci / lint' } })
    fireEvent.change(screen.getByLabelText(/Label Priority Weights/i), { target: { value: 'priority/urgent=0\nhotfix=5' } })

    fireEvent.click(screen.getByRole('button', { name: 'Save Global Policy' }))
    await waitFor(() => {
      expect(updateGlobalSpy).toHaveBeenCalledWith(
        expect.objectContaining({
          pr_status_comment_enabled: true,
          labels: { queue: 'mq:ready', failed: 'mq:failed', paused: 'mq:paused' },
          max_active_push_retries: 5,
          explicit_required_checks: ['ci / test', 'ci / lint'],
          priority_weights: { 'priority/urgent': 0, hotfix: 5 },
        }),
      )
    })

    // Switch to Repo Overrides tab and edit expanded fields + tri-state pr_status_comment_enabled
    const reposTab = screen.getByRole('tab', { name: /Repo Overrides/i })
    fireEvent.mouseDown(reposTab)
    fireEvent.click(reposTab)

    expect(await screen.findByText('PR Status: Enabled')).toBeInTheDocument()
    expect(screen.getByText('CI Timeout: 45m')).toBeInTheDocument()
    expect(screen.getByText('Batch Max: 4')).toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: 'Edit' }))
    const ciInput = screen.getByLabelText(/CI Timeout \(min\)/i)
    const batchMaxInput = screen.getByLabelText(/Max Batch Size/i)
    expect(ciInput).toHaveValue(45)
    expect(batchMaxInput).toHaveValue(4)

    // Switch tri-state PR Status Comments override from Enabled -> Disabled (false)
    const prStatusSelect = screen.getByRole('combobox', { name: 'PR Status Comments' })
    fireEvent.click(prStatusSelect)
    fireEvent.click(await screen.findByRole('option', { name: 'Disabled' }))

    fireEvent.change(ciInput, { target: { value: '60' } })
    fireEvent.click(screen.getByRole('button', { name: 'Save Repo Override' }))
    await waitFor(() => {
      expect(upsertOverrideSpy).toHaveBeenCalledWith(
        'acme',
        'api',
        expect.objectContaining({
          repo_full_name: 'acme/api',
          ci_timeout_min: 60,
          update_style: 'rebase',
          delete_branch_after_merge: 'true',
          batch_max_size: 4,
          pr_status_comment_enabled: false,
        }),
      )
    })

    // Creating a fresh override with untouched tri-state leaves pr_status_comment_enabled as null (inherit)
    fireEvent.change(screen.getByPlaceholderText('acme/core-engine'), { target: { value: 'acme/web' } })
    fireEvent.click(screen.getByRole('button', { name: 'Save Repo Override' }))
    await waitFor(() => {
      expect(upsertOverrideSpy).toHaveBeenLastCalledWith(
        'acme',
        'web',
        expect.objectContaining({
          repo_full_name: 'acme/web',
          pr_status_comment_enabled: null,
        }),
      )
    })
  })
})
