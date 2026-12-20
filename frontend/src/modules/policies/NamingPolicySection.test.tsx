import { useState } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import type { GlobalPolicy } from '@/api/client'
import { namingApi, type NamingCatalogResponse } from '@/api/naming'
import { TooltipProvider } from '@/components/ui/controls'
import { getMessages, type Locale } from '@/locales'
import { NamingPolicySection } from './NamingPolicySection'

const SAMPLE_CATALOG: NamingCatalogResponse = {
  scope: 'global',
  effective: [
    {
      slot: 'candidate_pr_title',
      template: '[MergeRail] {kind} {ref} · {members} → {base}',
      default_template: '[MergeRail] {kind} {ref} · {members} → {base}',
      source: 'default',
      raw_global: null,
      raw_toml: null,
      raw_override: null,
    },
    {
      slot: 'merge_commit_title',
      template: "Merge pull request '{title}' ({pr}) from {head} into {base}",
      default_template: "Merge pull request '{title}' ({pr}) from {head} into {base}",
      source: 'default',
      raw_global: null,
      raw_toml: null,
      raw_override: null,
    },
    {
      slot: 'merge_commit_body',
      template: '{trailers}',
      default_template: '{trailers}',
      source: 'default',
      raw_global: null,
      raw_toml: null,
      raw_override: null,
    },
    {
      slot: 'squash_commit_title',
      template: '{title} ({pr})',
      default_template: '{title} ({pr})',
      source: 'default',
      raw_global: null,
      raw_toml: null,
      raw_override: null,
    },
    {
      slot: 'squash_commit_body',
      template: '{trailers}',
      default_template: '{trailers}',
      source: 'default',
      raw_global: null,
      raw_toml: null,
      raw_override: null,
    },
  ],
  slots: [
    {
      slot: 'candidate_pr_title',
      label: 'Candidate PR Title',
      description: 'Title of ephemeral verification PRs.',
      default_template: '[MergeRail] {kind} {ref} · {members} → {base}',
      required_variables: ['members'],
      allowed_variables: ['ref', 'kind', 'members', 'count', 'base', 'first_title'],
      max_length: 200,
      allow_empty: false,
      allow_newlines: false,
      applies_to: 'ephemeral candidate PRs',
    },
    {
      slot: 'merge_commit_title',
      label: 'Merge Commit Title',
      description: 'Merge commit subject.',
      default_template: "Merge pull request '{title}' ({pr}) from {head} into {base}",
      required_variables: ['pr'],
      allowed_variables: ['ref', 'kind', 'base', 'pr', 'title', 'head'],
      max_length: 256,
      allow_empty: false,
      allow_newlines: false,
      applies_to: 'merge commits',
    },
    {
      slot: 'merge_commit_body',
      label: 'Merge Commit Body',
      description: 'Merge commit body.',
      default_template: '{trailers}',
      required_variables: [],
      allowed_variables: ['ref', 'kind', 'base', 'pr', 'title', 'head', 'trailers'],
      max_length: 2000,
      allow_empty: true,
      allow_newlines: true,
      applies_to: 'merge commits',
    },
    {
      slot: 'squash_commit_title',
      label: 'Squash Commit Title',
      description: 'Squash commit subject.',
      default_template: '{title} ({pr})',
      required_variables: ['pr'],
      allowed_variables: ['ref', 'kind', 'base', 'pr', 'title', 'head'],
      max_length: 256,
      allow_empty: false,
      allow_newlines: false,
      applies_to: 'squash commits',
    },
    {
      slot: 'squash_commit_body',
      label: 'Squash Commit Body',
      description: 'Squash commit body.',
      default_template: '{trailers}',
      required_variables: [],
      allowed_variables: ['ref', 'kind', 'base', 'pr', 'title', 'head', 'trailers'],
      max_length: 2000,
      allow_empty: true,
      allow_newlines: true,
      applies_to: 'squash commits',
    },
  ],
  variables: [
    {
      key: 'ref',
      name: '{ref}',
      example: 'B-11',
      description: 'Internal MergeRail ref',
      allowed_slots: [
        'candidate_pr_title',
        'merge_commit_title',
        'merge_commit_body',
        'squash_commit_title',
        'squash_commit_body',
      ],
      sanitized: false,
    },
    {
      key: 'members',
      name: '{members}',
      example: '#495, #496',
      description: 'Member PR numbers',
      allowed_slots: ['candidate_pr_title'],
      sanitized: false,
    },
    {
      key: 'base',
      name: '{base}',
      example: 'main',
      description: 'Target branch',
      allowed_slots: [
        'candidate_pr_title',
        'merge_commit_title',
        'merge_commit_body',
        'squash_commit_title',
        'squash_commit_body',
      ],
      sanitized: false,
    },
    {
      key: 'trailers',
      name: '{trailers}',
      example: 'MergeRail-Candidate: B-11',
      description: 'Git trailer',
      allowed_slots: ['merge_commit_body', 'squash_commit_body'],
      sanitized: false,
    },
  ],
  presets: [
    {
      id: 'mergerail_default',
      name: 'MergeRail Default',
      description:
        'Clear MergeRail prefix with kind, safe B-N reference, member PRs, Gitea-native merge subjects, and Git trailers.',
      templates: {
        candidate_pr_title: '[MergeRail] {kind} {ref} · {members} → {base}',
        merge_commit_title: "Merge pull request '{title}' ({pr}) from {head} into {base}",
        merge_commit_body: '{trailers}',
        squash_commit_title: '{title} ({pr})',
        squash_commit_body: '{trailers}',
      },
      examples: {},
    },
    {
      id: 'conventional',
      name: 'Conventional Commits',
      description: 'Conventional Commit titles.',
      templates: {},
      examples: {},
    },
    {
      id: 'passthrough',
      name: 'Single-PR Passthrough',
      description: 'Passthrough first title.',
      templates: {},
      examples: {},
    },
    {
      id: 'minimal_clean',
      name: 'Minimal (No Trailers)',
      description: 'Compact ASCII with no trailers.',
      templates: {},
      examples: {},
    },
  ],
  refs: [
    {
      prefix: 'B',
      entity: 'candidate',
      status: 'active',
      id_source: 'queue_batches.id',
      description: 'Verification candidate',
      example: 'B-11',
    },
  ],
  candidate_kinds: [{ kind: 'batch', status: 'active', description: 'Multi-PR batch' }],
  frozen_identifiers: [{ identifier: 'mq-batch-', kind: 'branch_prefix', description: 'Frozen prefix' }],
}

function makePolicy(): GlobalPolicy {
  return {
    version: 1,
    enabled: true,
    dry_run: false,
    enrollment_mode: 'label',
    merge_method: 'auto',
    update_style: 'merge',
    delete_branch_after_merge: 'repo_default',
    required_checks_mode: 'branch_protection',
    on_active_push: 'reverify',
    max_active_push_retries: 2,
    ci_appear_timeout_sec: 120,
    ci_timeout_min: 40,
    reconcile_active_sec: 15,
    reconcile_idle_sec: 180,
    cancel_superseded_main_ci: true,
    superseded_main_workflows: ['ci.yml'],
    labels: { queue: 'merge-queue', failed: 'merge-queue:failed' },
    hold_labels: ['wip'],
    priority_weights: {},
    repo_allowlist: ['*'],
    repo_denylist: [],
  }
}

function Harness({ locale = 'en' }: { locale?: Locale }) {
  const [form, setForm] = useState<GlobalPolicy>(makePolicy)
  return (
    <TooltipProvider>
      <NamingPolicySection form={form} canWritePolicies t={getMessages(locale)} locale={locale} onChange={setForm} />
    </TooltipProvider>
  )
}

describe('NamingPolicySection', () => {
  beforeEach(() => {
    vi.spyOn(namingApi, 'getCatalog').mockResolvedValue(SAMPLE_CATALOG)
    vi.spyOn(namingApi, 'preview').mockImplementation(async (req) => {
      if (req.template.includes('#{ref}')) {
        return {
          valid: false,
          slot: req.slot,
          rendered: '',
          truncated: false,
          sample_source: 'builtin_sample',
          sample_context: {
            ref: 'B-11',
            kind: 'batch',
            base_branch: 'main',
            member_prs: [495, 496],
            pr_number: 495,
            title: 'feat(core): ship',
            head_branch: 'feat/ship',
          },
          errors: [
            {
              code: 'naming.hash_before_internal_ref',
              slot: req.slot,
              variable: '#{ref}',
              offset: 0,
              message: 'forbidden # before {ref}',
              hint: 'Use {ref} without #.',
            },
          ],
        }
      }
      return {
        valid: true,
        slot: req.slot,
        rendered: '[MergeRail] batch B-11 · #495, #496 → main',
        truncated: false,
        sample_source: 'builtin_sample',
        sample_context: {
          ref: 'B-11',
          kind: 'batch',
          base_branch: 'main',
          member_prs: [495, 496],
          pr_number: 495,
          title: 'feat(core): ship',
          head_branch: 'feat/ship',
        },
        errors: [],
      }
    })
  })

  afterEach(() => {
    cleanup()
    vi.restoreAllMocks()
  })

  it('renders live preview, structured errors, and registry in English', async () => {
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    render(
      <QueryClientProvider client={qc}>
        <Harness locale="en" />
      </QueryClientProvider>,
    )

    const input = await screen.findByLabelText('Candidate PR Title')
    await waitFor(() => {
      expect(screen.getByTestId('naming-preview-candidate_pr_title')).toHaveTextContent(
        '[MergeRail] batch B-11 · #495, #496 → main',
      )
    })

    fireEvent.change(input, { target: { value: '[Bad] #{ref} {members}' } })
    await waitFor(() => {
      expect(screen.getByTestId('naming-preview-candidate_pr_title')).toHaveTextContent(
        'naming.hash_before_internal_ref',
      )
    })

    fireEvent.click(screen.getByTestId('toggle-naming-registry'))
    expect(screen.getByTestId('naming-registry-panel')).toHaveTextContent('B- (B-11)')
    expect(screen.getByTestId('naming-registry-panel')).toHaveTextContent('mq-batch- (Branch prefix)')
  })

  it('localizes presets, slots, registry, and errors in zh-CN with preset comparison popover', async () => {
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    render(
      <QueryClientProvider client={qc}>
        <Harness locale="zh-CN" />
      </QueryClientProvider>,
    )

    const input = await screen.findByLabelText('候选 PR 标题')
    expect(screen.queryByText(/Clear MergeRail prefix/)).not.toBeInTheDocument()
    expect(screen.getByRole('combobox', { name: '模板预设' })).toHaveAttribute('data-select-layout', 'field')

    fireEvent.click(screen.getByTestId('naming-preset-help'))
    const popover = await screen.findByTestId('naming-preset-compare-popover')
    expect(popover).toHaveTextContent('MergeRail 默认')
    expect(popover).toHaveTextContent('Conventional Commits 规范')
    expect(popover).toHaveTextContent('单 PR 标题透传')
    expect(popover).toHaveTextContent('极简（无 Trailer）')

    fireEvent.change(input, { target: { value: '[Bad] #{ref} {members}' } })
    await waitFor(() => {
      expect(screen.getByTestId('naming-preview-candidate_pr_title')).toHaveTextContent('禁止在 {ref} 前添加 #。')
    })

    fireEvent.click(screen.getByTestId('toggle-naming-registry'))
    const panel = screen.getByTestId('naming-registry-panel')
    expect(panel).toHaveTextContent('启用中')
    expect(panel).toHaveTextContent('分支前缀')
  })
})
