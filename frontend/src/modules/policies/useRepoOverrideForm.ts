import { useState } from 'react'
import type { RepoOverride } from '@/api/client'
import type { NamingTemplates } from '@/api/naming'
import {
  buildRepoOverridePayload,
  formatPriorityWeights,
  normalizeNamingTemplates,
  parseAuthorPriorityWeights,
  triBoolToSelect,
} from './policyHelpers'

export type TriSelectValue = 'inherit' | 'true' | 'false'

export function useRepoOverrideForm() {
  const [repo, setRepo] = useState('')
  const [enrollmentMode, setEnrollmentMode] = useState('')
  const [mergeMethod, setMergeMethod] = useState('')
  const [updateStyle, setUpdateStyle] = useState('')
  const [deleteBranch, setDeleteBranch] = useState('')
  const [ciTimeoutMin, setCiTimeoutMin] = useState('')
  const [ciQueueWaitMin, setCiQueueWaitMin] = useState('')
  const [ciEarlyFailFast, setCiEarlyFailFast] = useState<TriSelectValue>('inherit')
  const [ciFlakyRetryMax, setCiFlakyRetryMax] = useState('')
  const [ciFlakyMaxJobs, setCiFlakyMaxJobs] = useState('')
  const [ciFlakyPatterns, setCiFlakyPatterns] = useState('')
  const [runnerBPEnabled, setRunnerBPEnabled] = useState<TriSelectValue>('inherit')
  const [runnerBPThreshold, setRunnerBPThreshold] = useState('')
  const [batchMaxSize, setBatchMaxSize] = useState('')
  const [speculativeDepth, setSpeculativeDepth] = useState('')
  const [dryRun, setDryRun] = useState<TriSelectValue>('inherit')
  const [cancelMain, setCancelMain] = useState<TriSelectValue>('inherit')
  const [cancelQueued, setCancelQueued] = useState<TriSelectValue>('inherit')
  const [batchEnabled, setBatchEnabled] = useState<TriSelectValue>('inherit')
  const [preemptOnUrgent, setPreemptOnUrgent] = useState<TriSelectValue>('inherit')
  const [prStatusComment, setPRStatusComment] = useState<TriSelectValue>('inherit')
  const [prCommandsEnabled, setPRCommandsEnabled] = useState<TriSelectValue>('inherit')
  const [autoReadySkipFailedCI, setAutoReadySkipFailedCI] = useState<TriSelectValue>('inherit')
  const [botAuthors, setBotAuthors] = useState('')
  const [authorPriorityWeights, setAuthorPriorityWeights] = useState('')
  const [paused, setPaused] = useState(false)
  const [naming, setNaming] = useState<NamingTemplates | undefined>(undefined)

  function reset() {
    setRepo('')
    setEnrollmentMode('')
    setMergeMethod('')
    setUpdateStyle('')
    setDeleteBranch('')
    setCiTimeoutMin('')
    setCiQueueWaitMin('')
    setCiEarlyFailFast('inherit')
    setCiFlakyRetryMax('')
    setCiFlakyMaxJobs('')
    setCiFlakyPatterns('')
    setRunnerBPEnabled('inherit')
    setRunnerBPThreshold('')
    setBatchMaxSize('')
    setSpeculativeDepth('')
    setDryRun('inherit')
    setCancelMain('inherit')
    setCancelQueued('inherit')
    setBatchEnabled('inherit')
    setPreemptOnUrgent('inherit')
    setPRStatusComment('inherit')
    setPRCommandsEnabled('inherit')
    setAutoReadySkipFailedCI('inherit')
    setBotAuthors('')
    setAuthorPriorityWeights('')
    setPaused(false)
    setNaming(undefined)
  }

  function populate(ov: RepoOverride) {
    const optNum = (v: number | null | undefined) => (v !== null && v !== undefined ? String(v) : '')
    setRepo(ov.repo_full_name)
    setEnrollmentMode(ov.enrollment_mode ?? '')
    setMergeMethod(ov.merge_method ?? '')
    setUpdateStyle(ov.update_style ?? '')
    setDeleteBranch(ov.delete_branch_after_merge ?? '')
    setCiTimeoutMin(optNum(ov.ci_timeout_min))
    setCiQueueWaitMin(optNum(ov.ci_queue_wait_timeout_min))
    setCiEarlyFailFast(triBoolToSelect(ov.ci_early_fail_fast))
    setCiFlakyRetryMax(optNum(ov.ci_flaky_retry_max))
    setCiFlakyMaxJobs(optNum(ov.ci_flaky_retry_max_failed_jobs))
    setCiFlakyPatterns((ov.ci_flaky_retry_job_patterns ?? []).join(', '))
    setRunnerBPEnabled(triBoolToSelect(ov.runner_backpressure_enabled))
    setRunnerBPThreshold(optNum(ov.runner_backpressure_waiting_threshold))
    setBatchMaxSize(optNum(ov.batch_max_size))
    setSpeculativeDepth(optNum(ov.speculative_depth))
    setDryRun(triBoolToSelect(ov.dry_run))
    setCancelMain(triBoolToSelect(ov.cancel_superseded_main_ci))
    setCancelQueued(triBoolToSelect(ov.cancel_queued_pr_ci))
    setBatchEnabled(triBoolToSelect(ov.batch_enabled))
    setPreemptOnUrgent(triBoolToSelect(ov.preempt_on_urgent))
    setPRStatusComment(triBoolToSelect(ov.pr_status_comment_enabled))
    setPRCommandsEnabled(triBoolToSelect(ov.pr_commands_enabled))
    setAutoReadySkipFailedCI(triBoolToSelect(ov.auto_ready_skip_failed_ci))
    setBotAuthors((ov.bot_authors ?? []).join(', '))
    setAuthorPriorityWeights(formatPriorityWeights(ov.author_priority_weights ?? undefined))
    setPaused(Boolean(ov.paused))
    setNaming(normalizeNamingTemplates(ov.naming))
  }

  function buildPayload(
    fullName: string,
    existing?: RepoOverride,
  ): { ok: true; payload: RepoOverride } | { ok: false; error: 'author_weights' } {
    const parsedAuthorWeights = parseAuthorPriorityWeights(authorPriorityWeights)
    if (!parsedAuthorWeights.ok) {
      return { ok: false, error: 'author_weights' }
    }
    return {
      ok: true,
      payload: buildRepoOverridePayload({
        fullName,
        existing,
        paused,
        enrollmentMode,
        mergeMethod,
        updateStyle,
        deleteBranch,
        ciTimeoutMin,
        ciQueueWaitTimeoutMin: ciQueueWaitMin,
        ciEarlyFailFast,
        ciFlakyRetryMax,
        ciFlakyRetryMaxFailedJobs: ciFlakyMaxJobs,
        ciFlakyRetryJobPatterns: ciFlakyPatterns,
        runnerBackpressureEnabled: runnerBPEnabled,
        runnerBackpressureThreshold: runnerBPThreshold,
        batchMaxSize,
        speculativeDepth,
        dryRun,
        cancelMain,
        cancelQueued,
        batchEnabled,
        preemptOnUrgent,
        prStatusComment,
        prCommandsEnabled,
        autoReadySkipFailedCI,
        botAuthors,
        authorPriorityWeights: parsedAuthorWeights.value,
        naming,
      }),
    }
  }

  return {
    repo,
    setRepo,
    enrollmentMode,
    setEnrollmentMode,
    mergeMethod,
    setMergeMethod,
    updateStyle,
    setUpdateStyle,
    deleteBranch,
    setDeleteBranch,
    ciTimeoutMin,
    setCiTimeoutMin,
    ciQueueWaitMin,
    setCiQueueWaitMin,
    ciEarlyFailFast,
    setCiEarlyFailFast,
    ciFlakyRetryMax,
    setCiFlakyRetryMax,
    ciFlakyMaxJobs,
    setCiFlakyMaxJobs,
    ciFlakyPatterns,
    setCiFlakyPatterns,
    runnerBPEnabled,
    setRunnerBPEnabled,
    runnerBPThreshold,
    setRunnerBPThreshold,
    batchMaxSize,
    setBatchMaxSize,
    speculativeDepth,
    setSpeculativeDepth,
    dryRun,
    setDryRun,
    cancelMain,
    setCancelMain,
    cancelQueued,
    setCancelQueued,
    batchEnabled,
    setBatchEnabled,
    preemptOnUrgent,
    setPreemptOnUrgent,
    prStatusComment,
    setPRStatusComment,
    prCommandsEnabled,
    setPRCommandsEnabled,
    autoReadySkipFailedCI,
    setAutoReadySkipFailedCI,
    botAuthors,
    setBotAuthors,
    authorPriorityWeights,
    setAuthorPriorityWeights,
    paused,
    setPaused,
    naming,
    setNaming,
    reset,
    populate,
    buildPayload,
  }
}
