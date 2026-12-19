import type { ReactNode } from 'react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { MemoryRouter } from 'react-router-dom'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { api, type AuditEvent, type DiagnosticBriefResponse, type RepoDiagnostic } from '@/api/client'
import { useUIStore } from '@/stores/uiStore'
import { RepoOnboardingDialog } from './RepoOnboardingDialog'
import { ReposPage } from './ReposPage'

const fullName = 'example/sample'
const head = 'f123456789abc'
const observation: AuditEvent = {
  id: 12,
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
    live_queues: [{
      repo_full_name: fullName,
      pool_name: 'shared',
      paused: false,
      dry_run: true,
      enrollment_mode: 'label',
      items: [{
        id: 42,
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
      }],
    }],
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
      'href', '/events?repo=example%2Fsample&pr=17&kind=dry_run_merge_ready',
    )
    expect(screen.getByRole('link', { name: 'Open policies' })).toHaveAttribute('href', '/policies')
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
    vi.spyOn(api, 'listRepos').mockResolvedValue({ repos: [] })
    vi.spyOn(api, 'listAvailableRepos').mockResolvedValue({ bot_login: 'queue-bot', oauth_token_available: true, repos: [] })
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

    await waitFor(() => expect(link).toHaveBeenCalledWith('example', 'sample', expect.objectContaining({ dry_run: true })))
    const nextStep = await screen.findByRole('button', { name: 'Check linked repository' })
    expect(screen.queryByRole('dialog', { name: 'Repository setup check' })).not.toBeInTheDocument()
    fireEvent.click(nextStep)
    expect(await screen.findByRole('dialog', { name: 'Repository setup check' })).toBeVisible()
  })
})
