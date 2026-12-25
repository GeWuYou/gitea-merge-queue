import type { GlobalPolicy, RepoOverride } from '@/api/client'
import type { NamingTemplates } from '@/api/naming'
import type { SettingSwitchRowItem } from '@/components/ui/SettingSwitchList'
import type { getMessages } from '@/locales'

export type PoliciesTab = 'global' | 'pools' | 'repos'
type TriSelectValue = 'inherit' | 'true' | 'false'
type PoliciesMessages = ReturnType<typeof getMessages>['policies']

export function csvToList(v: string): string[] {
  return v
    .split(',')
    .map((s) => s.trim())
    .filter(Boolean)
}

export function formatPriorityWeights(weights?: Record<string, number>): string {
  if (!weights) return ''
  return Object.entries(weights)
    .sort(([a], [b]) => a.localeCompare(b))
    .map(([k, v]) => `${k}=${v}`)
    .join('\n')
}

export function parsePriorityWeights(raw: string): { ok: true; value: Record<string, number> } | { ok: false } {
  const out: Record<string, number> = {}
  const lines = raw
    .split(/\r?\n/)
    .map((l) => l.trim())
    .filter(Boolean)
  for (const line of lines) {
    const eq = line.indexOf('=')
    if (eq <= 0) return { ok: false }
    const key = line.slice(0, eq).trim()
    const numStr = line.slice(eq + 1).trim()
    if (!key || !/^-?\d+$/.test(numStr)) return { ok: false }
    out[key] = Number(numStr)
  }
  return { ok: true, value: out }
}

export function parseAuthorPriorityWeights(raw: string): { ok: true; value: Record<string, number> } | { ok: false } {
  const parsed = parsePriorityWeights(raw)
  if (!parsed.ok) return parsed
  const seen = new Set<string>()
  for (const [k, v] of Object.entries(parsed.value)) {
    const lower = k.toLowerCase()
    if (seen.has(lower) || v < 0 || v > 1000) return { ok: false }
    seen.add(lower)
  }
  if (seen.size > 50) return { ok: false }
  return parsed
}

export function parsePoliciesTab(raw: string | null): PoliciesTab {
  if (raw === 'pools' || raw === 'repos') return raw
  return 'global'
}

export function triBoolToSelect(val: boolean | null | undefined): 'inherit' | 'true' | 'false' {
  if (val === true) return 'true'
  if (val === false) return 'false'
  return 'inherit'
}

function selectToTriBool(val: TriSelectValue): boolean | null {
  return val === 'inherit' ? null : val === 'true'
}

export function formatMergeMethodLabel(method: string, policiesMsg: PoliciesMessages): string {
  switch (method) {
    case 'auto':
      return policiesMsg.mergeMethodAuto
    case 'merge':
      return policiesMsg.mergeMethodMerge
    case 'squash':
      return policiesMsg.mergeMethodSquash
    case 'rebase':
      return policiesMsg.mergeMethodRebase
    case 'rebase-merge':
      return policiesMsg.mergeMethodRebaseMerge
    case 'fast-forward-only':
      return policiesMsg.mergeMethodFastForward
    default:
      return method
  }
}

export interface RepoOverrideDraftInput {
  fullName: string
  existing?: RepoOverride
  paused: boolean
  enrollmentMode: string
  mergeMethod: string
  updateStyle: string
  deleteBranch: string
  ciTimeoutMin: string
  ciQueueWaitTimeoutMin: string
  ciEarlyFailFast: TriSelectValue
  ciFlakyRetryMax: string
  ciFlakyRetryMaxFailedJobs: string
  ciFlakyRetryJobPatterns: string
  runnerBackpressureEnabled: TriSelectValue
  runnerBackpressureThreshold: string
  batchMaxSize: string
  speculativeDepth: string
  dryRun: TriSelectValue
  cancelMain: TriSelectValue
  cancelQueued: TriSelectValue
  batchEnabled: TriSelectValue
  preemptOnUrgent: TriSelectValue
  prStatusComment: TriSelectValue
  prCommandsEnabled: TriSelectValue
  autoReadySkipFailedCI: TriSelectValue
  botAuthors: string
  authorPriorityWeights?: Record<string, number>
  naming?: NamingTemplates
}

export function countNamingOverrides(naming?: NamingTemplates): number {
  if (!naming) return 0
  return Object.values(naming).filter((v) => v !== null && v !== undefined).length
}

export function normalizeNamingTemplates(naming?: NamingTemplates): NamingTemplates | undefined {
  if (!naming) return undefined
  const entries = Object.entries(naming)
    .filter(([, v]) => v !== null && v !== undefined)
    .sort(([a], [b]) => a.localeCompare(b))
  if (entries.length === 0) return undefined
  return Object.fromEntries(entries) as NamingTemplates
}

export function buildRepoOverridePayload(input: RepoOverrideDraftInput): RepoOverride {
  const parseOptInt = (raw: string): number | null => {
    if (raw.trim() === '') return null
    const n = Number(raw)
    return Number.isFinite(n) ? n : null
  }
  const flakyPatterns = csvToList(input.ciFlakyRetryJobPatterns)
  const botAuthors = csvToList(input.botAuthors)
  const hasAuthorWeights = input.authorPriorityWeights && Object.keys(input.authorPriorityWeights).length > 0
  return {
    ...(input.existing ?? {}),
    repo_full_name: input.fullName,
    paused: input.paused,
    enrollment_mode: input.enrollmentMode || undefined,
    merge_method: input.mergeMethod || undefined,
    update_style: input.updateStyle || undefined,
    delete_branch_after_merge: input.deleteBranch || undefined,
    ci_timeout_min: parseOptInt(input.ciTimeoutMin),
    ci_queue_wait_timeout_min: parseOptInt(input.ciQueueWaitTimeoutMin),
    ci_early_fail_fast: selectToTriBool(input.ciEarlyFailFast),
    ci_flaky_retry_max: parseOptInt(input.ciFlakyRetryMax),
    ci_flaky_retry_max_failed_jobs: parseOptInt(input.ciFlakyRetryMaxFailedJobs),
    ci_flaky_retry_job_patterns: flakyPatterns.length > 0 ? flakyPatterns : undefined,
    runner_backpressure_enabled: selectToTriBool(input.runnerBackpressureEnabled),
    runner_backpressure_waiting_threshold: parseOptInt(input.runnerBackpressureThreshold),
    batch_max_size: parseOptInt(input.batchMaxSize),
    speculative_depth: parseOptInt(input.speculativeDepth),
    dry_run: selectToTriBool(input.dryRun),
    cancel_superseded_main_ci: selectToTriBool(input.cancelMain),
    cancel_queued_pr_ci: selectToTriBool(input.cancelQueued),
    batch_enabled: selectToTriBool(input.batchEnabled),
    preempt_on_urgent: selectToTriBool(input.preemptOnUrgent),
    pr_status_comment_enabled: selectToTriBool(input.prStatusComment),
    pr_commands_enabled: selectToTriBool(input.prCommandsEnabled),
    auto_ready_skip_failed_ci: selectToTriBool(input.autoReadySkipFailedCI),
    bot_authors: botAuthors.length > 0 ? botAuthors : undefined,
    author_priority_weights: hasAuthorWeights ? input.authorPriorityWeights : null,
    naming: normalizeNamingTemplates(input.naming),
  }
}

export function normalizeGlobalBaseline(syncedGlobal: GlobalPolicy) {
  return {
    ...syncedGlobal,
    require_approvals_before_enqueue: Boolean(syncedGlobal.require_approvals_before_enqueue),
    preempt_on_urgent: Boolean(syncedGlobal.preempt_on_urgent),
    freeze_windows: syncedGlobal.freeze_windows ?? [],
    naming: normalizeNamingTemplates(syncedGlobal.naming),
    hold_labels: syncedGlobal.hold_labels ?? [],
    explicit_required_checks: syncedGlobal.explicit_required_checks ?? [],
    ci_flaky_retry_job_patterns: syncedGlobal.ci_flaky_retry_job_patterns ?? [],
    bot_authors: syncedGlobal.bot_authors ?? [],
    priority_weights: Object.fromEntries(
      Object.entries(syncedGlobal.priority_weights ?? {}).sort(([a], [b]) => a.localeCompare(b)),
    ),
    author_priority_weights: Object.fromEntries(
      Object.entries(syncedGlobal.author_priority_weights ?? {}).sort(([a], [b]) => a.localeCompare(b)),
    ),
    labels: {
      queue: syncedGlobal.labels.queue.trim(),
      failed: syncedGlobal.labels.failed.trim(),
      paused: syncedGlobal.labels.paused?.trim() || undefined,
    },
  }
}

export function buildGlobalSwitchItems(
  form: GlobalPolicy,
  canWritePolicies: boolean,
  policiesMsg: PoliciesMessages,
  onChange: (next: GlobalPolicy) => void,
): SettingSwitchRowItem[] {
  return [
    {
      id: 'policy-enabled',
      label: policiesMsg.enabled,
      description: policiesMsg.enabledHint,
      checked: form.enabled,
      disabled: !canWritePolicies,
      onCheckedChange: (v) => onChange({ ...form, enabled: v }),
    },
    {
      id: 'policy-dry-run',
      label: policiesMsg.dryRun,
      description: policiesMsg.dryRunHint,
      checked: form.dry_run,
      disabled: !canWritePolicies,
      onCheckedChange: (v) => onChange({ ...form, dry_run: v }),
    },
    {
      id: 'policy-cancel-main',
      label: policiesMsg.cancelMainCI,
      description: policiesMsg.cancelMainCIHint,
      checked: form.cancel_superseded_main_ci,
      disabled: !canWritePolicies,
      onCheckedChange: (v) => onChange({ ...form, cancel_superseded_main_ci: v }),
    },
    {
      id: 'policy-cancel-queued',
      label: policiesMsg.cancelQueuedPRCI,
      description: policiesMsg.cancelQueuedPRCIHint,
      checked: Boolean(form.cancel_queued_pr_ci),
      disabled: !canWritePolicies,
      onCheckedChange: (v) => onChange({ ...form, cancel_queued_pr_ci: v }),
    },
    {
      id: 'policy-require-approvals',
      label: policiesMsg.requireApprovals,
      description: policiesMsg.requireApprovalsHint,
      checked: Boolean(form.require_approvals_before_enqueue),
      disabled: !canWritePolicies,
      onCheckedChange: (v) => onChange({ ...form, require_approvals_before_enqueue: v }),
    },
    {
      id: 'policy-preempt-urgent',
      label: policiesMsg.preemptOnUrgent,
      description: policiesMsg.preemptOnUrgentHint,
      checked: Boolean(form.preempt_on_urgent),
      disabled: !canWritePolicies,
      onCheckedChange: (v) => onChange({ ...form, preempt_on_urgent: v }),
    },
  ]
}
