import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it } from 'vitest'
import { RunnerPulseCard } from './RunnerPulseCard'

afterEach(cleanup)

describe('RunnerPulseCard', () => {
  it('renders live runner counts, stale warning badge, and label breakdown popover', () => {
    render(
      <RunnerPulseCard
        isLoading={false}
        topology={{
          probe_scope: 'admin',
          observed_at: '2026-12-22T18:00:00Z',
          online_count: 2,
          offline_count: 1,
          stale_count: 1,
          waiting_jobs_total: 5,
          running_jobs_total: 2,
          max_wait_sec: 125,
          runners: [
            {
              id: 1,
              name: 'linux-box-1',
              scope: 'admin',
              labels: ['ci-general'],
              status: 'online',
              busy: true,
              online: true,
              stale: false,
              ephemeral: false,
              observed_only: false,
            },
          ],
          label_backlogs: [
            {
              label: 'ci-general',
              online_runners: 2,
              busy_runners: 1,
              waiting_jobs: 5,
              running_jobs: 2,
              max_wait_sec: 125,
            },
          ],
          repo_backlogs: [],
        }}
      />,
    )

    expect(screen.getByTestId('runner-pulse-card')).toBeInTheDocument()
    expect(screen.getByTestId('runner-stale-badge')).toHaveTextContent('1')
    expect(screen.getByText('linux-box-1')).toBeInTheDocument()

    const trigger = screen.getByRole('button', { name: /label/i })
    fireEvent.click(trigger)
    expect(screen.getByTestId('runner-label-breakdown-popover')).toHaveTextContent('ci-general')
  })

  it('renders observed badge in non-admin repo_jobs_only mode', () => {
    render(
      <RunnerPulseCard
        isLoading={false}
        topology={{
          probe_scope: 'repo_jobs_only',
          observed_at: '2026-12-22T18:00:00Z',
          online_count: 1,
          offline_count: 0,
          stale_count: 0,
          waiting_jobs_total: 0,
          running_jobs_total: 1,
          max_wait_sec: 0,
          runners: [
            {
              id: 7,
              name: 'worker-7',
              scope: 'observed',
              labels: ['linux'],
              status: 'online',
              busy: true,
              online: true,
              stale: false,
              ephemeral: false,
              observed_only: true,
            },
            {
              id: 8,
              name: 'worker-quiet',
              scope: 'observed',
              labels: ['ci-heavy'],
              status: 'unverified',
              busy: false,
              online: false,
              stale: false,
              ephemeral: false,
              observed_only: true,
            },
          ],
          label_backlogs: [],
          repo_backlogs: [],
        }}
      />,
    )

    expect(screen.getByText('worker-7')).toBeInTheDocument()
    expect(screen.getByText('worker-quiet')).toBeInTheDocument()
    expect(screen.queryByText(/offline|离线/i)).not.toBeInTheDocument()
    expect(screen.queryByTestId('runner-stale-badge')).not.toBeInTheDocument()
  })
})
