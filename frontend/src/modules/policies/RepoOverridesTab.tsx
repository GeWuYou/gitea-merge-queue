import { useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { FolderCog, Save } from 'lucide-react'
import { api, type RepoOverride } from '@/api/client'
import type { NamingTemplates } from '@/api/naming'
import { Button } from '@/components/ui/button'
import { DomainCard } from '@/components/ui/card'
import { AppSelect, ConfirmDialog, EmptyState, Input, Label, Switch } from '@/components/ui/controls'
import { resolveApiErrorMessage } from '@/api/clientError'
import { getMessages } from '@/locales'
import { useUIStore } from '@/stores/uiStore'
import { buildRepoOverridePayload, normalizeNamingTemplates, triBoolToSelect } from './policyHelpers'
import { RepoOverrideCIResilienceFields } from './RepoOverrideCIResilienceFields'
import { RepoOverrideNamingFields } from './RepoOverrideNamingFields'
import { RepoOverrideRow } from './RepoOverrideRow'

export function RepoOverridesTab({ canWritePolicies }: { canWritePolicies: boolean }) {
  const { locale, showToast } = useUIStore()
  const t = getMessages(locale)
  const qc = useQueryClient()

  const { data: overridesData } = useQuery({ queryKey: ['policy-repos'], queryFn: api.listRepoOverrides })

  const [ovRepo, setOvRepo] = useState('')
  const [ovEnrollmentMode, setOvEnrollmentMode] = useState('')
  const [ovMergeMethod, setOvMergeMethod] = useState('')
  const [ovUpdateStyle, setOvUpdateStyle] = useState('')
  const [ovDeleteBranch, setOvDeleteBranch] = useState('')
  const [ovCiTimeoutMin, setOvCiTimeoutMin] = useState('')
  const [ovCiQueueWaitMin, setOvCiQueueWaitMin] = useState('')
  const [ovCiEarlyFailFast, setOvCiEarlyFailFast] = useState<'inherit' | 'true' | 'false'>('inherit')
  const [ovCiFlakyRetryMax, setOvCiFlakyRetryMax] = useState('')
  const [ovCiFlakyMaxJobs, setOvCiFlakyMaxJobs] = useState('')
  const [ovCiFlakyPatterns, setOvCiFlakyPatterns] = useState('')
  const [ovRunnerBPEnabled, setOvRunnerBPEnabled] = useState<'inherit' | 'true' | 'false'>('inherit')
  const [ovRunnerBPThreshold, setOvRunnerBPThreshold] = useState('')
  const [ovBatchMaxSize, setOvBatchMaxSize] = useState('')
  const [ovSpeculativeDepth, setOvSpeculativeDepth] = useState('')
  const [ovDryRun, setOvDryRun] = useState<'inherit' | 'true' | 'false'>('inherit')
  const [ovCancelMain, setOvCancelMain] = useState<'inherit' | 'true' | 'false'>('inherit')
  const [ovCancelQueued, setOvCancelQueued] = useState<'inherit' | 'true' | 'false'>('inherit')
  const [ovBatchEnabled, setOvBatchEnabled] = useState<'inherit' | 'true' | 'false'>('inherit')
  const [ovPRStatusComment, setOvPRStatusComment] = useState<'inherit' | 'true' | 'false'>('inherit')
  const [ovPaused, setOvPaused] = useState(false)
  const [ovNaming, setOvNaming] = useState<NamingTemplates | undefined>(undefined)
  const [deleteOvTarget, setDeleteOvTarget] = useState<{ owner: string; repo: string } | null>(null)

  function resetOverrideEditor() {
    setOvRepo('')
    setOvEnrollmentMode('')
    setOvMergeMethod('')
    setOvUpdateStyle('')
    setOvDeleteBranch('')
    setOvCiTimeoutMin('')
    setOvCiQueueWaitMin('')
    setOvCiEarlyFailFast('inherit')
    setOvCiFlakyRetryMax('')
    setOvCiFlakyMaxJobs('')
    setOvCiFlakyPatterns('')
    setOvRunnerBPEnabled('inherit')
    setOvRunnerBPThreshold('')
    setOvBatchMaxSize('')
    setOvSpeculativeDepth('')
    setOvDryRun('inherit')
    setOvCancelMain('inherit')
    setOvCancelQueued('inherit')
    setOvBatchEnabled('inherit')
    setOvPRStatusComment('inherit')
    setOvPaused(false)
    setOvNaming(undefined)
  }

  const saveOverrideMut = useMutation({
    mutationFn: ({ owner, repo, ov }: { owner: string; repo: string; ov: RepoOverride }) =>
      api.upsertRepoOverride(owner, repo, ov),
    onSuccess: () => {
      showToast('success', t.policies.saved)
      resetOverrideEditor()
      void qc.invalidateQueries({ queryKey: ['policy-repos'] })
      void qc.invalidateQueries({ queryKey: ['queues'] })
      void qc.invalidateQueries({ queryKey: ['naming-catalog'] })
    },
    onError: (e: Error) => showToast('error', resolveApiErrorMessage(e, t.apiErrors)),
  })

  const deleteOverrideMut = useMutation({
    mutationFn: ({ owner, repo }: { owner: string; repo: string }) => api.deleteRepoOverride(owner, repo),
    onSuccess: () => {
      setDeleteOvTarget(null)
      void qc.invalidateQueries({ queryKey: ['policy-repos'] })
      void qc.invalidateQueries({ queryKey: ['queues'] })
      void qc.invalidateQueries({ queryKey: ['naming-catalog'] })
    },
    onError: (e: Error) => showToast('error', resolveApiErrorMessage(e, t.apiErrors)),
  })

  function handleSaveOverride(e: React.FormEvent) {
    e.preventDefault()
    const parts = ovRepo.trim().split('/')
    const owner = parts[0]?.trim()
    const repo = parts[1]?.trim()
    if (parts.length !== 2 || !owner || !repo) {
      showToast('error', t.policies.invalidRepoFormat)
      return
    }
    const fullName = `${owner}/${repo}`
    const existing = (overridesData?.overrides ?? []).find(
      (item) => item.repo_full_name.toLowerCase() === fullName.toLowerCase(),
    )
    const ov = buildRepoOverridePayload({
      fullName,
      existing,
      paused: ovPaused,
      enrollmentMode: ovEnrollmentMode,
      mergeMethod: ovMergeMethod,
      updateStyle: ovUpdateStyle,
      deleteBranch: ovDeleteBranch,
      ciTimeoutMin: ovCiTimeoutMin,
      ciQueueWaitTimeoutMin: ovCiQueueWaitMin,
      ciEarlyFailFast: ovCiEarlyFailFast,
      ciFlakyRetryMax: ovCiFlakyRetryMax,
      ciFlakyRetryMaxFailedJobs: ovCiFlakyMaxJobs,
      ciFlakyRetryJobPatterns: ovCiFlakyPatterns,
      runnerBackpressureEnabled: ovRunnerBPEnabled,
      runnerBackpressureThreshold: ovRunnerBPThreshold,
      batchMaxSize: ovBatchMaxSize,
      speculativeDepth: ovSpeculativeDepth,
      dryRun: ovDryRun,
      cancelMain: ovCancelMain,
      cancelQueued: ovCancelQueued,
      batchEnabled: ovBatchEnabled,
      prStatusComment: ovPRStatusComment,
      naming: ovNaming,
    })
    saveOverrideMut.mutate({ owner, repo, ov })
  }

  function populateOverrideEditor(ov: RepoOverride) {
    setOvRepo(ov.repo_full_name)
    setOvEnrollmentMode(ov.enrollment_mode ?? '')
    setOvMergeMethod(ov.merge_method ?? '')
    setOvUpdateStyle(ov.update_style ?? '')
    setOvDeleteBranch(ov.delete_branch_after_merge ?? '')
    setOvCiTimeoutMin(ov.ci_timeout_min !== null && ov.ci_timeout_min !== undefined ? String(ov.ci_timeout_min) : '')
    setOvCiQueueWaitMin(
      ov.ci_queue_wait_timeout_min !== null && ov.ci_queue_wait_timeout_min !== undefined
        ? String(ov.ci_queue_wait_timeout_min)
        : '',
    )
    setOvCiEarlyFailFast(triBoolToSelect(ov.ci_early_fail_fast))
    setOvCiFlakyRetryMax(
      ov.ci_flaky_retry_max !== null && ov.ci_flaky_retry_max !== undefined ? String(ov.ci_flaky_retry_max) : '',
    )
    setOvCiFlakyMaxJobs(
      ov.ci_flaky_retry_max_failed_jobs !== null && ov.ci_flaky_retry_max_failed_jobs !== undefined
        ? String(ov.ci_flaky_retry_max_failed_jobs)
        : '',
    )
    setOvCiFlakyPatterns((ov.ci_flaky_retry_job_patterns ?? []).join(', '))
    setOvRunnerBPEnabled(triBoolToSelect(ov.runner_backpressure_enabled))
    setOvRunnerBPThreshold(
      ov.runner_backpressure_waiting_threshold !== null && ov.runner_backpressure_waiting_threshold !== undefined
        ? String(ov.runner_backpressure_waiting_threshold)
        : '',
    )
    setOvBatchMaxSize(ov.batch_max_size !== null && ov.batch_max_size !== undefined ? String(ov.batch_max_size) : '')
    setOvSpeculativeDepth(
      ov.speculative_depth !== null && ov.speculative_depth !== undefined ? String(ov.speculative_depth) : '',
    )
    setOvDryRun(triBoolToSelect(ov.dry_run))
    setOvCancelMain(triBoolToSelect(ov.cancel_superseded_main_ci))
    setOvCancelQueued(triBoolToSelect(ov.cancel_queued_pr_ci))
    setOvBatchEnabled(triBoolToSelect(ov.batch_enabled))
    setOvPRStatusComment(triBoolToSelect(ov.pr_status_comment_enabled))
    setOvPaused(Boolean(ov.paused))
    setOvNaming(normalizeNamingTemplates(ov.naming))
  }

  return (
    <div className="space-y-5">
      <DomainCard title={t.policies.reposTab} icon={FolderCog}>
        <form
          onSubmit={handleSaveOverride}
          className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-6 gap-4 items-end min-w-0"
        >
          <div className="space-y-1.5 min-w-0 sm:col-span-2">
            <Label htmlFor="ov-repo-input">{t.policies.repoName}</Label>
            <Input
              id="ov-repo-input"
              value={ovRepo}
              onChange={(e) => setOvRepo(e.target.value)}
              placeholder="acme/core-engine"
              required
            />
          </div>
          <div className="space-y-1.5">
            <Label>{t.policies.enrollmentMode}</Label>
            <AppSelect
              layout="field"
              value={ovEnrollmentMode}
              ariaLabel={t.policies.enrollmentMode}
              onValueChange={setOvEnrollmentMode}
              options={[
                { value: '', label: t.policies.inheritGlobal },
                { value: 'label', label: t.dashboard.enrollmentLabel },
                { value: 'auto_ready', label: t.dashboard.enrollmentAutoReady },
              ]}
            />
          </div>
          <div className="space-y-1.5">
            <Label>{t.policies.mergeMethod}</Label>
            <AppSelect
              layout="field"
              value={ovMergeMethod}
              ariaLabel={t.policies.mergeMethod}
              onValueChange={setOvMergeMethod}
              options={[
                { value: '', label: t.policies.inheritGlobal },
                { value: 'auto', label: t.policies.mergeMethodAuto },
                { value: 'merge', label: t.policies.mergeMethodMerge },
                { value: 'squash', label: t.policies.mergeMethodSquash },
                { value: 'rebase', label: t.policies.mergeMethodRebase },
                { value: 'rebase-merge', label: t.policies.mergeMethodRebaseMerge },
                { value: 'fast-forward-only', label: t.policies.mergeMethodFastForward },
              ]}
            />
          </div>
          <div className="space-y-1.5">
            <Label>{t.policies.overrideDryRunLabel}</Label>
            <AppSelect
              layout="field"
              value={ovDryRun}
              ariaLabel={t.policies.overrideDryRunLabel}
              onValueChange={(v) => setOvDryRun(v as 'inherit' | 'true' | 'false')}
              options={[
                { value: 'inherit', label: t.policies.inheritGlobal },
                { value: 'false', label: t.policies.overrideDryRunLive },
                { value: 'true', label: t.policies.overrideDryRunEnabled },
              ]}
            />
          </div>
          {(
            [
              {
                key: 'cancel-main',
                label: t.policies.overrideCancelMainLabel,
                value: ovCancelMain,
                onChange: setOvCancelMain,
              },
              {
                key: 'cancel-queued',
                label: t.policies.overrideCancelQueuedLabel,
                value: ovCancelQueued,
                onChange: setOvCancelQueued,
              },
              {
                key: 'batch-enabled',
                label: t.policies.overrideBatchLabel,
                value: ovBatchEnabled,
                onChange: setOvBatchEnabled,
              },
            ] as const
          ).map((field) => (
            <div key={field.key} className="space-y-1.5">
              <Label>{field.label}</Label>
              <AppSelect
                layout="field"
                value={field.value}
                ariaLabel={field.label}
                onValueChange={(v) => field.onChange(v as 'inherit' | 'true' | 'false')}
                options={[
                  { value: 'inherit', label: t.policies.inheritGlobal },
                  { value: 'true', label: t.policies.optionTrue },
                  { value: 'false', label: t.policies.optionFalse },
                ]}
              />
            </div>
          ))}
          <div className="space-y-1.5">
            <Label>{t.policies.overrideUpdateStyle}</Label>
            <AppSelect
              layout="field"
              value={ovUpdateStyle}
              ariaLabel={t.policies.overrideUpdateStyle}
              onValueChange={setOvUpdateStyle}
              options={[
                { value: '', label: t.policies.inheritGlobal },
                { value: 'merge', label: t.policies.updateStyleMerge },
                { value: 'rebase', label: t.policies.updateStyleRebase },
              ]}
            />
          </div>
          <div className="space-y-1.5">
            <Label>{t.policies.overrideDeleteBranch}</Label>
            <AppSelect
              layout="field"
              value={ovDeleteBranch}
              ariaLabel={t.policies.overrideDeleteBranch}
              onValueChange={setOvDeleteBranch}
              options={[
                { value: '', label: t.policies.inheritGlobal },
                { value: 'repo_default', label: t.policies.deleteBranchRepoDefault },
                { value: 'true', label: t.policies.deleteBranchTrue },
                { value: 'false', label: t.policies.deleteBranchFalse },
              ]}
            />
          </div>
          <div className="space-y-1.5">
            <Label htmlFor="ov-ci-timeout">{t.policies.overrideCiTimeout}</Label>
            <Input
              id="ov-ci-timeout"
              type="number"
              min={1}
              max={360}
              value={ovCiTimeoutMin}
              placeholder={t.policies.inheritGlobalPlaceholder}
              onChange={(e) => setOvCiTimeoutMin(e.target.value)}
            />
          </div>
          <div className="space-y-1.5">
            <Label htmlFor="ov-batch-max">{t.policies.overrideBatchMaxSize}</Label>
            <Input
              id="ov-batch-max"
              type="number"
              min={2}
              max={10}
              value={ovBatchMaxSize}
              placeholder={t.policies.inheritGlobalPlaceholder}
              onChange={(e) => setOvBatchMaxSize(e.target.value)}
            />
          </div>
          <div className="space-y-1.5">
            <Label htmlFor="ov-speculative-depth">{t.policies.overrideSpeculativeDepth}</Label>
            <Input
              id="ov-speculative-depth"
              type="number"
              min={1}
              max={4}
              value={ovSpeculativeDepth}
              placeholder={t.policies.inheritGlobalPlaceholder}
              onChange={(e) => setOvSpeculativeDepth(e.target.value)}
            />
          </div>
          <div className="space-y-1.5">
            <Label>{t.policies.overridePRStatusComment}</Label>
            <AppSelect
              layout="field"
              value={ovPRStatusComment}
              ariaLabel={t.policies.overridePRStatusComment}
              onValueChange={(v) => setOvPRStatusComment(v as 'inherit' | 'true' | 'false')}
              options={[
                { value: 'inherit', label: t.policies.inheritGlobal },
                { value: 'true', label: t.policies.optionTrue },
                { value: 'false', label: t.policies.optionFalse },
              ]}
            />
          </div>
          <RepoOverrideCIResilienceFields
            ciQueueWaitTimeoutMin={ovCiQueueWaitMin}
            ciEarlyFailFast={ovCiEarlyFailFast}
            ciFlakyRetryMax={ovCiFlakyRetryMax}
            ciFlakyRetryMaxFailedJobs={ovCiFlakyMaxJobs}
            ciFlakyRetryJobPatterns={ovCiFlakyPatterns}
            runnerBackpressureEnabled={ovRunnerBPEnabled}
            runnerBackpressureThreshold={ovRunnerBPThreshold}
            t={t}
            onChangeQueueWaitTimeoutMin={setOvCiQueueWaitMin}
            onChangeEarlyFailFast={setOvCiEarlyFailFast}
            onChangeFlakyRetryMax={setOvCiFlakyRetryMax}
            onChangeFlakyRetryMaxFailedJobs={setOvCiFlakyMaxJobs}
            onChangeFlakyRetryJobPatterns={setOvCiFlakyPatterns}
            onChangeRunnerBackpressureEnabled={setOvRunnerBPEnabled}
            onChangeRunnerBackpressureThreshold={setOvRunnerBPThreshold}
          />
          <RepoOverrideNamingFields
            repo={ovRepo}
            value={ovNaming}
            canWrite={canWritePolicies}
            t={t}
            locale={locale}
            onChange={setOvNaming}
          />
          <div className="flex flex-wrap items-center justify-between gap-3 sm:col-span-2 lg:col-span-6 pt-1">
            <label className="inline-flex items-center gap-2.5 text-sm text-[var(--app-fg-muted)] cursor-pointer">
              <Switch
                checked={ovPaused}
                disabled={!canWritePolicies}
                aria-label={t.status.paused}
                onCheckedChange={setOvPaused}
              />
              <span>{t.status.paused}</span>
            </label>
            {canWritePolicies && (
              <Button type="submit" disabled={saveOverrideMut.isPending}>
                <Save className="h-4 w-4" />
                <span>{t.policies.saveOverride}</span>
              </Button>
            )}
          </div>
        </form>
      </DomainCard>

      {(overridesData?.overrides ?? []).length === 0 ? (
        <EmptyState icon={FolderCog} title={t.policies.noOverrides} />
      ) : (
        <div className="space-y-3">
          {(overridesData?.overrides ?? []).map((ov) => (
            <RepoOverrideRow
              key={ov.repo_full_name}
              override={ov}
              canWritePolicies={canWritePolicies}
              t={t}
              onEdit={populateOverrideEditor}
              onDelete={setDeleteOvTarget}
            />
          ))}
        </div>
      )}

      <ConfirmDialog
        open={Boolean(deleteOvTarget)}
        onOpenChange={(open) => !open && setDeleteOvTarget(null)}
        title={t.policies.deleteOverrideConfirmTitle}
        description={
          deleteOvTarget
            ? `${deleteOvTarget.owner}/${deleteOvTarget.repo} — ${t.policies.deleteOverrideConfirmDesc}`
            : t.policies.deleteOverrideConfirmDesc
        }
        confirmLabel={t.policies.delete}
        cancelLabel={t.status.cancel}
        danger
        loading={deleteOverrideMut.isPending}
        onConfirm={() => {
          if (deleteOvTarget) deleteOverrideMut.mutate(deleteOvTarget)
        }}
      />
    </div>
  )
}
