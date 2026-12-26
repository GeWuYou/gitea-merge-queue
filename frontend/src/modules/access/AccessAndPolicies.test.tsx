import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { MemoryRouter, useLocation } from 'react-router-dom'
import { api } from '@/api/client'
import { AccessControlPage } from './AccessControlPage'
import { buildCursorMcpDeepLink, buildVscodeMcpDeepLink, detectDefaultInstallOS } from './cliMcpQuickstartBuilders'
import { getTokenStatus } from './ServiceTokensSection'
import { PoliciesPage } from '@/modules/policies/PoliciesPage'
import { useUIStore } from '@/stores/uiStore'

function LocationProbe() {
  const loc = useLocation()
  return <div data-testid="loc">{`${loc.pathname}${loc.search}`}</div>
}

describe('AccessControlPage & PoliciesPage URL tabs and horizontal UX', () => {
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
      capabilities: ['dashboard.read', 'policies.read', 'policies.write', 'users.manage'],
    })
  })

  afterEach(() => {
    cleanup()
    vi.restoreAllMocks()
  })

  it('provides pure helpers for OS detection, Cursor/VS Code MCP deep links, and token health status', () => {
    expect(detectDefaultInstallOS('Mozilla/5.0 (Windows NT 10.0; Win64; x64)')).toBe('windows')
    expect(detectDefaultInstallOS('', 'Win32')).toBe('windows')
    expect(detectDefaultInstallOS('Mozilla/5.0 (Macintosh; Intel Mac OS X 14_0)')).toBe('unix')
    expect(detectDefaultInstallOS('Mozilla/5.0 (X11; Linux x86_64)')).toBe('unix')

    const cursorHttp = buildCursorMcpDeepLink({ url: 'https://mq.example.com/mcp' })
    expect(cursorHttp).toMatch(/^cursor:\/\/anysphere\.cursor-deeplink\/mcp\/install\?name=mergerail&config=/)
    const cursorConfigParam = new URL(cursorHttp).searchParams.get('config')
    expect(JSON.parse(atob(cursorConfigParam ?? ''))).toEqual({ url: 'https://mq.example.com/mcp' })

    const vscodeHttp = buildVscodeMcpDeepLink({
      name: 'mergerail',
      type: 'http',
      url: 'https://mq.example.com/mcp',
    })
    expect(vscodeHttp).toMatch(/^vscode:mcp\/install\?/)
    expect(JSON.parse(decodeURIComponent(vscodeHttp.replace('vscode:mcp/install?', '')))).toEqual({
      name: 'mergerail',
      type: 'http',
      url: 'https://mq.example.com/mcp',
    })

    const now = Date.parse('2026-12-19T12:00:00Z')
    expect(getTokenStatus({ revoked_at: '2026-12-01T00:00:00Z' }, now)).toBe('revoked')
    expect(getTokenStatus({ expires_at: '2026-12-18T00:00:00Z' }, now)).toBe('expired')
    expect(getTokenStatus({ expires_at: '2026-12-25T00:00:00Z' }, now)).toBe('expiring')
    expect(getTokenStatus({ expires_at: '2027-03-01T00:00:00Z' }, now)).toBe('active')
    expect(getTokenStatus({}, now)).toBe('active')
  })

  it('syncs AccessControlPage tab with URL, renders users & tokens mobile cards, filters tokens, and confirms revoke', async () => {
    vi.spyOn(api, 'listUsers').mockResolvedValue({
      users: [
        {
          id: '0195b4e2-3d9a-7000-8000-000000000001',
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
          id: '0195b4e2-3d9a-7000-8000-000000000011',
          name: 'active-token',
          user_id: '0195b4e2-3d9a-7000-8000-000000000001',
          username: 'admin',
          role: 'viewer',
          scopes: ['metrics.read'],
          token_prefix: 'mrk_active',
          created_at: '2026-12-19T00:00:00Z',
        },
        {
          id: '0195b4e2-3d9a-7000-8000-000000000012',
          name: 'old-revoked-token',
          user_id: '0195b4e2-3d9a-7000-8000-000000000001',
          username: 'admin',
          role: 'viewer',
          scopes: ['dashboard.read', 'queues.read'],
          token_prefix: 'mrk_old',
          created_at: '2026-12-01T00:00:00Z',
          revoked_at: '2026-12-10T00:00:00Z',
        },
      ],
    })
    const revokeTokenSpy = vi.spyOn(api, 'revokeAPIToken').mockResolvedValue({ ok: true, message: 'revoked' })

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
    expect(await within(mobileCards).findByRole('combobox', { name: 'Role: admin' })).toBeInTheDocument()
    expect(within(mobileCards).getByRole('switch', { name: 'Status: admin' })).toBeInTheDocument()

    // Switch to tokens tab -> URL updates to ?tab=tokens and Active filter hides revoked tokens by default
    const tokensTab = screen.getByRole('tab', { name: /Service API Tokens/i })
    fireEvent.mouseDown(tokensTab)
    fireEvent.click(tokensTab)

    await waitFor(() => {
      expect(screen.getByTestId('loc')).toHaveTextContent('/access?tab=tokens')
      expect(screen.getByTestId('access-tokens-mobile-cards')).toBeInTheDocument()
      expect(screen.getAllByText('active-token').length).toBeGreaterThan(0)
      expect(screen.queryByText('old-revoked-token')).not.toBeInTheDocument()
    })

    // Reveal revoked tokens via segmented filter
    const filterGroup = screen.getByTestId('tokens-status-filter')
    expect(filterGroup).toHaveTextContent('Active (1)')
    expect(filterGroup).toHaveTextContent('All (2)')
    fireEvent.click(screen.getByRole('button', { name: 'All (2)' }))
    await waitFor(() => {
      expect(screen.getAllByText('old-revoked-token').length).toBeGreaterThan(0)
    })

    // Scope summary chip opens capability Popover
    fireEvent.click(screen.getAllByRole('button', { name: '2 scopes' })[0])
    expect(await screen.findByText('Granted Capabilities')).toBeInTheDocument()
    expect(screen.getByText('dashboard.read')).toBeInTheDocument()
    expect(screen.getByText('queues.read')).toBeInTheDocument()

    // Clicking Revoke opens ConfirmDialog instead of revoking immediately
    fireEvent.click(screen.getAllByRole('button', { name: 'Revoke' })[0])
    expect(revokeTokenSpy).not.toHaveBeenCalled()
    expect(await screen.findByText('Revoke Service API Token?')).toBeInTheDocument()

    const dialogRevokeButtons = screen.getAllByRole('button', { name: 'Revoke' })
    fireEvent.click(dialogRevokeButtons[dialogRevokeButtons.length - 1])
    await waitFor(() => {
      expect(revokeTokenSpy).toHaveBeenCalledWith('0195b4e2-3d9a-7000-8000-000000000011')
    })
  })

  it('renders CLI, MCP OAuth2, and Web sessions; supports CliMcpQuickstartCard modes/collapse and CreateTokenDialog 2-stage flow', async () => {
    vi.spyOn(api, 'listUsers').mockResolvedValue({ users: [] })
    vi.spyOn(api, 'listPasskeys').mockResolvedValue({ passkeys: [] })
    vi.spyOn(api, 'listAPITokens').mockResolvedValue({ tokens: [] })
    vi.spyOn(api, 'listAuthSessions').mockResolvedValue({
      sessions: [
        {
          family_id: 'fam-cli-1',
          user_id: '0195b4e2-3d9a-7000-8000-000000000001',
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
          family_id: 'fam-mcp-1',
          user_id: '0195b4e2-3d9a-7000-8000-000000000001',
          username: 'admin',
          user_agent: 'Cursor/1.0',
          ip: '127.0.0.1',
          created_at: '2026-12-19T10:30:00Z',
          expires_at: '2027-01-18T10:30:00Z',
          current: false,
          session_kind: 'mcp',
          client_name: 'Cursor Remote MCP',
          role_cap: 'viewer',
          scopes: ['dashboard.read', 'queues.read'],
        },
        {
          family_id: 'fam-web-1',
          user_id: '0195b4e2-3d9a-7000-8000-000000000001',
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
    const createTokenSpy = vi.spyOn(api, 'createAPIToken').mockResolvedValue({
      token: {
        id: '0195b4e2-3d9a-7000-8000-00000000001a',
        name: 'ai-queue-operator',
        user_id: '0195b4e2-3d9a-7000-8000-000000000001',
        username: 'admin',
        role: 'operator',
        scopes: [
          'dashboard.read',
          'queues.read',
          'queues.operate',
          'repos.read',
          'repos.write',
          'policies.read',
          'events.read',
        ],
        token_prefix: 'mrk_new123',
        created_at: '2026-12-19T12:00:00Z',
      },
      plain_token: 'mrk_live_secret_token_999',
    })

    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    render(
      <MemoryRouter initialEntries={['/access?tab=sessions']}>
        <QueryClientProvider client={client}>
          <AccessControlPage />
          <LocationProbe />
        </QueryClientProvider>
      </MemoryRouter>,
    )

    const cliRow = await screen.findByTestId('session-row-fam-cli-1')
    expect(cliRow).toHaveTextContent('CLI')
    expect(cliRow).toHaveTextContent('mergerail CLI (workstation)')
    expect(cliRow).toHaveTextContent('Role Cap: Operator')
    expect(cliRow).toHaveTextContent('dashboard.read, queues.read, queues.operate')

    const mcpRow = screen.getByTestId('session-row-fam-mcp-1')
    expect(mcpRow).toHaveTextContent('MCP OAuth2')
    expect(mcpRow).toHaveTextContent('Cursor Remote MCP')
    expect(mcpRow).toHaveTextContent('Role Cap: Viewer')
    expect(mcpRow).toHaveTextContent('dashboard.read, queues.read')

    const webRow = screen.getByTestId('session-row-fam-web-1')
    expect(webRow).toHaveTextContent('Web')
    expect(webRow).toHaveTextContent('Current')

    // Individual session revocation opens ConfirmDialog before revoking CLI session
    const revokeButtons = screen.getAllByRole('button', { name: 'Revoke' })
    fireEvent.click(revokeButtons[0])
    expect(revokeSpy).not.toHaveBeenCalled()
    expect(await screen.findByText('Revoke this session?')).toBeInTheDocument()
    const confirmRevokeButtons = screen.getAllByRole('button', { name: 'Revoke' })
    fireEvent.click(confirmRevokeButtons[confirmRevokeButtons.length - 1])
    await waitFor(() => {
      expect(revokeSpy).toHaveBeenCalledWith('fam-cli-1')
    })

    // Switch to Tokens tab -> inspect CliMcpQuickstartCard (Remote MCP default)
    const tokensTab = screen.getByRole('tab', { name: /Service API Tokens/i })
    fireEvent.mouseDown(tokensTab)
    fireEvent.click(tokensTab)

    const quickstart = await screen.findByTestId('cli-mcp-quickstart-card')
    expect(quickstart.className).toContain('app-surface-card')
    expect(screen.getByTestId('mcp-deeplink-cursor')).toHaveAttribute(
      'href',
      expect.stringMatching(/^cursor:\/\/anysphere\.cursor-deeplink\/mcp\/install\?name=mergerail&config=/),
    )
    expect(screen.getByTestId('mcp-deeplink-vscode')).toHaveAttribute(
      'href',
      expect.stringMatching(/^vscode:mcp\/install\?/),
    )
    expect(quickstart).toHaveTextContent('claude mcp add --transport http --scope user mergerail')

    // Switch client pill to Codex & Manual JSON
    fireEvent.click(screen.getByRole('button', { name: 'Codex' }))
    expect(quickstart).toHaveTextContent('codex mcp add mergerail --url')
    fireEvent.click(screen.getByRole('button', { name: 'Manual JSON' }))
    expect(quickstart).toHaveTextContent('"mcpServers"')

    // Switch to Local CLI mode -> inspect 3-step timeline
    fireEvent.click(screen.getByRole('button', { name: 'Local CLI & Terminal' }))
    const installStep = screen.getByTestId('cli-quickstart-step-install')
    const loginStep = screen.getByTestId('cli-quickstart-step-login')
    const localMcpStep = screen.getByTestId('cli-quickstart-step-local-mcp')

    expect(installStep).toHaveTextContent('install-cli.sh')
    fireEvent.click(screen.getByRole('button', { name: 'Windows' }))
    expect(installStep).toHaveTextContent('install-cli.ps1')

    expect(loginStep).toHaveTextContent('mergerail auth login --url')
    fireEvent.click(screen.getByRole('button', { name: 'SSH / Headless' }))
    expect(loginStep).toHaveTextContent('--device')

    expect(localMcpStep).toHaveTextContent('claude mcp add --scope user mergerail -- mergerail mcp')

    // Collapse & persist to localStorage
    const quickstartBody = screen.getByTestId('quickstart-body-collapsible')
    const quickstartHint = screen.getByTestId('quickstart-collapsed-hint')
    expect(quickstartBody).toHaveAttribute('data-open', 'true')
    expect(quickstartHint).toHaveAttribute('data-open', 'false')

    fireEvent.click(screen.getByTestId('quickstart-collapse-toggle'))
    expect(window.localStorage.getItem('mergerail.access.quickstartCollapsed')).toBe('true')
    expect(quickstartBody).toHaveAttribute('data-open', 'false')
    expect(quickstartBody).toHaveAttribute('aria-hidden', 'true')
    expect(quickstartBody).toHaveAttribute('inert')
    expect(quickstartHint).toHaveAttribute('data-open', 'true')

    // Expand again
    fireEvent.click(screen.getByTestId('quickstart-collapse-toggle'))
    expect(window.localStorage.getItem('mergerail.access.quickstartCollapsed')).toBe('false')
    expect(quickstartBody).toHaveAttribute('data-open', 'true')
    expect(quickstartBody).not.toHaveAttribute('aria-hidden')
    expect(quickstartBody).not.toHaveAttribute('inert')
    expect(quickstartHint).toHaveAttribute('data-open', 'false')

    // Open CreateTokenDialog, pick preset + custom expiry, submit -> Stage 2 reveal inside same dialog
    fireEvent.click(screen.getByTestId('open-create-token-btn'))
    const dialog = await screen.findByTestId('create-token-dialog')
    fireEvent.click(screen.getByRole('button', { name: 'Headless AI Queue Operator' }))
    expect(screen.getByLabelText('Token Name')).toHaveValue('ai-queue-operator')

    fireEvent.click(screen.getByRole('button', { name: 'Custom' }))
    const customDaysInput = screen.getByLabelText('Custom')
    fireEvent.change(customDaysInput, { target: { value: '45' } })

    const submitButtons = screen.getAllByRole('button', { name: 'Generate API Token' })
    fireEvent.click(submitButtons[submitButtons.length - 1])

    await waitFor(() => {
      expect(createTokenSpy).toHaveBeenCalledWith({
        name: 'ai-queue-operator',
        role: 'operator',
        scopes: [
          'dashboard.read',
          'queues.read',
          'queues.operate',
          'repos.read',
          'repos.write',
          'policies.read',
          'events.read',
        ],
        expires_in_days: 45,
      })
    })

    // Stage 2: One-time token reveal with snippet tabs
    expect(await screen.findByTestId('created-plain-token')).toHaveTextContent('mrk_live_secret_token_999')
    expect(dialog).toHaveTextContent('Authorization: Bearer mrk_live_secret_token_999')

    const promTab = screen.getByRole('tab', { name: 'Prometheus YAML' })
    fireEvent.mouseDown(promTab)
    fireEvent.click(promTab)
    expect(dialog).toHaveTextContent('scrape_configs:')
    expect(dialog).toHaveTextContent('credentials: "mrk_live_secret_token_999"')

    const mcpHttpTab = screen.getByRole('tab', { name: 'Remote MCP (HTTP)' })
    fireEvent.mouseDown(mcpHttpTab)
    fireEvent.click(mcpHttpTab)
    expect(dialog).toHaveTextContent('"Authorization": "Bearer mrk_live_secret_token_999"')

    // Close modal (DialogContent has both footer Close button and top-right X icon button)
    fireEvent.click(screen.getAllByRole('button', { name: 'Close' })[0])
    await waitFor(() => {
      expect(screen.queryByTestId('create-token-dialog')).not.toBeInTheDocument()
    })

    // Reopening starts cleanly at Stage 1 with reset name input
    fireEvent.click(screen.getByTestId('open-create-token-btn'))
    expect(await screen.findByLabelText('Token Name')).toHaveValue('')
    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }))
    await waitFor(() => {
      expect(screen.queryByTestId('create-token-dialog')).not.toBeInTheDocument()
    })

    // Manage Active Sessions quickstart button switches back to ?tab=sessions
    fireEvent.click(screen.getByRole('button', { name: /Manage Active Sessions/i }))
    await waitFor(() => {
      expect(screen.getByTestId('loc')).toHaveTextContent('/access?tab=sessions')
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
      speculative_depth: 1,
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
          speculative_depth: 2,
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
    const advancedPanel = screen.getByTestId('advanced-policy-fields')
    expect(advancedPanel).toHaveAttribute('data-open', 'false')
    expect(advancedPanel).toHaveAttribute('aria-hidden', 'true')
    expect(advancedPanel).toHaveAttribute('inert')
    fireEvent.click(toggleBtn)
    expect(advancedPanel).toHaveAttribute('data-open', 'true')
    expect(advancedPanel).not.toHaveAttribute('aria-hidden')
    expect(advancedPanel).not.toHaveAttribute('inert')

    fireEvent.change(screen.getByLabelText(/Speculative Train Depth/i), { target: { value: '2' } })
    fireEvent.click(screen.getByRole('switch', { name: 'Live PR Status Comments' }))
    fireEvent.change(screen.getByLabelText(/Queue Enrollment Label/i), { target: { value: 'mq:ready' } })
    fireEvent.change(screen.getByLabelText(/Ejected \/ Failed Label/i), { target: { value: 'mq:failed' } })
    fireEvent.change(screen.getByLabelText(/Paused \/ Hold Label/i), { target: { value: 'mq:paused' } })
    fireEvent.change(screen.getByLabelText(/Max Active Push Retries/i), { target: { value: '5' } })
    fireEvent.change(screen.getByLabelText(/Explicit Required Checks/i), { target: { value: 'ci / test, ci / lint' } })
    fireEvent.change(screen.getByLabelText(/Label Priority Weights/i), {
      target: { value: 'priority/urgent=0\nhotfix=5' },
    })

    fireEvent.click(screen.getByRole('button', { name: 'Save Global Policy' }))
    await waitFor(() => {
      expect(updateGlobalSpy).toHaveBeenCalledWith(
        expect.objectContaining({
          speculative_depth: 2,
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
    expect(screen.getByText('Train Depth: 2')).toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: 'Edit' }))
    const ciInput = screen.getByLabelText(/CI Timeout \(min\)/i)
    const batchMaxInput = screen.getByLabelText(/Max Batch Size/i)
    const specDepthInput = screen.getByLabelText(/Speculative Depth/i)
    expect(ciInput).toHaveValue(45)
    expect(batchMaxInput).toHaveValue(4)
    expect(specDepthInput).toHaveValue(2)

    // Switch tri-state PR Status Comments override from Enabled -> Disabled (false)
    const prStatusSelect = screen.getByRole('combobox', { name: 'PR Status Comments' })
    fireEvent.click(prStatusSelect)
    fireEvent.click(await screen.findByRole('option', { name: 'Disabled' }))

    fireEvent.change(ciInput, { target: { value: '60' } })
    fireEvent.change(specDepthInput, { target: { value: '3' } })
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
          speculative_depth: 3,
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

  it('supports interactive role-filter cards with custom roles and live RolePermissionsDialog CRUD', async () => {
    vi.spyOn(api, 'listUsers').mockResolvedValue({
      users: [
        {
          id: '0195b4e2-3d9a-7000-8000-000000000001',
          username: 'admin',
          display_name: 'Admin User',
          role: 'admin',
          source: 'gitea_oauth',
          disabled: false,
          created_at: '2026-01-01T00:00:00Z',
        },
        {
          id: '0195b4e2-3d9a-7000-8000-000000000002',
          username: 'alice',
          display_name: 'Alice Viewer',
          role: 'viewer',
          source: 'gitea_oauth',
          disabled: false,
          created_at: '2026-01-02T00:00:00Z',
        },
      ],
    })
    vi.spyOn(api, 'listAuthSessions').mockResolvedValue({ sessions: [] })
    vi.spyOn(api, 'listPasskeys').mockResolvedValue({ passkeys: [] })
    vi.spyOn(api, 'listAPITokens').mockResolvedValue({ tokens: [] })
    vi.spyOn(api, 'fetchPermissions').mockResolvedValue({
      permissions: [
        { key: 'dashboard.read', domain: 'dashboard', description: 'Read dashboard', is_destructive: false },
        { key: 'queues.operate', domain: 'queues', description: 'Operate queues', is_destructive: true },
        { key: 'users.manage', domain: 'access', description: 'Manage users', is_destructive: true },
      ],
    })
    vi.spyOn(api, 'fetchRoles').mockResolvedValue({
      roles: [
        {
          id: '01900000-0000-7000-8000-000000000001',
          slug: 'viewer',
          name: 'Viewer',
          description: 'Read only',
          is_system: true,
          rank: 1,
          permissions: ['dashboard.read'],
          user_count: 1,
          created_at: '2026-01-01T00:00:00Z',
          updated_at: '2026-01-01T00:00:00Z',
        },
        {
          id: '01900000-0000-7000-8000-000000000003',
          slug: 'admin',
          name: 'Admin',
          description: 'Full control',
          is_system: true,
          rank: 3,
          permissions: ['dashboard.read', 'queues.operate', 'users.manage'],
          user_count: 1,
          created_at: '2026-01-01T00:00:00Z',
          updated_at: '2026-01-01T00:00:00Z',
        },
        {
          id: '01900000-0000-7000-8000-000000000099',
          slug: 'release-mgr',
          name: 'Release Manager',
          description: 'Manages releases',
          is_system: false,
          rank: 2,
          permissions: ['dashboard.read', 'queues.operate'],
          user_count: 0,
          created_at: '2026-01-05T00:00:00Z',
          updated_at: '2026-01-05T00:00:00Z',
        },
      ],
    })
    const createRoleSpy = vi.spyOn(api, 'createRole').mockResolvedValue({
      id: '01900000-0000-7000-8000-000000000100',
      slug: 'auditor',
      name: 'Auditor',
      description: 'Audit observer',
      is_system: false,
      rank: 1,
      permissions: ['dashboard.read'],
      user_count: 0,
      created_at: '2026-01-06T00:00:00Z',
      updated_at: '2026-01-06T00:00:00Z',
    })
    const deleteRoleSpy = vi.spyOn(api, 'deleteRole').mockResolvedValue({ ok: true, message: 'role deleted' })

    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    render(
      <MemoryRouter initialEntries={['/access']}>
        <QueryClientProvider client={client}>
          <AccessControlPage />
        </QueryClientProvider>
      </MemoryRouter>,
    )

    // Interactive role cards show live user_count and custom role once roles & users load
    const customCard = await screen.findByTestId('role-filter-card-release-mgr')
    expect(customCard).toHaveTextContent('Release Manager')
    const viewerCard = screen.getByTestId('role-filter-card-viewer')
    await waitFor(() => {
      expect(viewerCard).toHaveTextContent('1 members')
      expect(screen.getAllByText('alice').length).toBeGreaterThan(0)
      expect(screen.getAllByText('admin').length).toBeGreaterThan(0)
    })

    // Click viewer card -> filters down to viewer users only
    fireEvent.click(viewerCard)
    await waitFor(() => {
      expect(viewerCard).toHaveAttribute('aria-pressed', 'true')
      expect(screen.getAllByText('alice').length).toBeGreaterThan(0)
      expect(screen.queryByText('Admin User')).not.toBeInTheDocument()
    })

    // Click viewer card again -> resets filter to all users
    fireEvent.click(viewerCard)
    await waitFor(() => {
      expect(viewerCard).toHaveAttribute('aria-pressed', 'false')
      expect(screen.getAllByText('Admin User').length).toBeGreaterThan(0)
    })

    // Open RolePermissionsDialog from PageHeader action button
    fireEvent.click(screen.getByTestId('open-role-matrix-btn'))
    const dialog = await screen.findByTestId('role-permissions-dialog')
    expect(dialog).toBeInTheDocument()
    expect(await screen.findByTestId('matrix-role-col-release-mgr')).toHaveTextContent('Release Manager')
    expect(dialog).toHaveTextContent('dashboard.read')
    expect(dialog).toHaveTextContent('users.manage')

    // System admin protection: slug input disabled & users.manage checkbox locked
    fireEvent.click(screen.getByTestId('edit-role-btn-admin'))
    expect(await screen.findByTestId('role-editor-form')).toBeInTheDocument()
    expect(screen.getByLabelText('Role Slug')).toBeDisabled()
    expect(screen.getByRole('checkbox', { name: 'users.manage' })).toBeDisabled()
    fireEvent.click(screen.getByRole('button', { name: 'Back to Matrix' }))

    // Create custom role
    fireEvent.click(await screen.findByTestId('create-role-btn'))
    fireEvent.change(screen.getByLabelText('Role Slug'), { target: { value: 'auditor' } })
    fireEvent.change(screen.getByLabelText('Display Name'), { target: { value: 'Auditor' } })
    fireEvent.change(screen.getByLabelText('Description'), { target: { value: 'Audit observer' } })
    fireEvent.click(screen.getByTestId('role-editor-submit'))

    await waitFor(() => {
      expect(createRoleSpy).toHaveBeenCalledWith({
        slug: 'auditor',
        name: 'Auditor',
        description: 'Audit observer',
        permissions: ['dashboard.read'],
      })
    })

    // Edit & delete custom role
    fireEvent.click(await screen.findByTestId('edit-role-btn-release-mgr'))
    fireEvent.click(await screen.findByTestId('role-delete-trigger'))
    fireEvent.click(screen.getByTestId('role-delete-confirm'))
    await waitFor(() => {
      expect(deleteRoleSpy).toHaveBeenCalledWith('01900000-0000-7000-8000-000000000099')
    })
  })
})
