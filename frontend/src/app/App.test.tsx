import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { QueryClient } from '@tanstack/react-query'
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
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
        version: 'v0.3.0',
        bot_login: 'merge-queue-bot',
        gitea_url: 'https://gitea.example.com',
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
  it('renders all 4 pipeline stages', () => {
    render(<StateStepper state="WAITING_CI" />)
    expect(screen.getByText('Check')).toBeInTheDocument()
    expect(screen.getByText('Update')).toBeInTheDocument()
    expect(screen.getByText('CI')).toBeInTheDocument()
    expect(screen.getByText('Merge')).toBeInTheDocument()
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
    useUIStore.getState().setUpdateModalOpen(false)
    cleanup()
  })

  it('renders auth gate with Gitea OAuth2 button when oauth_gitea_enabled is true', async () => {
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
              oauth_gitea_enabled: true,
              admin_token_enabled: true,
            }),
        })
      }),
    )
    render(<App client={new QueryClient({ defaultOptions: { queries: { retry: false } } })} />)
    await waitFor(() => {
      expect(screen.getByText('Gitea Merge Queue')).toBeInTheDocument()
      expect(screen.getByRole('button', { name: /Gitea/i })).toBeInTheDocument()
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
    const brandLinks = screen.getAllByRole('link', { name: /Gitea Merge Queue/i })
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
    await waitFor(() => {
      expect(screen.getByText('Auto-merged PR #374')).toBeInTheDocument()
      expect(screen.getAllByText('v0.4.0').length).toBeGreaterThan(0)
      expect(screen.getByText('28')).toBeInTheDocument()
      expect(screen.getAllByText('7m').length).toBeGreaterThanOrEqual(2)
    })

    // Switch time window to 24h and verify analytics endpoint is queried with window=24h.
    const btn24h = screen.getByRole('button', { name: /24 小时|24 Hours/ })
    fireEvent.click(btn24h)
    await waitFor(() => {
      expect(fetchMock).toHaveBeenCalledWith(
        expect.stringContaining('/api/v1/analytics?window=24h'),
        expect.anything(),
      )
    })
  })

  it('navigates to Queues History tab and renders ejected PR retry button', async () => {
    const fetchMock = createFetchMock()
    vi.stubGlobal('fetch', fetchMock)
    window.history.pushState({}, '', '/queues?tab=history')

    render(<App client={new QueryClient({ defaultOptions: { queries: { retry: false } } })} />)
    await waitFor(() => {
      expect(screen.getAllByText('fix: flaky smoke test').length).toBeGreaterThanOrEqual(1)
      expect(screen.getAllByRole('button', { name: /重新入队|Retry/ }).length).toBeGreaterThanOrEqual(1)
    })
  })
})
