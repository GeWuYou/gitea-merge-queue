import type { ReactNode } from 'react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { MemoryRouter } from 'react-router-dom'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { api, type AuditEvent, type DiagnosticBriefResponse, type RepoDiagnostic } from '@/api/client'
import { formatDateTime } from '@/lib/utils'
import { useUIStore } from '@/stores/uiStore'
import { RepoOnboardingDialog } from './RepoOnboardingDialog'
import { ReposPage } from './ReposPage'

const fullName = 'example/sample'
const head = 'f123456789abc'
const observation: AuditEvent = {
  id: '0195b4e2-3d9a-7000-8000-000000000012',
  kind: 'dry_run_merge_ready',
  message: 'Current PR checks passed',
  repo_full_name: fullName,
  pr_number: 17,
  head_sha: head,
  created_at: '2026-12-19T09:05:00Z',
}
const repo: RepoDiagnostic = {
  full_name: fullName,
  default_branch: 'main',
  default_merge_style: 'merge',
  managed: true,
  paused: false,
  dry_run: true,
  pool_name: 'shared',
  has_branch_protection: true,
  status_check_enabled: true,
  block_on_outdated_branch: true,
  block_admin_merge_override: true,
  status_check_contexts: ['CI / verify'],
  html_url: 'https://forge.example/example/sample',
}

function brief(enqueuedAt = '2026-12-19T09:00:00Z'): DiagnosticBriefResponse {
  return {
    version: 'test',
    bot_login: 'queue-bot',
    forge_type: 'gitea',
    forge_url: 'https://forge.example',
    window: '24h',
    generated_at: '2026-12-19T10:00:00Z',
    global_policy: { enabled: true } as DiagnosticBriefResponse['global_policy'],
    pools: [{ name: 'shared', enabled: true, max_active: 1, active_count: 0, queued_count: 1, repo_patterns: ['*'] }],
    analytics_summary: {} as DiagnosticBriefResponse['analytics_summary'],
    ejection_reasons: [],
    recommendations: [],
    repos: [repo],
    live_queues: [
      {
        repo_full_name: fullName,
        pool_name: 'shared',
        paused: false,
        dry_run: true,
        enrollment_mode: 'label',
        items: [
          {
            id: '0195b4e2-3d9a-7000-8000-000000000042',
            repo_full_name: fullName,
            pr_number: 17,
            base_branch: 'main',
            head_branch: 'pilot',
            head_sha: head,
            title: 'Pilot',
            state: 'QUEUED',
            priority_weight: 0,
            enqueued_at: enqueuedAt,
            updated_at: observation.created_at,
          },
        ],
      },
    ],
  }
}

function renderWithProviders(content: ReactNode) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return render(
    <MemoryRouter>
      <QueryClientProvider client={client}>{content}</QueryClientProvider>
    </MemoryRouter>,
  )
}

describe('repository setup check', () => {
  beforeEach(() => {
    useUIStore.getState().setLocale('en')
    vi.spyOn(api, 'getAuthStatus').mockResolvedValue({
      auth_required: true,
      authenticated: true,
      capabilities: ['dashboard.read', 'events.read', 'repos.write', 'policies.write'],
    })
  })

  afterEach(() => {
    cleanup()
    vi.restoreAllMocks()
    vi.useRealTimers()
  })

  it('shows PR and commit evidence without confirming webhook delivery', async () => {
    const check = vi.spyOn(api, 'getDiagnosticBrief').mockResolvedValue(brief())
    const events = vi.spyOn(api, 'listEvents').mockResolvedValue({ events: [observation], total: 1 })
    const savePolicy = vi.spyOn(api, 'upsertRepoOverride')

    renderWithProviders(<RepoOnboardingDialog initialRepo={fullName} onClose={vi.fn()} onRestoreFocus={vi.fn()} />)

    expect(await screen.findByText('Checks observed')).toBeVisible()
    expect(screen.getByText('PR #17')).toBeVisible()
    expect(screen.getByText(head)).toBeVisible()
    expect(screen.getByText('CI / verify')).toBeVisible()
    const webhook = screen.getByRole('heading', { name: 'Webhook delivery' }).closest('li')!
    expect(within(webhook).getByText('To verify')).toBeVisible()
    expect(screen.getByRole('link', { name: 'View audit evidence' })).toHaveAttribute(
      'href',
      '/events?repo=example%2Fsample&pr=17&kind=dry_run_merge_ready',
    )
    expect(screen.getByRole('link', { name: 'Open policies' })).toHaveAttribute('href', '/policies?tab=repos')
    expect(check).toHaveBeenCalledWith({ repo: fullName, window: '24h' })
    expect(events).toHaveBeenCalledWith({ repo: fullName, kind: 'dry_run_merge_ready', limit: 1 })
    expect(savePolicy).not.toHaveBeenCalled()
  })

  it('distinguishes a past observation from the current enrollment of the same commit', async () => {
    vi.spyOn(api, 'getDiagnosticBrief').mockResolvedValue(brief('2026-12-19T09:30:00Z'))
    vi.spyOn(api, 'listEvents').mockResolvedValue({ events: [observation], total: 1 })

    renderWithProviders(<RepoOnboardingDialog initialRepo={fullName} onClose={vi.fn()} onRestoreFocus={vi.fn()} />)

    expect(await screen.findByText('Past observation')).toBeVisible()
    expect(screen.queryByText('Checks observed')).not.toBeInTheDocument()
  })

  it.each([
    { repoName: fullName, stale: false, label: 'Acceptance recorded' },
    { repoName: fullName, stale: true, label: 'Past receipt' },
    { repoName: 'example/other', stale: false, label: 'To verify' },
  ])(
    'renders the webhook receipt as $label and keeps the Forge verification step',
    async ({ repoName, stale, label }) => {
      vi.spyOn(api, 'getDiagnosticBrief').mockResolvedValue({
        ...brief(),
        repo_webhook_evidence: {
          repo_full_name: repoName,
          event: 'pull_request',
          received_at: '2026-12-19T09:05:00Z',
          stale,
        },
      })
      vi.spyOn(api, 'listEvents').mockResolvedValue({ events: [], total: 0 })
      renderWithProviders(<RepoOnboardingDialog initialRepo={fullName} onClose={vi.fn()} onRestoreFocus={vi.fn()} />)

      const webhook = within((await screen.findByRole('heading', { name: 'Webhook delivery' })).closest('li')!)
      expect(webhook.getByText(label)).toBeVisible()
      expect(webhook.getByText(/verify the current hook/)).toBeVisible()
      expect(webhook.getByRole('link', { name: 'Open repository in Forge' })).toHaveAttribute('href', repo.html_url)
      if (repoName === fullName) {
        expect(webhook.getByText('pull_request')).toBeVisible()
        expect(webhook.getByText(formatDateTime('2026-12-19T09:05:00Z', 'en'))).toBeVisible()
      } else {
        expect(webhook.queryByText('pull_request')).not.toBeInTheDocument()
      }
    },
  )

  it('keeps manual checks bound to one repository and skips audit requests without permission', async () => {
    vi.mocked(api.getAuthStatus).mockResolvedValue({
      auth_required: true,
      authenticated: true,
      capabilities: ['dashboard.read'],
    })
    const check = vi.spyOn(api, 'getDiagnosticBrief').mockResolvedValue({ ...brief(), repos: [], live_queues: [] })
    const events = vi.spyOn(api, 'listEvents')
    renderWithProviders(<RepoOnboardingDialog initialRepo="" onClose={vi.fn()} onRestoreFocus={vi.fn()} />)

    const input = screen.getByRole('textbox', { name: 'Repository' })
    const submit = screen.getByRole('button', { name: 'Check repository' })
    fireEvent.change(input, { target: { value: 'example' } })
    fireEvent.click(submit)
    expect(screen.getByRole('alert')).toHaveTextContent('owner/repo')
    expect(check).not.toHaveBeenCalled()

    fireEvent.change(input, { target: { value: fullName } })
    fireEvent.click(submit)
    expect(await screen.findByText(/could not confirm access/)).toBeVisible()
    expect(await screen.findByText('Your account cannot read rehearsal audit evidence.')).toBeVisible()
    expect(screen.queryByRole('link', { name: 'Open policies' })).not.toBeInTheDocument()
    expect(check).toHaveBeenCalledExactlyOnceWith({ repo: fullName, window: '24h' })
    expect(events).not.toHaveBeenCalled()
  })

  it('starts new links in dry-run and offers a setup check for the linked repository', async () => {
    const scan = vi.spyOn(api, 'listRepos').mockResolvedValue({ repos: [] })
    vi.spyOn(api, 'listAvailableRepos').mockResolvedValue({
      bot_login: 'queue-bot',
      oauth_token_available: true,
      repos: [],
    })
    vi.spyOn(api, 'listPools').mockResolvedValue({ pools: [] })
    vi.spyOn(api, 'getDiagnosticBrief').mockResolvedValue(brief())
    vi.spyOn(api, 'listEvents').mockResolvedValue({ events: [], total: 0 })
    const link = vi.spyOn(api, 'linkRepo').mockResolvedValue({
      ok: true,
      repo_full_name: fullName,
      managed: true,
      bot_collaborator_granted: false,
      labels_created: [],
      batch_prerequisites_enabled: false,
      warnings: [],
    })
    renderWithProviders(<ReposPage />)

    fireEvent.click(screen.getByRole('button', { name: 'Link Repository' }))
    const dialog = within(screen.getByRole('dialog', { name: 'Link Forge Repository' }))
    expect(dialog.getByRole('switch', { name: 'Start in Dry-Run mode' })).toBeChecked()
    fireEvent.change(dialog.getByPlaceholderText('owner/repo'), { target: { value: fullName } })
    fireEvent.click(dialog.getByRole('button', { name: 'Link Repository' }))

    await waitFor(() =>
      expect(link).toHaveBeenCalledWith('example', 'sample', expect.objectContaining({ dry_run: true })),
    )
    await waitFor(() => expect(scan).toHaveBeenCalledTimes(2))
    const nextStep = await screen.findByRole('button', { name: 'Check linked repository' })
    expect(screen.queryByRole('dialog', { name: 'Repository setup check' })).not.toBeInTheDocument()
    fireEvent.click(nextStep)
    expect(await screen.findByRole('dialog', { name: 'Repository setup check' })).toBeVisible()
  })

  it('does not repeat the full repository scan during a minute at rest', async () => {
    vi.useFakeTimers()
    const scan = vi.spyOn(api, 'listRepos').mockResolvedValue({ repos: [repo] })
    renderWithProviders(<ReposPage />)
    for (const interval of [1, 30_000, 30_000]) {
      await act(async () => {
        await vi.advanceTimersByTimeAsync(interval)
      })
    }

    expect(scan).toHaveBeenCalledTimes(1)
    const timestamp = screen.getByText('Snapshot loaded').querySelector('time')?.dateTime
    expect(timestamp).toBeTruthy()
    scan.mockRejectedValueOnce(new Error('Forge fixture unavailable'))
    fireEvent.click(screen.getByRole('button', { name: 'Sync from Forge' }))
    await act(async () => {
      await vi.advanceTimersByTimeAsync(1)
    })
    expect(scan).toHaveBeenCalledTimes(2)
    expect(screen.getByRole('alert')).toHaveTextContent('Showing the last loaded repository snapshot.')
    expect(screen.getByText('Snapshot loaded').querySelector('time')?.dateTime).toBe(timestamp)
    fireEvent.click(screen.getByRole('button', { name: 'Sync from Forge' }))
    await act(async () => {
      await vi.advanceTimersByTimeAsync(1)
    })
    expect(scan).toHaveBeenCalledTimes(3)
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
  })
})
