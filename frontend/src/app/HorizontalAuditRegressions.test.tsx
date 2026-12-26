import { useState } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { MemoryRouter, Route, Routes } from 'react-router-dom'
import { api, type FreezeWindow, type UserRole } from '@/api/client'
import { getMessages } from '@/locales'
import { AccessPasskeysTab } from '@/modules/access/AccessPasskeysTab'
import { CliAuthorizePage } from '@/modules/access/CliAuthorizePage'
import { EnginePulseCard } from '@/modules/dashboard/EnginePulseCard'
import { FreezeWindowsSection } from '@/modules/policies/FreezeWindowsSection'
import { useUIStore } from '@/stores/uiStore'

function FreezeWindowsHarness() {
  const [windows, setWindows] = useState<FreezeWindow[]>([
    {
      name: 'Release Freeze',
      days_of_week: [5],
      start_utc: '18:00',
      end_utc: '22:00',
      reason: 'Scheduled release',
    },
  ])
  const t = getMessages('en')
  return <FreezeWindowsSection windows={windows} canWritePolicies t={t} onChange={setWindows} />
}

describe('Horizontal UI & RBAC audit regressions', () => {
  beforeEach(() => {
    vi.restoreAllMocks()
    useUIStore.getState().setLocale('en')
  })

  afterEach(() => {
    cleanup()
  })

  it('FreezeWindowsSection preserves input DOM node and focus across keystrokes', () => {
    render(<FreezeWindowsHarness />)
    const input = screen.getByDisplayValue('Release Freeze') as HTMLInputElement
    input.focus()
    expect(document.activeElement).toBe(input)

    fireEvent.change(input, { target: { value: 'Release Freeze 2' } })
    const after = screen.getByDisplayValue('Release Freeze 2') as HTMLInputElement
    expect(after).toBe(input)
    expect(document.activeElement).toBe(input)
  })

  it('CliAuthorizePage renders safely for non-admin custom RBAC role slugs without crashing', async () => {
    vi.spyOn(api, 'getAuthStatus').mockResolvedValue({
      auth_required: true,
      authenticated: true,
      user: {
        id: '0195b4e2-3d9a-7000-8000-000000000099',
        username: 'carol',
        display_name: 'Carol',
        role: 'release-manager' as UserRole,
        source: 'github_oauth',
        disabled: false,
        created_at: '2026-01-01T00:00:00Z',
      },
      capabilities: ['dashboard.read', 'queues.read', 'queues.operate'],
    })
    vi.spyOn(api, 'getCLIAuthRequest').mockResolvedValue({
      request_id: 'req-custom-role-1',
      status: 'pending',
      mode: 'device',
      user_code: 'ABCD-1234',
      client_name: 'mergerail CLI',
      requested_ip: '127.0.0.1',
      requested_preset: 'operator',
      expires_at: '2027-01-01T00:00:00Z',
    })

    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    render(
      <MemoryRouter initialEntries={['/cli/authorize/req-custom-role-1']}>
        <QueryClientProvider client={client}>
          <Routes>
            <Route path="/cli/authorize/:requestId" element={<CliAuthorizePage />} />
          </Routes>
        </QueryClientProvider>
      </MemoryRouter>,
    )

    expect(await screen.findByTestId('cli-auth-user-code')).toHaveTextContent('ABCD-1234')
    expect(screen.getByText('queues.operate')).toBeInTheDocument()
    expect(screen.queryByText('users.manage')).not.toBeInTheDocument()
  })

  it('EnginePulseCard hides global pause/resume button without policies.write and shows it with policies.write', async () => {
    const overview = {
      bot_login: 'merge-queue-bot',
      forge_type: 'gitea',
      forge_url: 'https://gitea.example.com',
      global_enabled: true,
      global_dry_run: false,
      active_heads: 0,
      total_queued: 0,
      managed_repos: 1,
      merged_24h: 3,
      ejected_24h: 0,
      uptime_sec: 120,
      version: 'v0.19.0',
      pools: [],
    }

    vi.spyOn(api, 'getAuthStatus').mockResolvedValue({
      auth_required: true,
      authenticated: true,
      user: {
        id: '0195b4e2-3d9a-7000-8000-000000000002',
        username: 'viewer',
        display_name: 'Viewer',
        role: 'viewer',
        source: 'local',
        disabled: false,
        created_at: '2026-01-01T00:00:00Z',
      },
      capabilities: ['dashboard.read', 'queues.read'],
    })

    const viewerClient = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    const { unmount } = render(
      <QueryClientProvider client={viewerClient}>
        <EnginePulseCard overview={overview} />
      </QueryClientProvider>,
    )
    await waitFor(() => {
      expect(screen.getByText('Live')).toBeInTheDocument()
      expect(screen.queryByRole('button', { name: 'Pause Engine' })).not.toBeInTheDocument()
    })
    unmount()

    vi.spyOn(api, 'getAuthStatus').mockResolvedValue({
      auth_required: true,
      authenticated: true,
      user: {
        id: '0195b4e2-3d9a-7000-8000-000000000001',
        username: 'admin',
        display_name: 'Admin',
        role: 'admin',
        source: 'local',
        disabled: false,
        created_at: '2026-01-01T00:00:00Z',
      },
      capabilities: ['dashboard.read', 'policies.write'],
    })

    const adminClient = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    render(
      <QueryClientProvider client={adminClient}>
        <EnginePulseCard overview={overview} />
      </QueryClientProvider>,
    )
    expect(await screen.findByRole('button', { name: 'Pause Engine' })).toBeInTheDocument()
  })

  it('AccessPasskeysTab requires confirmation before deleting a passkey', async () => {
    const deleteSpy = vi.spyOn(api, 'deletePasskey').mockResolvedValue({ ok: true, message: 'deleted' })
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    render(
      <QueryClientProvider client={client}>
        <AccessPasskeysTab
          passkeys={[
            {
              id: 'pk-1',
              user_id: 'u-1',
              username: 'alice',
              name: 'MacBook Touch ID',
              transports: ['internal'],
              backup_eligible: true,
              backup_state: true,
              clone_warning: false,
              created_at: '2026-12-01T00:00:00Z',
            },
          ]}
        />
      </QueryClientProvider>,
    )

    fireEvent.click(screen.getByRole('button', { name: 'Delete' }))
    expect(deleteSpy).not.toHaveBeenCalled()
    expect(await screen.findByText('Delete passkey?')).toBeInTheDocument()

    const deleteButtons = screen.getAllByRole('button', { name: 'Delete' })
    fireEvent.click(deleteButtons[deleteButtons.length - 1])
    await waitFor(() => {
      expect(deleteSpy).toHaveBeenCalledWith('pk-1')
    })
  })
})
