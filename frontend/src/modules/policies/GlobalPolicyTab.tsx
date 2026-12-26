import { useCallback, useEffect, useMemo, useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { AlertTriangle, RefreshCw, Sliders } from 'lucide-react'
import { api, type GlobalPolicy } from '@/api/client'
import { Button } from '@/components/ui/button'
import { DomainCard } from '@/components/ui/card'
import { AppSelect, Input, Label, Skeleton } from '@/components/ui/controls'
import { SettingSwitchList } from '@/components/ui/SettingSwitchList'
import { StickyFormSaveBar } from '@/components/ui/StickyFormSaveBar'
import { resolveApiErrorMessage } from '@/api/clientError'
import { getMessages } from '@/locales'
import { useUIStore } from '@/stores/uiStore'
import { BatchPolicySection } from './BatchPolicySection'
import { FreezeWindowsSection } from './FreezeWindowsSection'
import { GlobalPolicyAdvancedSection } from './GlobalPolicyAdvancedSection'
import { NamingPolicySection } from './NamingPolicySection'
import {
  buildGlobalSwitchItems,
  csvToList,
  formatPriorityWeights,
  normalizeGlobalBaseline,
  normalizeNamingTemplates,
  parseAuthorPriorityWeights,
  parsePriorityWeights,
} from './policyHelpers'

export function GlobalPolicyTab({ canWritePolicies }: { canWritePolicies: boolean }) {
  const { locale, showToast } = useUIStore()
  const t = getMessages(locale)
  const qc = useQueryClient()

  const {
    data: globalData,
    isLoading,
    isError,
    refetch,
  } = useQuery({ queryKey: ['policy-global'], queryFn: api.getGlobalPolicy })

  const [syncedGlobal, setSyncedGlobal] = useState<GlobalPolicy | null>(null)
  const [form, setForm] = useState<GlobalPolicy | null>(null)
  const [allowText, setAllowText] = useState('')
  const [denyText, setDenyText] = useState('')
  const [wfText, setWfText] = useState('')
  const [holdLabelsText, setHoldLabelsText] = useState('')
  const [explicitChecksText, setExplicitChecksText] = useState('')
  const [flakyJobPatternsText, setFlakyJobPatternsText] = useState('')
  const [priorityWeightsText, setPriorityWeightsText] = useState('')
  const [botAuthorsText, setBotAuthorsText] = useState('')
  const [authorPriorityWeightsText, setAuthorPriorityWeightsText] = useState('')

  const applyGlobalSnapshot = useCallback((next: GlobalPolicy) => {
    setSyncedGlobal(next)
    setForm(next)
    setAllowText(next.repo_allowlist.join(', '))
    setDenyText(next.repo_denylist.join(', '))
    setWfText(next.superseded_main_workflows.join(', '))
    setHoldLabelsText((next.hold_labels ?? []).join(', '))
    setExplicitChecksText((next.explicit_required_checks ?? []).join(', '))
    setFlakyJobPatternsText((next.ci_flaky_retry_job_patterns ?? []).join(', '))
    setPriorityWeightsText(formatPriorityWeights(next.priority_weights))
    setBotAuthorsText((next.bot_authors ?? []).join(', '))
    setAuthorPriorityWeightsText(formatPriorityWeights(next.author_priority_weights))
  }, [])

  const buildGlobalSnapshot = useCallback(
    (base: GlobalPolicy, priorityWeights: Record<string, number>, authorPriorityWeights: Record<string, number>) => ({
      ...base,
      require_approvals_before_enqueue: Boolean(base.require_approvals_before_enqueue),
      preempt_on_urgent: Boolean(base.preempt_on_urgent),
      freeze_windows: base.freeze_windows ?? [],
      naming: normalizeNamingTemplates(base.naming),
      repo_allowlist: csvToList(allowText),
      repo_denylist: csvToList(denyText),
      superseded_main_workflows: csvToList(wfText),
      hold_labels: csvToList(holdLabelsText),
      explicit_required_checks: csvToList(explicitChecksText),
      ci_flaky_retry_job_patterns: csvToList(flakyJobPatternsText),
      bot_authors: csvToList(botAuthorsText),
      priority_weights: priorityWeights,
      author_priority_weights: authorPriorityWeights,
      labels: {
        queue: base.labels.queue.trim(),
        failed: base.labels.failed.trim(),
        paused: base.labels.paused?.trim() || undefined,
      },
    }),
    [allowText, denyText, wfText, holdLabelsText, explicitChecksText, flakyJobPatternsText, botAuthorsText],
  )

  const isGlobalDirty = useMemo(() => {
    if (!form || !syncedGlobal) return false
    const parsedWeights = parsePriorityWeights(priorityWeightsText)
    const parsedAuthorWeights = parseAuthorPriorityWeights(authorPriorityWeightsText)
    if (!parsedWeights.ok || !parsedAuthorWeights.ok) return true
    const currentSnapshot = buildGlobalSnapshot(form, parsedWeights.value, parsedAuthorWeights.value)
    const baselineSnapshot = normalizeGlobalBaseline(syncedGlobal)
    return JSON.stringify(currentSnapshot) !== JSON.stringify(baselineSnapshot)
  }, [form, syncedGlobal, buildGlobalSnapshot, priorityWeightsText, authorPriorityWeightsText])

  useEffect(() => {
    if (!globalData || globalData === syncedGlobal) return
    if (!syncedGlobal || !isGlobalDirty) {
      applyGlobalSnapshot(globalData)
    }
  }, [globalData, syncedGlobal, isGlobalDirty, applyGlobalSnapshot])

  const hasRemoteGlobalUpdate = useMemo(() => {
    if (!syncedGlobal || !globalData || !isGlobalDirty) return false
    return JSON.stringify(globalData) !== JSON.stringify(syncedGlobal)
  }, [globalData, syncedGlobal, isGlobalDirty])

  const saveGlobalMut = useMutation({
    mutationFn: (next: GlobalPolicy) => api.updateGlobalPolicy(next),
    onSuccess: (saved) => {
      applyGlobalSnapshot(saved)
      qc.setQueryData(['policy-global'], saved)
      showToast('success', t.policies.saved)
      void qc.invalidateQueries({ queryKey: ['overview'] })
      void qc.invalidateQueries({ queryKey: ['naming-catalog'] })
    },
    onError: (e: Error) => showToast('error', resolveApiErrorMessage(e, t.apiErrors)),
  })

  function submitGlobalPolicy() {
    if (!form) return
    const parsedWeights = parsePriorityWeights(priorityWeightsText)
    if (!parsedWeights.ok) {
      showToast('error', t.policies.priorityWeightsInvalid)
      return
    }
    const parsedAuthorWeights = parseAuthorPriorityWeights(authorPriorityWeightsText)
    if (!parsedAuthorWeights.ok) {
      showToast('error', t.policies.authorPriorityWeightsInvalid)
      return
    }
    saveGlobalMut.mutate(buildGlobalSnapshot(form, parsedWeights.value, parsedAuthorWeights.value))
  }

  function handleSaveGlobal(e: React.FormEvent) {
    e.preventDefault()
    submitGlobalPolicy()
  }

  function handleResetGlobal() {
    if (syncedGlobal) applyGlobalSnapshot(syncedGlobal)
  }

  if (isError && !form) {
    return (
      <div
        role="alert"
        className="rounded-xl border border-[var(--app-danger-border)] bg-[var(--app-danger-soft)] p-4 flex flex-wrap items-center justify-between gap-3 text-sm text-[var(--app-danger)]"
      >
        <span>{t.status.loadFailed}</span>
        <Button type="button" size="sm" variant="outline" onClick={() => void refetch()}>
          {t.status.retry}
        </Button>
      </div>
    )
  }

  if (isLoading || !form) {
    return (
      <div className="space-y-4">
        <Skeleton className="h-44 w-full rounded-xl" />
        <Skeleton className="h-36 w-full rounded-xl" />
      </div>
    )
  }

  const switchItems = buildGlobalSwitchItems(form, canWritePolicies, t.policies, setForm)

  return (
    <form onSubmit={handleSaveGlobal} className="space-y-4 sm:space-y-6">
      {hasRemoteGlobalUpdate && globalData && (
        <div
          role="alert"
          data-testid="policies-remote-update-banner"
          className="rounded-xl border border-[var(--app-warning-border)] bg-[var(--app-warning-soft)] px-4 py-3 flex flex-wrap items-center justify-between gap-3"
        >
          <div className="flex items-start gap-2.5 min-w-0">
            <AlertTriangle className="h-4 w-4 text-[var(--app-warning)] shrink-0 mt-0.5" />
            <div className="min-w-0 space-y-0.5">
              <div className="text-sm font-semibold text-[var(--app-fg)]">{t.policies.remoteUpdateTitle}</div>
              <p className="text-xs text-[var(--app-fg-muted)]">{t.policies.remoteUpdateDesc}</p>
            </div>
          </div>
          <Button type="button" size="sm" variant="outline" onClick={() => applyGlobalSnapshot(globalData)}>
            <RefreshCw className="h-3.5 w-3.5" />
            <span>{t.policies.reloadLatest}</span>
          </Button>
        </div>
      )}

      <DomainCard title={t.policies.sectionSwitches} icon={Sliders}>
        <SettingSwitchList items={switchItems} />
      </DomainCard>

      <BatchPolicySection form={form} canWritePolicies={canWritePolicies} t={t} onChange={setForm} />

      <FreezeWindowsSection
        windows={form.freeze_windows ?? []}
        canWritePolicies={canWritePolicies}
        t={t}
        onChange={(freeze_windows) => setForm({ ...form, freeze_windows })}
      />

      <NamingPolicySection form={form} canWritePolicies={canWritePolicies} t={t} locale={locale} onChange={setForm} />

      <div className="grid grid-cols-1 @5xl/main:grid-cols-2 gap-4 sm:gap-6 min-w-0">
        <DomainCard title={t.policies.sectionMerge}>
          <div className="grid grid-cols-1 sm:grid-cols-2 gap-4 min-w-0">
            <div className="space-y-1.5">
              <Label>{t.policies.enrollmentMode}</Label>
              <AppSelect
                layout="field"
                disabled={!canWritePolicies}
                value={form.enrollment_mode}
                ariaLabel={t.policies.enrollmentMode}
                onValueChange={(v) => setForm({ ...form, enrollment_mode: v as GlobalPolicy['enrollment_mode'] })}
                options={[
                  { value: 'label', label: t.policies.enrollmentModeLabel },
                  { value: 'auto_ready', label: t.policies.enrollmentModeAutoReady },
                ]}
              />
            </div>
            <div className="space-y-1.5">
              <Label>{t.policies.mergeMethod}</Label>
              <AppSelect
                layout="field"
                disabled={!canWritePolicies}
                value={form.merge_method}
                ariaLabel={t.policies.mergeMethod}
                onValueChange={(v) => setForm({ ...form, merge_method: v as GlobalPolicy['merge_method'] })}
                options={[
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
              <Label>{t.policies.updateStyle}</Label>
              <AppSelect
                layout="field"
                disabled={!canWritePolicies}
                value={form.update_style}
                ariaLabel={t.policies.updateStyle}
                onValueChange={(v) => setForm({ ...form, update_style: v as GlobalPolicy['update_style'] })}
                options={[
                  { value: 'merge', label: t.policies.updateStyleMerge },
                  { value: 'rebase', label: t.policies.updateStyleRebase },
                ]}
              />
            </div>
            <div className="space-y-1.5">
              <Label>{t.policies.deleteBranch}</Label>
              <AppSelect
                layout="field"
                disabled={!canWritePolicies}
                value={form.delete_branch_after_merge}
                ariaLabel={t.policies.deleteBranch}
                onValueChange={(v) =>
                  setForm({ ...form, delete_branch_after_merge: v as GlobalPolicy['delete_branch_after_merge'] })
                }
                options={[
                  { value: 'repo_default', label: t.policies.deleteBranchRepoDefault },
                  { value: 'true', label: t.policies.deleteBranchTrue },
                  { value: 'false', label: t.policies.deleteBranchFalse },
                ]}
              />
            </div>
            <div className="space-y-1.5">
              <Label>{t.policies.requiredChecksMode}</Label>
              <AppSelect
                layout="field"
                disabled={!canWritePolicies}
                value={form.required_checks_mode}
                ariaLabel={t.policies.requiredChecksMode}
                onValueChange={(v) =>
                  setForm({ ...form, required_checks_mode: v as GlobalPolicy['required_checks_mode'] })
                }
                options={[
                  { value: 'branch_protection', label: t.policies.checksModeBranchProtection },
                  { value: 'explicit', label: t.policies.checksModeExplicit },
                  { value: 'any_success', label: t.policies.checksModeAnySuccess },
                ]}
              />
            </div>
            <div className="space-y-1.5">
              <Label>{t.policies.onActivePush}</Label>
              <AppSelect
                layout="field"
                disabled={!canWritePolicies}
                value={form.on_active_push}
                ariaLabel={t.policies.onActivePush}
                onValueChange={(v) => setForm({ ...form, on_active_push: v as GlobalPolicy['on_active_push'] })}
                options={[
                  { value: 'reverify', label: t.policies.onActivePushReverify },
                  { value: 'requeue_tail', label: t.policies.onActivePushRequeueTail },
                  { value: 'eject', label: t.policies.onActivePushEject },
                ]}
              />
            </div>
          </div>
        </DomainCard>

        <DomainCard title={t.policies.sectionTimeouts}>
          <div className="grid grid-cols-1 sm:grid-cols-2 gap-4 min-w-0">
            <div className="space-y-1.5">
              <Label htmlFor="policy-ci-timeout">{t.policies.ciTimeout}</Label>
              <Input
                id="policy-ci-timeout"
                type="number"
                min={1}
                max={360}
                disabled={!canWritePolicies}
                value={form.ci_timeout_min}
                onChange={(e) => setForm({ ...form, ci_timeout_min: Number(e.target.value) })}
              />
            </div>
            <div className="space-y-1.5">
              <Label htmlFor="policy-ci-appear-timeout">{t.policies.ciAppearTimeout}</Label>
              <Input
                id="policy-ci-appear-timeout"
                type="number"
                min={10}
                max={1800}
                disabled={!canWritePolicies}
                value={form.ci_appear_timeout_sec}
                onChange={(e) => setForm({ ...form, ci_appear_timeout_sec: Number(e.target.value) })}
              />
            </div>
            <div className="space-y-1.5">
              <Label htmlFor="policy-reconcile-active">{t.policies.reconcileActive}</Label>
              <Input
                id="policy-reconcile-active"
                type="number"
                min={3}
                max={300}
                disabled={!canWritePolicies}
                value={form.reconcile_active_sec}
                onChange={(e) => setForm({ ...form, reconcile_active_sec: Number(e.target.value) })}
              />
            </div>
            <div className="space-y-1.5">
              <Label htmlFor="policy-reconcile-idle">{t.policies.reconcileIdle}</Label>
              <Input
                id="policy-reconcile-idle"
                type="number"
                min={15}
                max={3600}
                disabled={!canWritePolicies}
                value={form.reconcile_idle_sec}
                onChange={(e) => setForm({ ...form, reconcile_idle_sec: Number(e.target.value) })}
              />
            </div>
          </div>
        </DomainCard>
      </div>

      <DomainCard title={t.policies.sectionScope}>
        <div className="grid grid-cols-1 md:grid-cols-2 gap-4 min-w-0">
          <div className="space-y-1.5">
            <Label htmlFor="policy-hold-labels">{t.policies.holdLabels}</Label>
            <Input
              id="policy-hold-labels"
              disabled={!canWritePolicies}
              value={holdLabelsText}
              onChange={(e) => setHoldLabelsText(e.target.value)}
              placeholder="do-not-merge, wip, hold"
            />
          </div>
          <div className="space-y-1.5">
            <Label htmlFor="policy-main-workflows">{t.policies.mainWorkflows}</Label>
            <Input
              id="policy-main-workflows"
              disabled={!canWritePolicies}
              value={wfText}
              onChange={(e) => setWfText(e.target.value)}
              placeholder="ci.yml, ci.yaml"
            />
          </div>
          <div className="space-y-1.5">
            <Label htmlFor="policy-allowlist">{t.policies.allowlist}</Label>
            <Input
              id="policy-allowlist"
              disabled={!canWritePolicies}
              value={allowText}
              onChange={(e) => setAllowText(e.target.value)}
              placeholder="acme/*"
            />
          </div>
          <div className="space-y-1.5">
            <Label htmlFor="policy-denylist">{t.policies.denylist}</Label>
            <Input
              id="policy-denylist"
              disabled={!canWritePolicies}
              value={denyText}
              onChange={(e) => setDenyText(e.target.value)}
              placeholder="org/legacy-*"
            />
          </div>
        </div>
      </DomainCard>

      <GlobalPolicyAdvancedSection
        form={form}
        canWritePolicies={canWritePolicies}
        isDirty={isGlobalDirty}
        saving={saveGlobalMut.isPending}
        explicitChecksText={explicitChecksText}
        flakyJobPatternsText={flakyJobPatternsText}
        priorityWeightsText={priorityWeightsText}
        botAuthorsText={botAuthorsText}
        authorPriorityWeightsText={authorPriorityWeightsText}
        t={t}
        onChangeForm={setForm}
        onChangeExplicitChecks={setExplicitChecksText}
        onChangeFlakyJobPatterns={setFlakyJobPatternsText}
        onChangePriorityWeights={setPriorityWeightsText}
        onChangeBotAuthors={setBotAuthorsText}
        onChangeAuthorPriorityWeights={setAuthorPriorityWeightsText}
      />

      <StickyFormSaveBar
        visible={isGlobalDirty}
        versionLabel={`CAS v${form.version}`}
        statusLabel={t.policies.unsavedChanges}
        statusTone="warning"
        saveLabel={t.policies.save}
        resetLabel={t.settings.reset}
        saving={saveGlobalMut.isPending}
        saveDisabled={!canWritePolicies}
        onSave={submitGlobalPolicy}
        onReset={handleResetGlobal}
      />
    </form>
  )
}
