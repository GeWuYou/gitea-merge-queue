import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { MemoryRouter, useLocation } from 'react-router-dom'
import { api, type RepoQueueView } from '@/api/client'
import { QueuesPage } from './QueuesPage'
import { useUIStore } from '@/stores/uiStore'

function LocationProbe() {
  const loc = useLocation()
  return <div data-testid="queues-loc">{`${loc.pathname}${loc.search}`}</div>
}

const sampleQueues: RepoQueueView[] = [
  {
    repo_full_name: 'acme/active-svc',
    pool_name: 'fast-ci',
    paused: false,
    dry_run: true,
    enrollment_mode: 'auto_ready',
    active_head: {
      id: '0195b4e2-3d9a-7000-8000-000000000001',
      repo_full_name: 'acme/active-svc',
      pr_number: 101,
      base_branch: 'main',
      head_branch: 'feat/x',
      head_sha: 'abcdef123456',
      title: 'feat: speed up build',
      state: 'WAITING_CI',
      priority_weight: 10,
      enqueued_at: '2026-12-19T09:00:00Z',
      updated_at: '2026-12-19T09:05:00Z',
    },
    items: [
      {
        id: '0195b4e2-3d9a-7000-8000-000000000002',
        repo_full_name: 'acme/active-svc',
        pr_number: 102,
        base_branch: 'main',
        head_branch: 'fix/y',
        head_sha: '123456abcdef',
        title: 'fix: minor cleanup',
        state: 'QUEUED',
        priority_weight: 5,
        enqueued_at: '2026-12-19T09:02:00Z',
        updated_at: '2026-12-19T09:03:00Z',
      },
    ],
  },
  {
    repo_full_name: 'acme/paused-svc',
    pool_name: 'default',
    paused: true,
    dry_run: false,
    enrollment_mode: 'label',
    items: [],
  },
  {
    repo_full_name: 'acme/idle-svc',
    pool_name: 'default',
    paused: false,
    dry_run: false,
    enrollment_mode: 'label',
    items: [],
  },
]

describe('QueuesPage segmented status filter', () => {
  beforeEach(() => {
    useUIStore.getState().setLocale('en')
    vi.spyOn(api, 'getAuthStatus').mockResolvedValue({
      auth_required: false,
      authenticated: true,
      capabilities: ['queues.read', 'queues.operate'],
    })
    vi.spyOn(api, 'listQueues').mockResolvedValue({ queues: sampleQueues })
    vi.spyOn(api, 'getAnalytics').mockResolvedValue({
      window: '30d',
      bucket_unit: 'day',
      generated_at: '2026-12-19T10:00:00Z',
      summary: {} as never,
      trends: [],
      repos: [],
      ejection_reasons: [],
      webhook: {} as never,
      runtime: {} as never,
    })
  })

  afterEach(() => {
    cleanup()
    vi.restoreAllMocks()
  })

  it('filters repos by URL-synced segmented status bar with live counts and localized badges', async () => {
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    render(
      <MemoryRouter initialEntries={['/queues']}>
        <QueryClientProvider client={client}>
          <QueuesPage />
          <LocationProbe />
        </QueryClientProvider>
      </MemoryRouter>,
    )

    expect(await screen.findByText('acme/active-svc')).toBeInTheDocument()
    expect(screen.getByText('acme/paused-svc')).toBeInTheDocument()
    expect(screen.getByText('acme/idle-svc')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /^Refresh$/i })).not.toBeInTheDocument()
    expect(screen.queryByTestId('realtime-status-badge')).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: /Reconcile All/i })).toBeInTheDocument()

    // Localized pool, dry-run, and weight badges
    expect(screen.getByText('Pool: fast-ci')).toBeInTheDocument()
    expect(screen.getByText('Dry-Run')).toBeInTheDocument()
    expect(screen.getByText('Weight 5')).toBeInTheDocument()

    const allBtn = screen.getByRole('button', { name: 'All (3)' })
    const activeBtn = screen.getByRole('button', { name: 'Active (1)' })
    const pausedBtn = screen.getByRole('button', { name: 'Paused (1)' })
    expect(allBtn).toHaveAttribute('aria-pressed', 'true')

    // Switch to Active
    fireEvent.click(activeBtn)
    await waitFor(() => {
      expect(screen.getByTestId('queues-loc')).toHaveTextContent('/queues?status=active')
      expect(screen.getByText('acme/active-svc')).toBeInTheDocument()
      expect(screen.queryByText('acme/paused-svc')).not.toBeInTheDocument()
      expect(screen.queryByText('acme/idle-svc')).not.toBeInTheDocument()
    })

    // Switch to Paused
    fireEvent.click(pausedBtn)
    await waitFor(() => {
      expect(screen.getByTestId('queues-loc')).toHaveTextContent('/queues?status=paused')
      expect(screen.getByText('acme/paused-svc')).toBeInTheDocument()
      expect(screen.queryByText('acme/active-svc')).not.toBeInTheDocument()
    })

    // Back to All removes ?status= param
    fireEvent.click(allBtn)
    await waitFor(() => {
      expect(screen.getByTestId('queues-loc')).toHaveTextContent('/queues')
      expect(screen.getByText('acme/idle-svc')).toBeInTheDocument()
    })
  })

  it('renders multi-slot speculative train batches alongside an active serial head', async () => {
    vi.spyOn(api, 'listQueues').mockResolvedValue({
      queues: [
        {
          repo_full_name: 'acme/train-svc',
          pool_name: 'fast-ci',
          paused: false,
          dry_run: false,
          enrollment_mode: 'auto_ready',
          batch_enabled: true,
          active_head: {
            id: '0195b4e2-3d9a-7000-8000-000000000010',
            repo_full_name: 'acme/train-svc',
            pr_number: 201,
            base_branch: 'main',
            head_branch: 'feat/head',
            head_sha: 'aaaa11112222',
            title: 'feat: serial head',
            state: 'WAITING_CI',
            priority_weight: 50,
            enqueued_at: '2026-12-19T09:00:00Z',
            updated_at: '2026-12-19T09:05:00Z',
          },
          active_batches: [
            {
              id: '0195b4e2-3d9a-7000-8000-000000000007',
              repo_full_name: 'acme/train-svc',
              base_branch: 'main',
              train_position: 1,
              batch_branch: 'mq-batch-0195b4e2-3d9a-7000-8000-000000000007',
              batch_pr_number: 210,
              batch_head_sha: 'bbbb33334444',
              state: 'WAITING_CI',
              member_prs: [202, 203],
              created_at: '2026-12-19T09:03:00Z',
              state_entered_at: '2026-12-19T09:03:00Z',
            },
          ],
          items: [],
        },
      ],
    })

    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    render(
      <MemoryRouter initialEntries={['/queues']}>
        <QueryClientProvider client={client}>
          <QueuesPage />
        </QueryClientProvider>
      </MemoryRouter>,
    )

    expect(await screen.findByText('acme/train-svc')).toBeInTheDocument()
    expect(screen.getByText('feat: serial head')).toBeInTheDocument()
    expect(screen.getByText('Active Batch B-0195b4e2-3d9a-7000-8000-000000000007')).toBeInTheDocument()
    expect(screen.getByText('Train slot 1')).toBeInTheDocument()
  })

  it('renders lane badges only when lane is non-empty and highlights shared barrier', async () => {
    vi.spyOn(api, 'listQueues').mockResolvedValue({
      queues: [
        {
          repo_full_name: 'acme/mono',
          pool_name: 'default',
          paused: false,
          dry_run: false,
          enrollment_mode: 'label',
          batch_enabled: true,
          active_head: {
            id: '0195b4e2-3d9a-7000-8000-000000000020',
            repo_full_name: 'acme/mono',
            pr_number: 301,
            base_branch: 'main',
            lane: 'backend',
            head_branch: 'feat/api',
            head_sha: '1111aaaa2222',
            title: 'feat: backend lane PR',
            state: 'WAITING_CI',
            priority_weight: 10,
            enqueued_at: '2026-12-19T09:00:00Z',
            updated_at: '2026-12-19T09:05:00Z',
          },
          active_batches: [
            {
              id: '0195b4e2-3d9a-7000-8000-000000000021',
              repo_full_name: 'acme/mono',
              base_branch: 'main',
              lane: 'frontend',
              batch_branch: 'mq-batch-0195b4e2-3d9a-7000-8000-000000000021',
              batch_pr_number: 310,
              batch_head_sha: '3333bbbb4444',
              state: 'WAITING_CI',
              member_prs: [302, 303],
              created_at: '2026-12-19T09:03:00Z',
              state_entered_at: '2026-12-19T09:03:00Z',
            },
          ],
          items: [
            {
              id: '0195b4e2-3d9a-7000-8000-000000000022',
              repo_full_name: 'acme/mono',
              pr_number: 304,
              base_branch: 'main',
              lane: 'shared',
              head_branch: 'chore/root',
              head_sha: '5555cccc6666',
              title: 'chore: shared barrier PR',
              state: 'QUEUED',
              priority_weight: 10,
              enqueued_at: '2026-12-19T09:04:00Z',
              updated_at: '2026-12-19T09:04:00Z',
            },
            {
              id: '0195b4e2-3d9a-7000-8000-000000000023',
              repo_full_name: 'acme/mono',
              pr_number: 305,
              base_branch: 'main',
              head_branch: 'fix/plain',
              head_sha: '7777dddd8888',
              title: 'fix: unlaned PR',
              state: 'QUEUED',
              priority_weight: 10,
              enqueued_at: '2026-12-19T09:05:00Z',
              updated_at: '2026-12-19T09:05:00Z',
            },
          ],
        },
      ],
    })

    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    render(
      <MemoryRouter initialEntries={['/queues']}>
        <QueryClientProvider client={client}>
          <QueuesPage />
        </QueryClientProvider>
      </MemoryRouter>,
    )

    expect(await screen.findByText('acme/mono')).toBeInTheDocument()
    const backendBadge = screen.getByText('lane: backend')
    const frontendBadge = screen.getByText('lane: frontend')
    const sharedBadge = screen.getByText('lane: shared')
    expect(backendBadge).toHaveClass('font-mono')
    expect(frontendBadge).toHaveClass('font-mono')
    expect(sharedBadge).toHaveClass('font-mono')
    expect(sharedBadge.className).toContain('--app-warning')
    expect(backendBadge.className).not.toContain('--app-warning')
    expect(screen.getAllByText(/^lane: /)).toHaveLength(3)
  })
})
