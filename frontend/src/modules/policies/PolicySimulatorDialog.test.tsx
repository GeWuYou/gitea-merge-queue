import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { MemoryRouter } from 'react-router-dom'
import { api } from '@/api/client'
import { useUIStore } from '@/stores/uiStore'
import { PoliciesPage } from './PoliciesPage'
import { buildRepoOverridePayload } from './policyHelpers'

describe('Policies PR 6 enhancements (preempt_on_urgent & PolicySimulatorDialog)', () => {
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
      capabilities: ['policies.read', 'policies.write', 'repos.read'],
    })
    vi.spyOn(api, 'getGlobalPolicy').mockResolvedValue({
      version: 2,
      enabled: true,
      dry_run: false,
      preempt_on_urgent: false,
      enrollment_mode: 'label',
      hold_labels: ['wip'],
      labels: { queue: 'merge-queue', failed: 'merge-queue-failed' },
      priority_weights: { 'priority/urgent': 10 },
      merge_method: 'fast-forward-only',
      update_style: 'merge',
      delete_branch_after_merge: 'repo_default',
      required_checks_mode: 'branch_protection',
      on_active_push: 'reverify',
      max_active_push_retries: 3,
      ci_appear_timeout_sec: 120,
      ci_timeout_min: 30,
      reconcile_active_sec: 10,
      reconcile_idle_sec: 60,
      cancel_superseded_main_ci: true,
      superseded_main_workflows: [],
      repo_allowlist: ['acme/*'],
      repo_denylist: [],
      batch_enabled: true,
      batch_max_size: 4,
      batch_min_wait_sec: 30,
      batch_fallback_strategy: 'bisect',
      batch_commit_style: 'merge',
    })
    vi.spyOn(api, 'listRepos').mockResolvedValue({
      repos: [
        {
          full_name: 'acme/app',
          default_branch: 'main',
          managed: true,
          pool_name: 'default',
          paused: false,
          dry_run: false,
          enrollment_mode: 'label',
          default_merge_style: 'fast-forward-only',
          has_branch_protection: true,
          status_check_enabled: true,
          status_check_contexts: ['ci'],
          block_on_outdated_branch: true,
          required_approvals: 0,
          block_admin_merge_override: true,
          allow_fast_forward_only_merge: true,
          allow_manual_merge: true,
          autodetect_manual_merge: true,
          batch_compatible: true,
        },
      ],
    })
  })

  afterEach(() => {
    cleanup()
    vi.restoreAllMocks()
  })

  it('includes preempt_on_urgent in RepoOverride payload builder', () => {
    const payload = buildRepoOverridePayload({
      fullName: 'acme/app',
      paused: false,
      enrollmentMode: '',
      mergeMethod: '',
      updateStyle: '',
      deleteBranch: '',
      ciTimeoutMin: '',
      ciQueueWaitTimeoutMin: '',
      ciEarlyFailFast: 'inherit',
      ciFlakyRetryMax: '',
      ciFlakyRetryMaxFailedJobs: '',
      ciFlakyRetryJobPatterns: '',
      runnerBackpressureEnabled: 'inherit',
      runnerBackpressureThreshold: '',
      batchMaxSize: '',
      speculativeDepth: '',
      dryRun: 'inherit',
      cancelMain: 'inherit',
      cancelQueued: 'inherit',
      batchEnabled: 'inherit',
      preemptOnUrgent: 'true',
      prStatusComment: 'inherit',
      prCommandsEnabled: 'inherit',
      autoReadySkipFailedCI: 'inherit',
      botAuthors: '',
    })
    expect(payload.preempt_on_urgent).toBe(true)
  })

  it('opens PolicySimulatorDialog, runs simulatePolicy, and renders provenance, freeze, PRs, and batch preview', async () => {
    const simSpy = vi.spyOn(api, 'simulatePolicy').mockResolvedValue({
      repo_full_name: 'acme/app',
      base_branch: 'main',
      effective_policy: {
        version: 2,
        enabled: true,
        dry_run: false,
        enrollment_mode: 'label',
        hold_labels: ['wip'],
        labels: { queue: 'merge-queue', failed: 'merge-queue-failed' },
        priority_weights: { 'priority/urgent': 10 },
        merge_method: 'fast-forward-only',
        update_style: 'merge',
        delete_branch_after_merge: 'repo_default',
        required_checks_mode: 'branch_protection',
        on_active_push: 'reverify',
        max_active_push_retries: 3,
        ci_appear_timeout_sec: 120,
        ci_timeout_min: 30,
        reconcile_active_sec: 10,
        reconcile_idle_sec: 60,
        cancel_superseded_main_ci: true,
        superseded_main_workflows: [],
        repo_allowlist: [],
        repo_denylist: [],
        batch_enabled: true,
        batch_max_size: 4,
        batch_min_wait_sec: 30,
        batch_fallback_strategy: 'bisect',
        batch_commit_style: 'merge',
      },
      provenance: [
        { field: 'batch_enabled', value: true, source: 'repo_override' },
        { field: 'preempt_on_urgent', value: true, source: 'repo_file' },
      ],
      open_prs_evaluated: 3,
      eligible_prs: [
        {
          pr_number: 101,
          title: 'Urgent security patch',
          author: 'alice',
          base_branch: 'main',
          eligible: true,
          priority_weight: 5,
          priority_label: 'priority/urgent',
          urgent: true,
        },
      ],
      rejected_prs: [
        {
          pr_number: 102,
          title: 'Cyclic change',
          author: 'bob',
          base_branch: 'main',
          eligible: false,
          reason: 'Dependency cycle detected',
          priority_weight: 50,
          depends_on: [103],
          cycle_detected: true,
        },
      ],
      batch_preview: [{ base_branch: 'main', candidate_kind: 'priority', member_prs: [101] }],
      freeze_active: true,
      freeze_window_name: 'Weekend Release Freeze',
    })

    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    render(
      <MemoryRouter initialEntries={['/policies']}>
        <QueryClientProvider client={client}>
          <PoliciesPage />
        </QueryClientProvider>
      </MemoryRouter>,
    )

    // Preempt on urgent switch is rendered in GlobalPolicyTab
    const preemptSwitch = await screen.findByRole('switch', { name: /Preempt waiting batch on urgent PR/i })
    expect(preemptSwitch).toHaveAttribute('aria-checked', 'false')

    // Open Policy Simulator dialog
    fireEvent.click(screen.getByTestId('open-policy-simulator-btn'))
    expect(await screen.findByTestId('policy-simulator-dialog')).toBeInTheDocument()

    await waitFor(() => {
      expect(screen.getByRole('button', { name: 'Run Simulation' })).not.toBeDisabled()
    })
    fireEvent.click(screen.getByRole('button', { name: 'Run Simulation' }))

    const resultBox = await screen.findByTestId('policy-simulation-result')
    expect(simSpy).toHaveBeenCalledWith({ repo: 'acme/app', base_branch: undefined })
    expect(resultBox).toHaveTextContent('Weekend Release Freeze')
    expect(resultBox).toHaveTextContent('#101')
    expect(resultBox).toHaveTextContent('Urgent security patch')
    expect(resultBox).toHaveTextContent('Dependency Cycle')
    expect(resultBox).toHaveTextContent('Dependency cycle detected')
    expect(resultBox).toHaveTextContent('batch_enabled')
    expect(resultBox).toHaveTextContent('Repo Override')
    expect(resultBox).toHaveTextContent('.mergerail.toml')
  })
})
