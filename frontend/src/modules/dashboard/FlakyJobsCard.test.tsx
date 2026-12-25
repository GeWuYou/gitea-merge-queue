import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { api } from '@/api/client'
import { useUIStore } from '@/stores/uiStore'
import { FlakyJobsCard } from './FlakyJobsCard'
import { RepoImpactCard } from './RepoImpactCard'

describe('Dashboard PR 6 enhancements (FlakyJobsCard & Repo Health Score)', () => {
  beforeEach(() => {
    useUIStore.getState().setLocale('en')
  })

  afterEach(() => {
    cleanup()
    vi.restoreAllMocks()
  })

  it('fetches flaky jobs leaderboard and copies suggested_glob on click', async () => {
    const writeText = vi.fn().mockResolvedValue(undefined)
    Object.defineProperty(navigator, 'clipboard', {
      value: { writeText },
      configurable: true,
    })
    vi.spyOn(api, 'getFlakyJobs').mockResolvedValue({
      window: '7d',
      generated_at: '2026-12-25T12:00:00Z',
      jobs: [
        {
          job_name: 'e2e-browser-chrome',
          repo_full_name: 'acme/web',
          retry_count: 5,
          failed_count: 2,
          suggested_glob: 'e2e-browser-*',
          last_seen_at: '2026-12-25T11:30:00Z',
        },
      ],
    })

    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    render(
      <QueryClientProvider client={client}>
        <FlakyJobsCard timeWindow="7d" selectedRepo="" refetchInterval={60_000} />
      </QueryClientProvider>,
    )

    const list = await screen.findByTestId('flaky-jobs-list')
    expect(list).toHaveTextContent('e2e-browser-chrome')
    expect(list).toHaveTextContent('acme/web')
    expect(list).toHaveTextContent('5 retries')
    expect(list).toHaveTextContent('2 failed')

    fireEvent.click(screen.getByRole('button', { name: /Copy suggested glob e2e-browser-\*/ }))
    await waitFor(() => {
      expect(writeText).toHaveBeenCalledWith('e2e-browser-*')
    })
  })

  it('displays Repo Health Score grade, score, and deduction factors tooltip in RepoImpactCard', () => {
    render(
      <RepoImpactCard
        repos={[
          {
            repo_full_name: 'acme/api',
            pool_name: 'default',
            enrollment_mode: 'auto_ready',
            paused: false,
            dry_run: false,
            active_count: 1,
            queued_count: 2,
            merged_by_queue: 20,
            merged_externally: 1,
            ejected: 3,
            branch_updates: 6,
            cancelled_main_ci: 4,
            success_rate: 87,
            avg_lead_time_sec: 310,
            health_score: {
              score: 78,
              grade: 'C',
              factors: [{ code: 'ejection_rate', delta: -15, summary: 'High ejection rate' }],
            },
          },
        ]}
        selectedRepo=""
        onSelectRepo={vi.fn()}
        isLoading={false}
      />,
    )

    const badge = screen.getByTestId('repo-health-badge')
    expect(badge).toHaveTextContent('C · 78')
    expect(badge).toHaveAttribute('title', 'High ejection rate (-15)')
  })
})
