import { useRef, useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { FolderCog, Save } from 'lucide-react'
import { api, type RepoOverride } from '@/api/client'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { DomainCard } from '@/components/ui/card'
import { AppSelect, ConfirmDialog, EmptyState, Input, Label, Skeleton, Switch } from '@/components/ui/controls'
import { resolveApiErrorMessage } from '@/api/clientError'
import { getMessages } from '@/locales'
import { useUIStore } from '@/stores/uiStore'
import { RepoOverrideCIResilienceFields } from './RepoOverrideCIResilienceFields'
import { RepoOverrideHygieneFields } from './RepoOverrideHygieneFields'
import { RepoOverrideNamingFields } from './RepoOverrideNamingFields'
import { RepoOverrideRow } from './RepoOverrideRow'
import { type TriSelectValue, useRepoOverrideForm } from './useRepoOverrideForm'

export function RepoOverridesTab({ canWritePolicies }: { canWritePolicies: boolean }) {
  const { locale, showToast } = useUIStore()
  const t = getMessages(locale)
  const qc = useQueryClient()

  const {
    data: overridesData,
    isLoading,
    isError,
    refetch,
  } = useQuery({ queryKey: ['policy-repos'], queryFn: api.listRepoOverrides })
  const draft = useRepoOverrideForm()
  const formCardRef = useRef<HTMLDivElement | null>(null)
  const repoInputRef = useRef<HTMLInputElement | null>(null)
  const [editingRepoName, setEditingRepoName] = useState<string | null>(null)
  const [deleteOvTarget, setDeleteOvTarget] = useState<{ owner: string; repo: string } | null>(null)

  const saveOverrideMut = useMutation({
    mutationFn: ({ owner, repo, ov }: { owner: string; repo: string; ov: RepoOverride }) =>
      api.upsertRepoOverride(owner, repo, ov),
    onSuccess: () => {
      showToast('success', t.policies.saved)
      setEditingRepoName(null)
      draft.reset()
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
    const parts = draft.repo.trim().split('/')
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
    const built = draft.buildPayload(fullName, existing)
    if (!built.ok) {
      showToast('error', t.policies.authorPriorityWeightsInvalid)
      return
    }
    saveOverrideMut.mutate({ owner, repo, ov: built.payload })
  }

  return (
    <div className="space-y-4 sm:space-y-5">
      {canWritePolicies && (
        <div ref={formCardRef}>
          <DomainCard
            title={t.policies.reposTab}
            icon={FolderCog}
            actions={
              editingRepoName ? (
                <div className="flex flex-wrap items-center gap-2">
                  <Badge variant="primary">{t.policies.editingBanner.replace('{name}', editingRepoName)}</Badge>
                  <Button
                    type="button"
                    size="sm"
                    variant="ghost"
                    onClick={() => {
                      setEditingRepoName(null)
                      draft.reset()
                    }}
                  >
                    {t.policies.cancelEdit}
                  </Button>
                </div>
              ) : undefined
            }
          >
            <form onSubmit={handleSaveOverride} className="space-y-5 min-w-0">
              <div className="space-y-3 min-w-0">
                <h3 className="text-xs font-semibold uppercase tracking-wide text-[var(--app-fg-muted)]">
                  {t.policies.sectionMerge}
                </h3>
                <div className="grid grid-cols-1 @md/card:grid-cols-2 @3xl/card:grid-cols-3 @5xl/card:grid-cols-4 gap-4 items-end min-w-0">
                  <div className="space-y-1.5 min-w-0 @md/card:col-span-2">
                    <Label htmlFor="ov-repo-input">{t.policies.repoName}</Label>
                    <Input
                      ref={repoInputRef}
                      id="ov-repo-input"
                      value={draft.repo}
                      onChange={(e) => draft.setRepo(e.target.value)}
                      placeholder="acme/core-engine"
                      required
                    />
                  </div>
                  <div className="space-y-1.5">
                    <Label>{t.policies.enrollmentMode}</Label>
                    <AppSelect
                      layout="field"
                      value={draft.enrollmentMode}
                      ariaLabel={t.policies.enrollmentMode}
                      onValueChange={draft.setEnrollmentMode}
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
                      value={draft.mergeMethod}
                      ariaLabel={t.policies.mergeMethod}
                      onValueChange={draft.setMergeMethod}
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
                      value={draft.dryRun}
                      ariaLabel={t.policies.overrideDryRunLabel}
                      onValueChange={(v) => draft.setDryRun(v as TriSelectValue)}
                      options={[
                        { value: 'inherit', label: t.policies.inheritGlobal },
                        { value: 'false', label: t.policies.overrideDryRunLive },
                        { value: 'true', label: t.policies.overrideDryRunEnabled },
                      ]}
                    />
                  </div>
                  <div className="space-y-1.5">
                    <Label>{t.policies.overrideUpdateStyle}</Label>
                    <AppSelect
                      layout="field"
                      value={draft.updateStyle}
                      ariaLabel={t.policies.overrideUpdateStyle}
                      onValueChange={draft.setUpdateStyle}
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
                      value={draft.deleteBranch}
                      ariaLabel={t.policies.overrideDeleteBranch}
                      onValueChange={draft.setDeleteBranch}
                      options={[
                        { value: '', label: t.policies.inheritGlobal },
                        { value: 'repo_default', label: t.policies.deleteBranchRepoDefault },
                        { value: 'true', label: t.policies.deleteBranchTrue },
                        { value: 'false', label: t.policies.deleteBranchFalse },
                      ]}
                    />
                  </div>
                  <div className="space-y-1.5">
                    <Label>{t.policies.overridePRStatusComment}</Label>
                    <AppSelect
                      layout="field"
                      value={draft.prStatusComment}
                      ariaLabel={t.policies.overridePRStatusComment}
                      onValueChange={(v) => draft.setPRStatusComment(v as TriSelectValue)}
                      options={[
                        { value: 'inherit', label: t.policies.inheritGlobal },
                        { value: 'true', label: t.policies.optionTrue },
                        { value: 'false', label: t.policies.optionFalse },
                      ]}
                    />
                  </div>
                </div>
              </div>

              <div className="space-y-3 pt-4 border-t border-[var(--app-border)] min-w-0">
                <h3 className="text-xs font-semibold uppercase tracking-wide text-[var(--app-fg-muted)]">
                  {t.policies.sectionBatch}
                </h3>
                <div className="grid grid-cols-1 @md/card:grid-cols-2 @3xl/card:grid-cols-3 @5xl/card:grid-cols-4 gap-4 items-end min-w-0">
                  {(
                    [
                      {
                        key: 'batch-enabled',
                        label: t.policies.overrideBatchLabel,
                        value: draft.batchEnabled,
                        onChange: draft.setBatchEnabled,
                      },
                      {
                        key: 'cancel-main',
                        label: t.policies.overrideCancelMainLabel,
                        value: draft.cancelMain,
                        onChange: draft.setCancelMain,
                      },
                      {
                        key: 'cancel-queued',
                        label: t.policies.overrideCancelQueuedLabel,
                        value: draft.cancelQueued,
                        onChange: draft.setCancelQueued,
                      },
                      {
                        key: 'preempt-on-urgent',
                        label: t.policies.overridePreemptOnUrgent,
                        value: draft.preemptOnUrgent,
                        onChange: draft.setPreemptOnUrgent,
                      },
                    ] as const
                  ).map((field) => (
                    <div key={field.key} className="space-y-1.5">
                      <Label>{field.label}</Label>
                      <AppSelect
                        layout="field"
                        value={field.value}
                        ariaLabel={field.label}
                        onValueChange={(v) => field.onChange(v as TriSelectValue)}
                        options={[
                          { value: 'inherit', label: t.policies.inheritGlobal },
                          { value: 'true', label: t.policies.optionTrue },
                          { value: 'false', label: t.policies.optionFalse },
                        ]}
                      />
                    </div>
                  ))}
                  <div className="space-y-1.5">
                    <Label htmlFor="ov-ci-timeout">{t.policies.overrideCiTimeout}</Label>
                    <Input
                      id="ov-ci-timeout"
                      type="number"
                      min={1}
                      max={360}
                      value={draft.ciTimeoutMin}
                      placeholder={t.policies.inheritGlobalPlaceholder}
                      onChange={(e) => draft.setCiTimeoutMin(e.target.value)}
                    />
                  </div>
                  <div className="space-y-1.5">
                    <Label htmlFor="ov-batch-max">{t.policies.overrideBatchMaxSize}</Label>
                    <Input
                      id="ov-batch-max"
                      type="number"
                      min={2}
                      max={10}
                      value={draft.batchMaxSize}
                      placeholder={t.policies.inheritGlobalPlaceholder}
                      onChange={(e) => draft.setBatchMaxSize(e.target.value)}
                    />
                  </div>
                  <div className="space-y-1.5">
                    <Label htmlFor="ov-speculative-depth">{t.policies.overrideSpeculativeDepth}</Label>
                    <Input
                      id="ov-speculative-depth"
                      type="number"
                      min={1}
                      max={4}
                      value={draft.speculativeDepth}
                      placeholder={t.policies.inheritGlobalPlaceholder}
                      onChange={(e) => draft.setSpeculativeDepth(e.target.value)}
                    />
                  </div>
                </div>
              </div>

              <div className="space-y-3 pt-4 border-t border-[var(--app-border)] min-w-0">
                <h3 className="text-xs font-semibold uppercase tracking-wide text-[var(--app-fg-muted)]">
                  {t.policies.sectionAdvanced}
                </h3>
                <div className="grid grid-cols-1 @md/card:grid-cols-2 @3xl/card:grid-cols-3 @5xl/card:grid-cols-4 gap-4 items-end min-w-0">
                  <RepoOverrideCIResilienceFields
                    ciQueueWaitTimeoutMin={draft.ciQueueWaitMin}
                    ciEarlyFailFast={draft.ciEarlyFailFast}
                    ciFlakyRetryMax={draft.ciFlakyRetryMax}
                    ciFlakyRetryMaxFailedJobs={draft.ciFlakyMaxJobs}
                    ciFlakyRetryJobPatterns={draft.ciFlakyPatterns}
                    runnerBackpressureEnabled={draft.runnerBPEnabled}
                    runnerBackpressureThreshold={draft.runnerBPThreshold}
                    t={t}
                    onChangeQueueWaitTimeoutMin={draft.setCiQueueWaitMin}
                    onChangeEarlyFailFast={draft.setCiEarlyFailFast}
                    onChangeFlakyRetryMax={draft.setCiFlakyRetryMax}
                    onChangeFlakyRetryMaxFailedJobs={draft.setCiFlakyMaxJobs}
                    onChangeFlakyRetryJobPatterns={draft.setCiFlakyPatterns}
                    onChangeRunnerBackpressureEnabled={draft.setRunnerBPEnabled}
                    onChangeRunnerBackpressureThreshold={draft.setRunnerBPThreshold}
                  />
                  <RepoOverrideHygieneFields
                    autoReadySkipFailedCI={draft.autoReadySkipFailedCI}
                    prCommandsEnabled={draft.prCommandsEnabled}
                    botAuthors={draft.botAuthors}
                    authorPriorityWeights={draft.authorPriorityWeights}
                    t={t}
                    onChangeAutoReadySkipFailedCI={draft.setAutoReadySkipFailedCI}
                    onChangePRCommandsEnabled={draft.setPRCommandsEnabled}
                    onChangeBotAuthors={draft.setBotAuthors}
                    onChangeAuthorPriorityWeights={draft.setAuthorPriorityWeights}
                  />
                </div>
              </div>

              <RepoOverrideNamingFields
                repo={draft.repo}
                value={draft.naming}
                canWrite={canWritePolicies}
                t={t}
                locale={locale}
                onChange={draft.setNaming}
              />

              <div className="flex flex-wrap items-center justify-between gap-3 pt-1">
                <label className="inline-flex items-center gap-2.5 text-sm text-[var(--app-fg-muted)] cursor-pointer">
                  <Switch
                    checked={draft.paused}
                    disabled={!canWritePolicies}
                    aria-label={t.status.paused}
                    onCheckedChange={draft.setPaused}
                  />
                  <span>{t.status.paused}</span>
                </label>
                <Button type="submit" disabled={saveOverrideMut.isPending}>
                  <Save className="h-4 w-4" />
                  <span>{t.policies.saveOverride}</span>
                </Button>
              </div>
            </form>
          </DomainCard>
        </div>
      )}

      {isError && !overridesData ? (
        <div
          role="alert"
          className="rounded-xl border border-[var(--app-danger-border)] bg-[var(--app-danger-soft)] p-4 flex flex-wrap items-center justify-between gap-3 text-sm text-[var(--app-danger)]"
        >
          <span>{t.status.loadFailed}</span>
          <Button type="button" size="sm" variant="outline" onClick={() => void refetch()}>
            {t.status.retry}
          </Button>
        </div>
      ) : isLoading && !overridesData ? (
        <div className="space-y-3">
          <Skeleton className="h-20 w-full rounded-xl" />
          <Skeleton className="h-20 w-full rounded-xl" />
        </div>
      ) : (overridesData?.overrides ?? []).length === 0 ? (
        <EmptyState icon={FolderCog} title={t.policies.noOverrides} />
      ) : (
        <div className="space-y-3">
          {(overridesData?.overrides ?? []).map((ov) => (
            <RepoOverrideRow
              key={ov.repo_full_name}
              override={ov}
              canWritePolicies={canWritePolicies}
              t={t}
              onEdit={(item) => {
                setEditingRepoName(item.repo_full_name)
                draft.populate(item)
                formCardRef.current?.scrollIntoView?.({ behavior: 'smooth', block: 'start' })
                repoInputRef.current?.focus({ preventScroll: true })
              }}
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
