import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { QueryClient } from '@tanstack/react-query'
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { api, getAccessToken, setAccessToken } from '@/api/client'
import * as eventStream from '@/api/eventStream'
import { StateStepper } from '@/modules/dashboard/StateStepper'
import { useUIStore } from '@/stores/uiStore'
import { App } from './App'

const mockAnalytics = {
  window: '7d',
  bucket_unit: 'day',
  generated_at: new Date().toISOString(),
  data_since: new Date(Date.now() - 5 * 86400_000).toISOString(),
  summary: {
    merged_by_queue: 12,
    merged_externally: 2,
    ejected_total: 2,
    removed_total: 0,
    enqueued_total: 14,
    branch_updates: 9,
    cancelled_main_ci: 5,
    automated_actions: 28,
    lead_time_samples: 12,
    merge_success_rate: 85.7,
    automation_rate: 85.7,
    avg_lead_time_sec: 420,
    p50_lead_time_sec: 390,
    avg_wait_time_sec: 75,
    avg_ci_time_sec: 345,
  },
  trends: [
    {
      bucket_start: new Date(Date.now() - 86400_000).toISOString(),
      label: '12-18',
      merged: 5,
      merged_externally: 1,
      ejected: 1,
      branch_updates: 4,
      cancelled_main_ci: 2,
      enqueued: 6,
    },
    {
      bucket_start: new Date().toISOString(),
      label: '12-19',
      merged: 7,
      merged_externally: 1,
      ejected: 1,
      branch_updates: 5,
      cancelled_main_ci: 3,
      enqueued: 8,
    },
  ],
  repos: [
    {
      repo_full_name: 'gewuyou/CoreGrid',
      pool_name: 'default',
      enrollment_mode: 'auto_ready',
      paused: false,
      dry_run: false,
      active_count: 0,
      queued_count: 0,
      merged_by_queue: 12,
      merged_externally: 2,
      ejected: 2,
      branch_updates: 9,
      cancelled_main_ci: 5,
      success_rate: 85.7,
      avg_lead_time_sec: 420,
    },
  ],
  ejection_reasons: [
    { category: 'ci_failed', count: 1, percentage: 50 },
    { category: 'conflict', count: 1, percentage: 50 },
  ],
  webhook: {
    received_24h: 18,
    accepted_24h: 15,
    ignored_24h: 3,
    invalid_sig_24h: 0,
    failed_24h: 0,
    last_received_at: new Date().toISOString(),
    last_event: 'pull_request',
    last_repo: 'gewuyou/CoreGrid',
    last_outcome: 'accepted',
  },
  runtime: {
    started_at: new Date(Date.now() - 3600_000).toISOString(),
    uptime_sec: 3600,
    managed_repos: 1,
    paused_repos: 0,
    unprotected_repos: 0,
    last_reconcile_at: new Date().toISOString(),
  },
}

function createFetchMock() {
  return vi.fn().mockImplementation((input: string | URL) => {
    const url = String(input)
    let body: unknown = {}
    if (url.includes('/auth/me')) {
      body = { auth_required: false, authenticated: true }
    } else if (url.includes('/overview')) {
      body = {
        version: 'v0.7.0',
        bot_login: 'merge-queue-bot',
        forge_type: 'gitea',
        forge_url: 'https://forge.example.com',
        global_enabled: true,
        global_dry_run: false,
        active_heads: 0,
        total_queued: 0,
        merged_24h: 7,
        ejected_24h: 1,
        uptime_sec: 3600,
        managed_repos: 1,
        webhook_received_24h: 18,
        pools: [
          {
            name: 'default',
            max_active: 1,
            active_count: 0,
            queued_count: 0,
            enabled: true,
            repo_patterns: ['*'],
          },
        ],
      }
    } else if (url.includes('/runners')) {
      body = {
        probe_scope: 'admin',
        observed_at: new Date().toISOString(),
        online_count: 1,
        offline_count: 0,
        stale_count: 0,
        waiting_jobs_total: 0,
        running_jobs_total: 0,
        max_wait_sec: 0,
        runners: [],
        label_backlogs: [],
        repo_backlogs: [],
      }
    } else if (url.includes('/analytics')) {
      body = mockAnalytics
    } else if (url.includes('/queues/history')) {
      body = {
        total: 1,
        items: [
          {
            id: 50,
            repo_full_name: 'gewuyou/CoreGrid',
            pr_number: 390,
            base_branch: 'main',
            head_branch: 'fix/flaky',
            head_sha: 'abcdef123456',
            title: 'fix: flaky smoke test',
            author: 'gewuyou',
            state: 'EJECTED',
            branch_update_count: 1,
            merged_by_queue: false,
            eject_category: 'ci_failed',
            last_error: 'CI / verify failed',
            enqueued_at: new Date(Date.now() - 600_000).toISOString(),
            completed_at: new Date(Date.now() - 120_000).toISOString(),
            lead_time_sec: 480,
          },
        ],
      }
    } else if (url.includes('/retry')) {
      body = { ok: true, message: 'pull request retried' }
    } else if (url.includes('/queues')) {
      body = { queues: [] }
    } else if (url.includes('/audit-logs')) {
      body = {
        total: 1,
        limit: 50,
        offset: 0,
        items: [
          {
            id: 1,
            category: 'auth',
            action: 'auth.admin_token_login',
            result: 'success',
            actor_type: 'user',
            actor_name: 'admin',
            summary: 'Signed in via MERGERAIL_ADMIN_TOKEN',
            created_at: new Date().toISOString(),
          },
        ],
      }
    } else if (url.includes('/events')) {
      body = {
        total: 1,
        events: [
          {
            id: 1,
            repo_full_name: 'gewuyou/CoreGrid',
            pr_number: 374,
            kind: 'merged',
            message: 'Auto-merged PR #374',
            created_at: new Date().toISOString(),
          },
        ],
      }
    } else if (url.includes('/system/update')) {
      body = {
        current_version: 'v0.3.0',
        git_commit: '1234567',
        build_time: '2026-12-19T00:00:00Z',
        channel: 'stable',
        check_enabled: true,
        update_available: true,
        latest_version: '0.4.0',
        latest_tag: 'v0.4.0',
        manifest_verified: true,
        executor_mode: 'sidecar',
        can_apply: true,
        active_heads: 0,
      }
    }
    return Promise.resolve({
      ok: true,
      status: 200,
      text: async () => JSON.stringify(body),
    })
  })
}

describe('StateStepper', () => {
  it('renders all 4 pipeline stages localized in en and zh-CN', () => {
    useUIStore.getState().setLocale('en')
    const { rerender } = render(<StateStepper state="WAITING_CI" />)
    expect(screen.getByText('Check')).toBeInTheDocument()
    expect(screen.getByText('Update')).toBeInTheDocument()
    expect(screen.getByText('CI')).toBeInTheDocument()
    expect(screen.getByText('Merge')).toBeInTheDocument()
    expect(screen.getByLabelText('Pipeline state: CI')).toBeInTheDocument()

    useUIStore.getState().setLocale('zh-CN')
    rerender(<StateStepper state="WAITING_CI" />)
    expect(screen.getByText('校验')).toBeInTheDocument()
    expect(screen.getByText('同步')).toBeInTheDocument()
    expect(screen.getByText('合入')).toBeInTheDocument()
    expect(screen.getByLabelText('流水线阶段：CI')).toBeInTheDocument()
    useUIStore.getState().setLocale('en')
  })
})

describe('Theme & Accent defaults', () => {
  it('defaults to light theme and supports accent preset switching', () => {
    expect(useUIStore.getState().theme).toBe('light')
    useUIStore.getState().setAccent('sakura')
    expect(document.documentElement.dataset.accent).toBe('sakura')
    useUIStore.getState().setAccent('cobalt')
  })
})

describe('App workbench, dashboard analytics & auth gate', () => {
  beforeEach(() => {
    vi.restoreAllMocks()
    window.history.pushState({}, '', '/')
  })

  afterEach(() => {
    setAccessToken(null)
    useUIStore.getState().setUpdateModalOpen(false)
    cleanup()
  })

  it('renders auth gate with Forge OAuth2 button when oauth_forge_enabled is true', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn().mockImplementation((input: string | URL) => {
        const url = String(input)
        if (url.includes('/auth/refresh')) {
          return Promise.resolve({ ok: false, status: 401, text: async () => JSON.stringify({ code: 'unauthorized' }) })
        }
        return Promise.resolve({
          ok: true,
          status: 200,
          text: async () =>
            JSON.stringify({
              auth_required: true,
              authenticated: false,
              oauth_forge_enabled: true,
              forge_type: 'forgejo',
              admin_token_enabled: true,
            }),
        })
      }),
    )
    render(<App client={new QueryClient({ defaultOptions: { queries: { retry: false } } })} />)
    await waitFor(() => {
      expect(screen.getByText('MergeRail')).toBeInTheDocument()
      expect(screen.getByRole('button', { name: /Forgejo/i })).toBeInTheDocument()
    })
  })

  it('renders Passkey primary sign-in button when passkey_enabled and passkey_available are true', async () => {
    useUIStore.getState().setLocale('en')
    Object.defineProperty(window, 'isSecureContext', { value: true, configurable: true })
    Object.defineProperty(window, 'PublicKeyCredential', { value: class {}, configurable: true })
    Object.defineProperty(navigator, 'credentials', {
      value: { create: vi.fn(), get: vi.fn() },
      configurable: true,
    })

    vi.stubGlobal(
      'fetch',
      vi.fn().mockImplementation((input: string | URL) => {
        const url = String(input)
        if (url.includes('/auth/refresh')) {
          return Promise.resolve({ ok: false, status: 401, text: async () => JSON.stringify({ code: 'unauthorized' }) })
        }
        return Promise.resolve({
          ok: true,
          status: 200,
          text: async () =>
            JSON.stringify({
              auth_required: true,
              authenticated: false,
              oauth_forge_enabled: true,
              forge_type: 'gitea',
              admin_token_enabled: true,
              passkey_enabled: true,
              passkey_available: true,
            }),
        })
      }),
    )

    render(<App client={new QueryClient({ defaultOptions: { queries: { retry: false } } })} />)
    await waitFor(() => {
      expect(screen.getByRole('button', { name: /Sign in with Passkey/i })).toBeInTheDocument()
      expect(screen.getByRole('button', { name: /Sign in with Gitea/i })).toBeInTheDocument()
    })
  })

  it('uses 仪表盘 nav label and separates Brand home navigation from Check Updates dialog', async () => {
    const fetchMock = createFetchMock()
    vi.stubGlobal('fetch', fetchMock)
    useUIStore.getState().setLocale('zh-CN')
    window.history.pushState({}, '', '/queues')

    render(<App client={new QueryClient({ defaultOptions: { queries: { retry: false } } })} />)
    await waitFor(() => {
      expect(screen.queryByText('首页仪表盘')).not.toBeInTheDocument()
      expect(screen.queryByText('合并队列仪表盘')).not.toBeInTheDocument()
      expect(screen.getAllByText('仪表盘').length).toBeGreaterThanOrEqual(1)
    })

    // Clicking the brand link navigates to "/" without opening UpdateDialog.
    const brandLinks = screen.getAllByRole('link', { name: /MergeRail/i })
    fireEvent.click(brandLinks[0])
    await waitFor(() => {
      expect(window.location.pathname).toBe('/')
    })
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()

    // Clicking the separate version / check updates button opens UpdateDialog.
    const updateBtns = screen.getAllByRole('button', { name: /系统版本与自动更新|Version & Updates|检查更新/i })
    fireEvent.click(updateBtns[0])
    await waitFor(() => {
      expect(screen.getByRole('dialog')).toBeInTheDocument()
    })
  })

  it('renders dashboard impact metrics, ECharts containers, humanized activity, and time window switching', async () => {
    const fetchMock = createFetchMock()
    vi.stubGlobal('fetch', fetchMock)

    render(<App client={new QueryClient({ defaultOptions: { queries: { retry: false } } })} />)
    await waitFor(
      () => {
        expect(screen.getByText('Auto-merged PR #374')).toBeInTheDocument()
        expect(screen.getAllByText('v0.4.0').length).toBeGreaterThan(0)
        expect(screen.getByText('28')).toBeInTheDocument()
        expect(screen.getAllByText('7m').length).toBeGreaterThanOrEqual(2)
      },
      { timeout: 5000 },
    )

    // Switch time window to 24h and verify analytics endpoint is queried with window=24h.
    const btn24h = screen.getByRole('button', { name: /24 小时|24 Hours/ })
    fireEvent.click(btn24h)
    await waitFor(() => {
      expect(fetchMock).toHaveBeenCalledWith(expect.stringContaining('/api/v1/analytics?window=24h'), expect.anything())
    })
  })

  it('navigates to Queues History tab and renders ejected PR retry button', async () => {
    const fetchMock = createFetchMock()
    vi.stubGlobal('fetch', fetchMock)
    window.history.pushState({}, '', '/queues?tab=history')

    render(<App client={new QueryClient({ defaultOptions: { queries: { retry: false } } })} />)
    await waitFor(
      () => {
        expect(screen.getAllByText('fix: flaky smoke test').length).toBeGreaterThanOrEqual(1)
        expect(screen.getAllByRole('button', { name: /重新入队|Retry/ }).length).toBeGreaterThanOrEqual(1)
      },
      { timeout: 5000 },
    )
  })

  it('renders admin Security Audit nav link and lazy-loaded /audit route', async () => {
    useUIStore.getState().setLocale('en')
    const fetchMock = createFetchMock()
    vi.stubGlobal('fetch', fetchMock)
    window.history.pushState({}, '', '/audit')

    render(<App client={new QueryClient({ defaultOptions: { queries: { retry: false } } })} />)
    await waitFor(
      () => {
        expect(screen.getByRole('link', { name: /Security Audit/i })).toBeInTheDocument()
        expect(screen.getAllByText('Signed in via MERGERAIL_ADMIN_TOKEN').length).toBeGreaterThanOrEqual(1)
      },
      { timeout: 5000 },
    )
  })

  it('refreshes session when memoryAccessToken is expired and /auth/me returns unauthenticated', async () => {
    setAccessToken('expired.jwt.token')
    const fetchMock = vi.fn().mockImplementation((input: string | URL) => {
      const url = String(input)
      if (url.includes('/api/v1/auth/me')) {
        return Promise.resolve({
          ok: true,
          status: 200,
          text: async () =>
            JSON.stringify({
              auth_required: true,
              authenticated: false,
              oauth_forge_enabled: true,
              forge_type: 'gitea',
              admin_token_enabled: true,
            }),
        })
      }
      if (url.includes('/api/v1/auth/refresh')) {
        return Promise.resolve({
          ok: true,
          status: 200,
          text: async () =>
            JSON.stringify({
              auth_required: true,
              authenticated: true,
              access_token: 'fresh.jwt.token',
              token_type: 'Bearer',
              expires_in: 900,
              user: {
                id: 1,
                username: 'alice',
                display_name: 'Alice',
                role: 'admin',
                source: 'gitea_oauth',
                disabled: false,
              },
              capabilities: ['dashboard.read', 'repos.read'],
            }),
        })
      }
      return Promise.resolve({ ok: true, status: 200, text: async () => '{}' })
    })
    vi.stubGlobal('fetch', fetchMock)

    const status = await api.getAuthStatus()
    expect(status.authenticated).toBe(true)
    expect(status.user?.username).toBe('alice')
    expect(getAccessToken()).toBe('fresh.jwt.token')
  })

  it('auto-refreshes /api/v1/auth/sessions on 401 and preserves token on transient 503 refresh error', async () => {
    setAccessToken('stale.jwt.token')
    let sessionsAttempts = 0
    const fetchMock = vi.fn().mockImplementation((input: string | URL) => {
      const url = String(input)
      if (url.includes('/api/v1/auth/sessions')) {
        sessionsAttempts++
        if (sessionsAttempts === 1) {
          return Promise.resolve({ ok: false, status: 401, text: async () => JSON.stringify({ code: 'unauthorized' }) })
        }
        return Promise.resolve({ ok: true, status: 200, text: async () => JSON.stringify({ sessions: [] }) })
      }
      if (url.includes('/api/v1/auth/refresh')) {
        return Promise.resolve({
          ok: true,
          status: 200,
          text: async () =>
            JSON.stringify({
              auth_required: true,
              authenticated: true,
              access_token: 'recovered.jwt.token',
              token_type: 'Bearer',
              expires_in: 900,
            }),
        })
      }
      return Promise.resolve({ ok: true, status: 200, text: async () => '{}' })
    })
    vi.stubGlobal('fetch', fetchMock)

    const res = await api.listAuthSessions()
    expect(res.sessions).toEqual([])
    expect(sessionsAttempts).toBe(2)
    expect(getAccessToken()).toBe('recovered.jwt.token')

    // Transient 503 on refresh must NOT wipe memoryAccessToken or resolve unauthenticated.
    vi.stubGlobal(
      'fetch',
      vi.fn().mockImplementation((input: string | URL) => {
        const url = String(input)
        if (url.includes('/api/v1/auth/me')) {
          return Promise.resolve({
            ok: true,
            status: 200,
            text: async () => JSON.stringify({ auth_required: true, authenticated: false }),
          })
        }
        return Promise.resolve({ ok: false, status: 503, text: async () => JSON.stringify({ code: 'unavailable' }) })
      }),
    )
    await expect(api.getAuthStatus()).rejects.toThrow(/temporarily unavailable/i)
    expect(getAccessToken()).toBe('recovered.jwt.token')
  })

  it('supports linking and unlinking Gitea repos from ReposPage', async () => {
    useUIStore.getState().setLocale('en')
    window.history.pushState({}, '', '/repos')
    const linkCalls: Array<{ url: string; method: string }> = []
    vi.stubGlobal(
      'fetch',
      vi.fn().mockImplementation((input: string | URL, init?: RequestInit) => {
        const url = String(input)
        const method = init?.method ?? 'GET'
        if (url.includes('/link')) {
          linkCalls.push({ url, method })
          if (method === 'POST') {
            return Promise.resolve({
              ok: true,
              status: 200,
              text: async () =>
                JSON.stringify({
                  ok: true,
                  repo_full_name: 'acme/private-svc',
                  managed: true,
                  bot_collaborator_granted: true,
                  labels_created: [],
                  batch_prerequisites_enabled: false,
                  warnings: [],
                }),
            })
          }
          return Promise.resolve({
            ok: true,
            status: 200,
            text: async () => JSON.stringify({ ok: true, message: 'unlinked' }),
          })
        }
        if (url.includes('/api/v1/auth/me')) {
          return Promise.resolve({
            ok: true,
            status: 200,
            text: async () =>
              JSON.stringify({
                auth_required: true,
                authenticated: true,
                user: {
                  id: 1,
                  username: 'admin',
                  display_name: 'Admin',
                  role: 'admin',
                  source: 'gitea_oauth',
                  disabled: false,
                },
                capabilities: [
                  'dashboard.read',
                  'repos.read',
                  'repos.write',
                  'policies.read',
                  'policies.write',
                  'users.manage',
                ],
              }),
          })
        }
        if (url.includes('/api/v1/repos/available')) {
          return Promise.resolve({
            ok: true,
            status: 200,
            text: async () =>
              JSON.stringify({
                bot_login: 'merge-queue-bot',
                oauth_token_available: true,
                repos: [
                  {
                    full_name: 'acme/private-svc',
                    default_branch: 'main',
                    private: true,
                    archived: false,
                    mirror: false,
                    bot_accessible: false,
                    managed: false,
                  },
                ],
              }),
          })
        }
        if (url.includes('/api/v1/repos')) {
          return Promise.resolve({
            ok: true,
            status: 200,
            text: async () =>
              JSON.stringify({
                repos: [
                  {
                    full_name: 'acme/app',
                    default_branch: 'main',
                    default_merge_style: 'merge',
                    managed: true,
                    paused: false,
                    dry_run: false,
                    pool_name: 'default',
                    has_branch_protection: true,
                    status_check_enabled: true,
                    block_on_outdated_branch: true,
                    block_admin_merge_override: false,
                    batch_compatible: true,
                    status_check_contexts: [],
                  },
                ],
              }),
          })
        }
        if (url.includes('/api/v1/policies/pools')) {
          return Promise.resolve({ ok: true, status: 200, text: async () => JSON.stringify({ pools: [] }) })
        }
        return Promise.resolve({ ok: true, status: 200, text: async () => JSON.stringify({}) })
      }),
    )

    render(<App client={new QueryClient({ defaultOptions: { queries: { retry: false } } })} />)
    await waitFor(() => {
      expect(screen.getAllByText('acme/app').length).toBeGreaterThanOrEqual(1)
    })

    fireEvent.click(screen.getByRole('button', { name: /Link Repository/i }))
    await waitFor(() => {
      expect(screen.getByText('acme/private-svc')).toBeInTheDocument()
    })
    fireEvent.click(screen.getByText('acme/private-svc'))
    fireEvent.click(screen.getByRole('button', { name: /Link Repository/i }))
    await waitFor(() => {
      expect(linkCalls.some((c) => c.method === 'POST' && c.url.includes('/api/v1/repos/acme/private-svc/link'))).toBe(
        true,
      )
    })

    // Unlink existing managed repo via row overflow actions menu.
    const moreBtns = screen.getAllByRole('button', { name: 'More actions: acme/app' })
    fireEvent.pointerDown(moreBtns[0])
    fireEvent.click(moreBtns[0])
    fireEvent.click(await screen.findByRole('menuitem', { name: /^Unlink$/i }))
    await waitFor(() => {
      expect(screen.getByText(/Unlink repository from merge queue/i)).toBeInTheDocument()
    })
    const confirmUnlinkBtns = screen.getAllByRole('button', { name: /^Unlink$/i })
    fireEvent.click(confirmUnlinkBtns[confirmUnlinkBtns.length - 1])
    await waitFor(() => {
      expect(linkCalls.some((c) => c.method === 'DELETE' && c.url.includes('/api/v1/repos/acme/app/link'))).toBe(true)
    })
  })

  it('mints least-privilege AI tuner token and renders CLI and MCP config tabs in AccessControlPage', async () => {
    useUIStore.getState().setLocale('en')
    window.history.pushState({}, '', '/access')
    const createdBodies: Array<{ name?: string; role?: string; scopes?: string[] }> = []

    vi.stubGlobal(
      'fetch',
      vi.fn().mockImplementation((input: string | URL, init?: RequestInit) => {
        const url = String(input)
        const method = init?.method ?? 'GET'
        if (url.includes('/api/v1/auth/me')) {
          return Promise.resolve({
            ok: true,
            status: 200,
            text: async () =>
              JSON.stringify({
                auth_required: true,
                authenticated: true,
                user: {
                  id: 1,
                  username: 'admin',
                  display_name: 'Admin',
                  role: 'admin',
                  source: 'gitea_oauth',
                  disabled: false,
                },
                capabilities: ['dashboard.read', 'users.manage'],
              }),
          })
        }
        if (url.includes('/api/v1/auth/tokens') && method === 'POST') {
          const parsed = JSON.parse(String(init?.body ?? '{}')) as { name?: string; role?: string; scopes?: string[] }
          createdBodies.push(parsed)
          return Promise.resolve({
            ok: true,
            status: 201,
            text: async () =>
              JSON.stringify({
                token: {
                  id: 7,
                  name: parsed.name ?? 'ai-policy-tuner',
                  user_id: 1,
                  username: 'admin',
                  role: parsed.role ?? 'admin',
                  scopes: parsed.scopes ?? [],
                  token_prefix: 'mrk_12345678',
                  created_at: new Date().toISOString(),
                },
                plain_token: 'mrk_1234567890abcdef',
              }),
          })
        }
        if (url.includes('/api/v1/auth/tokens')) {
          return Promise.resolve({ ok: true, status: 200, text: async () => JSON.stringify({ tokens: [] }) })
        }
        if (url.includes('/api/v1/auth/sessions')) {
          return Promise.resolve({ ok: true, status: 200, text: async () => JSON.stringify({ sessions: [] }) })
        }
        if (url.includes('/api/v1/users')) {
          return Promise.resolve({ ok: true, status: 200, text: async () => JSON.stringify({ users: [] }) })
        }
        return Promise.resolve({ ok: true, status: 200, text: async () => JSON.stringify({}) })
      }),
    )

    render(<App client={new QueryClient({ defaultOptions: { queries: { retry: false } } })} />)
    const tokensTab = await screen.findByRole('tab', { name: /Service API Tokens/i })
    fireEvent.mouseDown(tokensTab)
    fireEvent.click(tokensTab)

    const openCreateBtn = await screen.findByTestId('open-create-token-btn')
    fireEvent.click(openCreateBtn)

    const tunerPresetBtn = await screen.findByRole('button', { name: /Headless AI Policy Tuner/i })
    fireEvent.click(tunerPresetBtn)
    const dialog = screen.getByRole('dialog')
    const submitBtn = dialog.querySelector('button[type="submit"]')
    expect(submitBtn).not.toBeNull()
    fireEvent.click(submitBtn as HTMLButtonElement)

    await waitFor(() => {
      expect(screen.getByText('mrk_1234567890abcdef')).toBeInTheDocument()
    })
    const createdBody = createdBodies[0]
    expect(createdBody?.scopes).toContain('policies.write')
    expect(createdBody?.scopes).toContain('repos.write')
    expect(createdBody?.scopes).not.toContain('users.manage')
    expect(createdBody?.scopes).not.toContain('system.update')

    expect(screen.getByRole('tab', { name: /CLI \(mergerail\)/i })).toBeInTheDocument()
    const mcpTab = screen.getByRole('tab', { name: /Remote MCP \(HTTP\)/i })
    fireEvent.mouseDown(mcpTab)
    fireEvent.click(mcpTab)
    await waitFor(() => {
      expect(screen.getByText(/"mcpServers"/)).toBeInTheDocument()
    })
  })

  it('mounts interactive RealtimeStatusBadge in AppShell header, hides Dashboard Refresh, renames Repos sync, and protects dirty PoliciesPage edits', async () => {
    useUIStore.getState().setLocale('en')
    const streamRef: { onStatus?: (s: eventStream.RealtimeConnectionStatus) => void } = {}
    const connectSpy = vi.spyOn(eventStream, 'connectEventStream').mockImplementation((opts) => {
      streamRef.onStatus = opts.onStatus
      opts.onStatus('reconnecting')
      return () => {}
    })

    const fetchMock = createFetchMock()
    vi.stubGlobal('fetch', fetchMock)

    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    render(<App client={client} />)

    // Header RealtimeStatusBadge renders and clicking while reconnecting restarts SSE stream.
    const badge = await screen.findByTestId('realtime-status-badge')
    expect(badge.tagName).toBe('BUTTON')
    expect(badge).toHaveAttribute('data-status', 'reconnecting')
    expect(screen.queryByRole('button', { name: /^Refresh$/i })).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: /Reconcile All/i })).toBeInTheDocument()

    fireEvent.click(badge)
    expect(connectSpy).toHaveBeenCalledTimes(2)

    // When connected, badge becomes a non-clickable status pill.
    streamRef.onStatus?.('connected')
    await waitFor(() => {
      const liveBadge = screen.getByTestId('realtime-status-badge')
      expect(liveBadge.tagName).toBe('SPAN')
      expect(liveBadge).toHaveAttribute('data-status', 'connected')
    })

    // Navigate to /repos -> Sync from Forge button replaces generic Refresh.
    fireEvent.click(screen.getByRole('link', { name: /Repositories/i }))
    expect(await screen.findByRole('button', { name: /Sync from Forge/i })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /^Refresh$/i })).not.toBeInTheDocument()

    // Navigate to /policies -> verify dirty-form protection against remote SSE policy updates.
    const basePolicy = {
      version: 2,
      enabled: true,
      dry_run: false,
      enrollment_mode: 'label' as const,
      merge_method: 'auto' as const,
      update_style: 'merge' as const,
      delete_branch_after_merge: 'repo_default' as const,
      required_checks_mode: 'branch_protection' as const,
      on_active_push: 'reverify' as const,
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
      batch_fallback_strategy: 'bisect' as const,
      batch_commit_style: 'merge' as const,
      labels: { queue: 'merge-queue', failed: 'merge-queue:failed' },
      priority_weights: {},
      repo_allowlist: ['acme/*'],
      repo_denylist: [],
      superseded_main_workflows: ['ci.yml'],
      hold_labels: ['wip'],
    }
    vi.spyOn(api, 'getGlobalPolicy')
      .mockResolvedValueOnce(basePolicy)
      .mockResolvedValueOnce({ ...basePolicy, version: 3, repo_allowlist: ['remote/*'] })
    vi.spyOn(api, 'listPools').mockResolvedValue({ pools: [] })
    vi.spyOn(api, 'listRepoOverrides').mockResolvedValue({ overrides: [] })

    fireEvent.click(screen.getByRole('link', { name: /Policies & Pools/i }))
    const allowInput = (await screen.findByDisplayValue('acme/*')) as HTMLInputElement
    fireEvent.change(allowInput, { target: { value: 'acme/*, local/*' } })
    expect(screen.getByText('Unsaved changes')).toBeInTheDocument()

    await client.invalidateQueries({ queryKey: ['policy-global'] })
    expect(await screen.findByTestId('policies-remote-update-banner')).toBeInTheDocument()
    expect(allowInput.value).toBe('acme/*, local/*')

    fireEvent.click(screen.getByRole('button', { name: 'Reload latest' }))
    await waitFor(() => {
      expect(allowInput.value).toBe('remote/*')
      expect(screen.queryByTestId('policies-remote-update-banner')).not.toBeInTheDocument()
    })
  })
})
