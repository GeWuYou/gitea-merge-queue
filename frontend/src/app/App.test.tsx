import { describe, it, expect, vi, beforeEach } from 'vitest'
import { QueryClient } from '@tanstack/react-query'
import { render, screen, waitFor } from '@testing-library/react'
import { StateStepper } from '@/modules/dashboard/StateStepper'
import { useUIStore } from '@/stores/uiStore'
import { App } from './App'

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

describe('App workbench & auth gate', () => {
  beforeEach(() => {
    vi.restoreAllMocks()
  })

  it('renders auth gate when auth_required is true and not authenticated', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn().mockResolvedValue({
        ok: true,
        status: 200,
        text: async () => JSON.stringify({ auth_required: true, authenticated: false }),
      }),
    )
    render(<App client={new QueryClient({ defaultOptions: { queries: { retry: false } } })} />)
    await waitFor(() => {
      expect(screen.getByText('Gitea Merge Queue')).toBeInTheDocument()
    })
  })

  it('renders dashboard workbench with recent activity and version pill when authenticated', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn().mockImplementation((input: string | URL) => {
        const url = String(input)
        let body: unknown = {}
        if (url.includes('/auth/me')) {
          body = { auth_required: false, authenticated: true }
        } else if (url.includes('/overview')) {
          body = {
            version: 'v0.2.0',
            bot_login: 'merge-queue-bot',
            gitea_url: 'https://gitea.example.com',
            global_enabled: true,
            global_dry_run: false,
            active_heads: 0,
            total_queued: 0,
            merged_24h: 3,
            ejected_24h: 0,
            pools: [{ name: 'default', max_active: 1, active_count: 0, queued_count: 0, enabled: true, repo_patterns: ['*'] }],
          }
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
            current_version: 'v0.2.0',
            git_commit: '1234567',
            build_time: '2026-12-19T00:00:00Z',
            channel: 'stable',
            check_enabled: true,
            update_available: true,
            latest_version: '0.3.0',
            latest_tag: 'v0.3.0',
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
      }),
    )

    render(<App client={new QueryClient({ defaultOptions: { queries: { retry: false } } })} />)
    await waitFor(() => {
      expect(screen.getByText('Auto-merged PR #374')).toBeInTheDocument()
      expect(screen.getAllByText('v0.3.0').length).toBeGreaterThan(0)
    })
  })
})
