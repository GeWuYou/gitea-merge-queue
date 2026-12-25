import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { MemoryRouter, useLocation } from 'react-router-dom'
import { api, ApiError, type SystemSettingsResponse } from '@/api/client'
import { SettingsPage } from './SettingsPage'
import { useUIStore } from '@/stores/uiStore'

function LocationProbe() {
  const loc = useLocation()
  return <div data-testid="loc">{`${loc.pathname}${loc.search}`}</div>
}

function makeSettingsResponse(overrides?: Partial<SystemSettingsResponse>): SystemSettingsResponse {
  return {
    version: 4,
    updated_at: '2026-12-19T12:00:00Z',
    notify_webhook_secret_configured: true,
    forge_type: 'gitea',
    forge_url: 'https://forge.example.invalid',
    webhook_url: 'https://mr.example.invalid/webhook',
    oauth_callback_url: 'https://mr.example.invalid/api/v1/auth/oauth/forge/callback',
    auth_mode: 'oauth_and_admin_token',
    sqlite_path: '/data/mergerail.db',
    env_pr_status_repos: ['acme/app'],
    settings: {
      access_token_ttl_min: 15,
      refresh_token_ttl_days: 14,
      cli_refresh_token_ttl_days: 30,
      default_oauth_role: 'viewer',
      webauthn_enabled: true,
      log_level: 'info',
      webhook_retention_days: 30,
      audit_retention_days: 90,
      security_audit_retention_days: 365,
      update_check_enabled: true,
      update_cleanup_old_artifacts: true,
      update_channel: 'stable',
      notify_webhook_url: 'https://hooks.example.invalid/events',
      notify_events: ['pr_ejected', 'batch_fallback'],
    },
    ...overrides,
  }
}

describe('SettingsPage admin workspace', () => {
  beforeEach(() => {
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
      capabilities: ['dashboard.read', 'users.manage', 'queues.operate'],
    })
    vi.spyOn(api, 'getSystemUpdate').mockResolvedValue({
      current_version: 'v0.12.0',
      git_commit: 'abc1234',
      build_time: '2026-12-22T00:00:00Z',
      channel: 'stable',
      check_enabled: true,
      cleanup_old_artifacts: true,
      update_available: false,
      manifest_verified: true,
      executor_mode: 'sidecar',
      executor_version: 'v0.12.0',
      executor_update_recommended: false,
      can_apply: false,
      active_heads: 0,
    })
    vi.spyOn(api, 'listNotificationChannels').mockResolvedValue({ channels: [] })
    vi.spyOn(api, 'listNotificationDeliveries').mockResolvedValue({ deliveries: [], total: 0 })
    vi.spyOn(api, 'listWebhookDeliveries').mockResolvedValue({ deliveries: [], total: 0 })
    vi.spyOn(api, 'listSystemBackups').mockResolvedValue({ backup_dir: '/data/backups', backups: [] })
  })

  afterEach(() => {
    cleanup()
    vi.restoreAllMocks()
  })

  it('blocks non-admin users cleanly without calling getSystemSettings', async () => {
    vi.spyOn(api, 'getAuthStatus').mockResolvedValue({
      auth_required: true,
      authenticated: true,
      user: {
        id: '0195b4e2-3d9a-7000-8000-000000000002',
        username: 'viewer',
        display_name: 'Viewer',
        role: 'viewer',
        source: 'gitea_oauth',
        disabled: false,
        created_at: '2026-01-01T00:00:00Z',
      },
      capabilities: ['dashboard.read'],
    })
    const getSpy = vi.spyOn(api, 'getSystemSettings')

    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    render(
      <MemoryRouter initialEntries={['/settings']}>
        <QueryClientProvider client={client}>
          <SettingsPage />
        </QueryClientProvider>
      </MemoryRouter>,
    )

    expect(await screen.findByTestId('settings-access-denied')).toBeInTheDocument()
    expect(getSpy).not.toHaveBeenCalled()
  })

  it('syncs URL ?section=, runs Probe Forge / SQLite Backup / Test Notification, and handles CAS save & secret clear', async () => {
    vi.spyOn(api, 'getSystemSettings').mockResolvedValue(makeSettingsResponse())
    const updateSpy = vi.spyOn(api, 'updateSystemSettings').mockImplementation(async (body) =>
      makeSettingsResponse({
        version: body.expected_version + 1,
        notify_webhook_secret_configured: body.clear_notify_webhook_secret ? false : true,
        settings: {
          access_token_ttl_min: body.settings.access_token_ttl_min,
          refresh_token_ttl_days: body.settings.refresh_token_ttl_days,
          cli_refresh_token_ttl_days: body.settings.cli_refresh_token_ttl_days,
          default_oauth_role: body.settings.default_oauth_role,
          webauthn_enabled: body.settings.webauthn_enabled,
          log_level: body.settings.log_level,
          webhook_retention_days: body.settings.webhook_retention_days,
          audit_retention_days: body.settings.audit_retention_days,
          security_audit_retention_days: body.settings.security_audit_retention_days ?? 365,
          update_check_enabled: body.settings.update_check_enabled,
          update_cleanup_old_artifacts: body.settings.update_cleanup_old_artifacts ?? true,
          update_channel: body.settings.update_channel,
          notify_webhook_url: body.settings.notify_webhook_url,
          notify_events: body.settings.notify_events,
        },
      }),
    )
    vi.spyOn(api, 'probeForgeConnection').mockResolvedValue({
      ok: true,
      forge_type: 'gitea',
      latency_ms: 42,
      bot_login: 'mr-bot',
      message: 'connected',
    })
    vi.spyOn(api, 'createSystemBackup').mockResolvedValue({
      filename: 'mergerail-backup-20261219-120000.000.db',
      size_bytes: 204800,
      created_at: '2026-12-19T12:00:00Z',
    })
    vi.spyOn(api, 'sendTestNotification').mockResolvedValue({
      ok: true,
      status_code: 202,
      latency_ms: 88,
    })

    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    render(
      <MemoryRouter initialEntries={['/settings']}>
        <QueryClientProvider client={client}>
          <SettingsPage />
          <LocationProbe />
        </QueryClientProvider>
      </MemoryRouter>,
    )

    expect(await screen.findByTestId('settings-version-badge')).toHaveTextContent('v4')
    expect(screen.getByDisplayValue('https://mr.example.invalid/webhook')).toBeInTheDocument()

    const nav = screen.getByRole('navigation')
    const sectionBtns = nav.querySelectorAll('button[data-section]')
    expect(sectionBtns).toHaveLength(4)
    expect(sectionBtns[0]?.parentElement?.className).toContain('flex-nowrap')
    for (const btn of sectionBtns) {
      expect(btn.className).toContain('shrink-0')
      expect(btn.className).toContain('whitespace-nowrap')
    }

    // Probe Forge action
    fireEvent.click(screen.getByRole('button', { name: 'Probe Forge' }))
    const probeBox = await screen.findByTestId('forge-probe-result')
    expect(probeBox).toHaveTextContent('Connected')
    expect(probeBox).toHaveTextContent('42 ms')
    expect(probeBox).toHaveTextContent('Bot: mr-bot')

    // Switch to security section -> URL updates to ?section=security
    fireEvent.click(screen.getByRole('button', { name: 'Security & Sessions' }))
    await waitFor(() => {
      expect(screen.getByTestId('loc')).toHaveTextContent('/settings?section=security')
    })

    const accessInput = screen.getByLabelText(/Access Token TTL/i)
    fireEvent.change(accessInput, { target: { value: '30' } })
    expect(screen.getByTestId('settings-dirty-badge')).toBeInTheDocument()

    // Save with secret preserved (undefined secret, clear=false)
    fireEvent.click(screen.getByRole('button', { name: 'Save Settings' }))
    await waitFor(() => {
      expect(updateSpy).toHaveBeenCalledWith(
        expect.objectContaining({
          expected_version: 4,
          clear_notify_webhook_secret: false,
          settings: expect.objectContaining({
            access_token_ttl_min: 30,
            notify_webhook_secret: undefined,
          }),
        }),
      )
      expect(screen.getByTestId('settings-version-badge')).toHaveTextContent('v5')
    })

    // Switch to maintenance section -> verify security_audit_retention_days input and test SQLite Backup
    fireEvent.click(screen.getByRole('button', { name: 'Maintenance & Logging' }))
    await waitFor(() => {
      expect(screen.getByTestId('loc')).toHaveTextContent('/settings?section=maintenance')
    })
    const secAuditInput = screen.getByLabelText(/Security Audit Retention/i) as HTMLInputElement
    expect(secAuditInput.value).toBe('365')
    fireEvent.click(screen.getByRole('button', { name: 'Create SQLite Backup' }))
    const backupBox = await screen.findByTestId('sqlite-backup-result')
    expect(backupBox).toHaveTextContent('mergerail-backup-20261219-120000.000.db')
    expect(backupBox).toHaveTextContent('200 KB')

    // Switch to updates section -> test Send Test Notification & clear secret toggle
    fireEvent.click(screen.getByRole('button', { name: 'Updates & Notifications' }))
    await waitFor(() => {
      expect(screen.getByTestId('loc')).toHaveTextContent('/settings?section=updates')
    })
    expect(screen.getByTestId('notify-secret-status')).toHaveTextContent('Configured')
    const cleanupSwitch = screen.getByRole('switch', { name: 'Clean Up Old Containers & Images After Update' })
    expect(cleanupSwitch).toHaveAttribute('aria-checked', 'true')
    fireEvent.click(cleanupSwitch)
    expect(cleanupSwitch).toHaveAttribute('aria-checked', 'false')

    fireEvent.click(screen.getByRole('button', { name: 'Send Test Notification' }))
    const notifyBox = await screen.findByTestId('notify-test-result')
    expect(notifyBox).toHaveTextContent('Delivered (HTTP 202 · 88 ms)')

    fireEvent.click(screen.getByLabelText(/Clear saved signing secret on save/i))
    fireEvent.click(screen.getByRole('button', { name: 'Save Settings' }))
    await waitFor(() => {
      expect(updateSpy).toHaveBeenLastCalledWith(
        expect.objectContaining({
          expected_version: 5,
          clear_notify_webhook_secret: true,
          settings: expect.objectContaining({
            update_cleanup_old_artifacts: false,
          }),
        }),
      )
      expect(screen.getByTestId('notify-secret-status')).toHaveTextContent('Not set')
    })
  })

  it('shows 409 conflict reload notice when concurrent update fails', async () => {
    vi.spyOn(api, 'getSystemSettings').mockResolvedValue(makeSettingsResponse())
    vi.spyOn(api, 'updateSystemSettings').mockRejectedValue(new ApiError(409, 'version_conflict', 'version conflict'))

    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    render(
      <MemoryRouter initialEntries={['/settings?section=security']}>
        <QueryClientProvider client={client}>
          <SettingsPage />
        </QueryClientProvider>
      </MemoryRouter>,
    )

    const accessInput = await screen.findByLabelText(/Access Token TTL/i)
    fireEvent.change(accessInput, { target: { value: '25' } })
    fireEvent.click(screen.getByRole('button', { name: 'Save Settings' }))

    expect(await screen.findByTestId('settings-conflict-banner')).toBeInTheDocument()
  })

  it('preserves dirty form edits when SSE updates system-settings and reloads on user click', async () => {
    const initial = makeSettingsResponse({ version: 4 })
    const remoteUpdated = makeSettingsResponse({
      version: 5,
      settings: {
        ...initial.settings,
        access_token_ttl_min: 45,
      },
    })
    vi.spyOn(api, 'getSystemSettings').mockResolvedValueOnce(initial).mockResolvedValueOnce(remoteUpdated)

    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    render(
      <MemoryRouter initialEntries={['/settings?section=security']}>
        <QueryClientProvider client={client}>
          <SettingsPage />
        </QueryClientProvider>
      </MemoryRouter>,
    )

    const accessInput = (await screen.findByLabelText(/Access Token TTL/i)) as HTMLInputElement
    expect(accessInput.value).toBe('15')

    // User makes a local edit -> form is dirty.
    fireEvent.change(accessInput, { target: { value: '25' } })
    expect(accessInput.value).toBe('25')
    expect(screen.getByTestId('settings-dirty-badge')).toBeInTheDocument()

    // Simulate SSE invalidating ['system-settings'] and receiving remote version v5.
    await client.invalidateQueries({ queryKey: ['system-settings'] })

    const banner = await screen.findByTestId('settings-remote-update-banner')
    expect(banner).toBeInTheDocument()
    expect(banner).toHaveTextContent('Remote configuration changed')
    // Dirty local input must NOT be clobbered!
    expect(accessInput.value).toBe('25')

    // Clicking Reload latest applies remote v5 snapshot and clears dirty state.
    fireEvent.click(screen.getByRole('button', { name: 'Reload latest' }))
    await waitFor(() => {
      expect(accessInput.value).toBe('45')
      expect(screen.queryByTestId('settings-remote-update-banner')).not.toBeInTheDocument()
      expect(screen.queryByTestId('settings-dirty-badge')).not.toBeInTheDocument()
    })
  })

  it('shows updater sidecar version drift warning when executor_update_recommended is true', async () => {
    vi.spyOn(api, 'getSystemSettings').mockResolvedValue(makeSettingsResponse())
    vi.spyOn(api, 'getSystemUpdate').mockResolvedValue({
      current_version: 'v0.12.0',
      git_commit: 'abc1234',
      build_time: '2026-12-22T00:00:00Z',
      channel: 'stable',
      check_enabled: true,
      cleanup_old_artifacts: true,
      update_available: false,
      manifest_verified: true,
      executor_mode: 'sidecar',
      executor_version: 'v0.10.0',
      executor_update_recommended: true,
      can_apply: false,
      active_heads: 0,
    })

    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    render(
      <MemoryRouter initialEntries={['/settings?section=updates']}>
        <QueryClientProvider client={client}>
          <SettingsPage />
        </QueryClientProvider>
      </MemoryRouter>,
    )

    const banner = await screen.findByTestId('updater-sidecar-drift-warning')
    expect(banner).toHaveTextContent('v0.10.0')
    expect(banner).toHaveTextContent('v0.12.0')
    expect(banner).toHaveTextContent('docker compose --profile self-update pull mergerail-updater')
  })

  it('inspects and replays inbound webhook deliveries and verifies backups + downloads diagnostic bundle', async () => {
    vi.spyOn(api, 'getSystemSettings').mockResolvedValue(makeSettingsResponse())
    vi.spyOn(api, 'listWebhookDeliveries').mockResolvedValue({
      total: 1,
      deliveries: [
        {
          id: 42,
          delivery_id: 'wh-42',
          event: 'pull_request',
          action: 'synchronize',
          repo_full_name: 'acme/app',
          outcome: 'accepted',
          http_status: 200,
          message: 'queued',
          has_payload: true,
          created_at: '2026-12-25T10:00:00Z',
        },
      ],
    })
    vi.spyOn(api, 'getWebhookDelivery').mockResolvedValue({
      id: 42,
      delivery_id: 'wh-42',
      event: 'pull_request',
      action: 'synchronize',
      repo_full_name: 'acme/app',
      outcome: 'accepted',
      http_status: 200,
      message: 'queued',
      payload_json: '{"action":"synchronize","redacted":true}',
      created_at: '2026-12-25T10:00:00Z',
    })
    const replaySpy = vi.spyOn(api, 'replayWebhookDelivery').mockResolvedValue({ ok: true, message: 'replayed' })
    const listBackupsSpy = vi.spyOn(api, 'listSystemBackups').mockImplementation(async (verify) => ({
      backup_dir: '/data/backups',
      backups: [
        {
          name: 'mergerail-backup-20261225.db',
          kind: 'manual',
          size_bytes: 102400,
          modified_at: '2026-12-25T09:00:00Z',
          age_sec: 3600,
          quick_check: verify ? 'ok' : 'skipped',
        },
      ],
    }))
    const bundleSpy = vi.spyOn(api, 'createDiagnosticsBundle').mockResolvedValue({
      generated_at: '2026-12-25T12:00:00Z',
      version: 'v0.16.0',
      window: '7d',
      redacted: true,
      overview: {
        version: 'v0.16.0',
        bot_login: 'mr-bot',
        forge_type: 'gitea',
        forge_url: 'https://forge.example.invalid',
        global_enabled: true,
        global_dry_run: false,
        active_heads: 0,
        total_queued: 0,
        merged_24h: 0,
        ejected_24h: 0,
        managed_repos: 1,
        pools: [],
      },
      diagnostic_brief: {} as never,
      analytics: {} as never,
      flaky_jobs: { window: '7d', generated_at: '2026-12-25T12:00:00Z', jobs: [] },
      runners: {
        probe_scope: 'unavailable',
        observed_at: '2026-12-25T12:00:00Z',
        online_count: 0,
        offline_count: 0,
        stale_count: 0,
        waiting_jobs_total: 0,
        running_jobs_total: 0,
        max_wait_sec: 0,
        runners: [],
        label_backlogs: [],
        repo_backlogs: [],
      },
      recent_events: [],
    })
    const createObjectURL = vi.spyOn(URL, 'createObjectURL').mockReturnValue('blob:test')
    vi.spyOn(URL, 'revokeObjectURL').mockImplementation(() => {})

    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    render(
      <MemoryRouter initialEntries={['/settings']}>
        <QueryClientProvider client={client}>
          <SettingsPage />
        </QueryClientProvider>
      </MemoryRouter>,
    )

    // Webhook Delivery Inspector
    const whList = await screen.findByTestId('webhook-deliveries-list')
    expect(whList).toHaveTextContent('pull_request.synchronize')
    fireEvent.click(screen.getByRole('button', { name: 'Inspect Payload' }))
    await waitFor(() => {
      expect(screen.getByTestId('webhook-payload-42')).toHaveTextContent('"redacted": true')
    })
    fireEvent.click(screen.getByRole('button', { name: 'Replay' }))
    await waitFor(() => {
      expect(replaySpy).toHaveBeenCalledWith(42)
    })

    // Backups & Diagnostic Bundle
    fireEvent.click(screen.getByRole('button', { name: 'Maintenance & Logging' }))
    const backupList = await screen.findByTestId('system-backups-list')
    expect(backupList).toHaveTextContent('mergerail-backup-20261225.db')
    expect(backupList).toHaveTextContent('Not Checked')

    fireEvent.click(screen.getByRole('switch', { name: 'Verify integrity' }))
    await waitFor(() => {
      expect(listBackupsSpy).toHaveBeenCalledWith(true)
      expect(screen.getByTestId('system-backups-list')).toHaveTextContent('Integrity OK')
    })

    fireEvent.click(screen.getByTestId('download-diagnostics-bundle-btn'))
    await waitFor(() => {
      expect(bundleSpy).toHaveBeenCalledWith({ window: '7d', repo: undefined })
      expect(createObjectURL).toHaveBeenCalled()
    })
  })
})
