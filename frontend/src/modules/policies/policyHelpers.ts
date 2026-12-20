import type { GlobalPolicy, RepoOverride } from '@/api/client'
import type { NamingTemplates } from '@/api/naming'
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
  batchMaxSize: string
  speculativeDepth: string
  dryRun: TriSelectValue
  cancelMain: TriSelectValue
  cancelQueued: TriSelectValue
  batchEnabled: TriSelectValue
  prStatusComment: TriSelectValue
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
  const parsedCiTimeout = input.ciTimeoutMin.trim() === '' ? null : Number(input.ciTimeoutMin)
  const parsedBatchMax = input.batchMaxSize.trim() === '' ? null : Number(input.batchMaxSize)
  const parsedSpecDepth = input.speculativeDepth.trim() === '' ? null : Number(input.speculativeDepth)
  return {
    ...(input.existing ?? {}),
    repo_full_name: input.fullName,
    paused: input.paused,
    enrollment_mode: input.enrollmentMode || undefined,
    merge_method: input.mergeMethod || undefined,
    update_style: input.updateStyle || undefined,
    delete_branch_after_merge: input.deleteBranch || undefined,
    ci_timeout_min: parsedCiTimeout !== null && Number.isFinite(parsedCiTimeout) ? parsedCiTimeout : null,
    batch_max_size: parsedBatchMax !== null && Number.isFinite(parsedBatchMax) ? parsedBatchMax : null,
    speculative_depth: parsedSpecDepth !== null && Number.isFinite(parsedSpecDepth) ? parsedSpecDepth : null,
    dry_run: selectToTriBool(input.dryRun),
    cancel_superseded_main_ci: selectToTriBool(input.cancelMain),
    cancel_queued_pr_ci: selectToTriBool(input.cancelQueued),
    batch_enabled: selectToTriBool(input.batchEnabled),
    pr_status_comment_enabled: selectToTriBool(input.prStatusComment),
    naming: normalizeNamingTemplates(input.naming),
  }
}

export function normalizeGlobalBaseline(syncedGlobal: GlobalPolicy) {
  return {
    ...syncedGlobal,
    naming: normalizeNamingTemplates(syncedGlobal.naming),
    hold_labels: syncedGlobal.hold_labels ?? [],
    explicit_required_checks: syncedGlobal.explicit_required_checks ?? [],
    priority_weights: Object.fromEntries(
      Object.entries(syncedGlobal.priority_weights ?? {}).sort(([a], [b]) => a.localeCompare(b)),
    ),
    labels: {
      queue: syncedGlobal.labels.queue.trim(),
      failed: syncedGlobal.labels.failed.trim(),
      paused: syncedGlobal.labels.paused?.trim() || undefined,
    },
  }
}
