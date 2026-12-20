import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { useSearchParams } from 'react-router-dom'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { AlertTriangle, ChevronDown, Cpu, FolderCog, Layers, Pencil, Plus, RefreshCw, Save, Sliders, Trash2, Wrench } from 'lucide-react'
import { api, type GlobalPolicy, type RepoOverride, type RunnerPool } from '@/api/client'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { DomainCard } from '@/components/ui/card'
import { AppCollapsible } from '@/components/ui/collapsible'
import { AppSelect, ConfirmDialog, EmptyState, Input, Label, PageHeader, Switch, Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/controls'
import { useAuthCapabilities } from '@/lib/useAuthCapabilities'
import { cn } from '@/lib/utils'
import { getMessages } from '@/locales'
import { useUIStore } from '@/stores/uiStore'

function csvToList(v: string): string[] {
  return v
    .split(',')
    .map((s) => s.trim())
    .filter(Boolean)
}

function formatPriorityWeights(weights?: Record<string, number>): string {
  if (!weights) return ''
  return Object.entries(weights)
    .sort(([a], [b]) => a.localeCompare(b))
    .map(([k, v]) => `${k}=${v}`)
    .join('\n')
}

function parsePriorityWeights(raw: string): { ok: true; value: Record<string, number> } | { ok: false } {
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

type PoliciesTab = 'global' | 'pools' | 'repos'

function parsePoliciesTab(raw: string | null): PoliciesTab {
  if (raw === 'pools' || raw === 'repos') return raw
  return 'global'
}

function triBoolToSelect(val: boolean | null | undefined): 'inherit' | 'true' | 'false' {
  if (val === true) return 'true'
  if (val === false) return 'false'
  return 'inherit'
}

export function PoliciesPage() {
  const { locale, showToast } = useUIStore()
  const t = getMessages(locale)
  const qc = useQueryClient()
  const { can } = useAuthCapabilities()
  const canWritePolicies = can('policies.write')
  const [searchParams, setSearchParams] = useSearchParams()
  const activeTab = parsePoliciesTab(searchParams.get('tab'))

  function handleTabChange(nextTab: string) {
    setSearchParams(
      (prev) => {
        const next = new URLSearchParams(prev)
        if (nextTab === 'global') next.delete('tab')
        else next.set('tab', nextTab)
        return next
      },
      { replace: true },
    )
  }

  const { data: globalData } = useQuery({ queryKey: ['policy-global'], queryFn: api.getGlobalPolicy })
  const { data: poolsData } = useQuery({ queryKey: ['policy-pools'], queryFn: api.listPools })
  const { data: overridesData } = useQuery({ queryKey: ['policy-repos'], queryFn: api.listRepoOverrides })

  const [syncedGlobal, setSyncedGlobal] = useState<GlobalPolicy | null>(null)
  const [form, setForm] = useState<GlobalPolicy | null>(null)
  const [allowText, setAllowText] = useState('')
  const [denyText, setDenyText] = useState('')
  const [wfText, setWfText] = useState('')
  const [holdLabelsText, setHoldLabelsText] = useState('')
  const [explicitChecksText, setExplicitChecksText] = useState('')
  const [priorityWeightsText, setPriorityWeightsText] = useState('')
  const [advancedOpen, setAdvancedOpen] = useState(false)
  const advancedTriggerRef = useRef<HTMLButtonElement | null>(null)

  // Pool editor state
  const [poolName, setPoolName] = useState('')
  const [poolMax, setPoolMax] = useState(1)
  const [poolPatterns, setPoolPatterns] = useState('*')
  const [poolEnabled, setPoolEnabled] = useState(true)
  const [deletePoolTarget, setDeletePoolTarget] = useState<string | null>(null)

  // Repo override editor state
  const [ovRepo, setOvRepo] = useState('')
  const [ovEnrollmentMode, setOvEnrollmentMode] = useState('')
  const [ovMergeMethod, setOvMergeMethod] = useState('')
  const [ovUpdateStyle, setOvUpdateStyle] = useState('')
  const [ovDeleteBranch, setOvDeleteBranch] = useState('')
  const [ovCiTimeoutMin, setOvCiTimeoutMin] = useState('')
  const [ovBatchMaxSize, setOvBatchMaxSize] = useState('')
  const [ovDryRun, setOvDryRun] = useState<'inherit' | 'true' | 'false'>('inherit')
  const [ovCancelMain, setOvCancelMain] = useState<'inherit' | 'true' | 'false'>('inherit')
  const [ovCancelQueued, setOvCancelQueued] = useState<'inherit' | 'true' | 'false'>('inherit')
  const [ovBatchEnabled, setOvBatchEnabled] = useState<'inherit' | 'true' | 'false'>('inherit')
  const [ovPRStatusComment, setOvPRStatusComment] = useState<'inherit' | 'true' | 'false'>('inherit')
  const [ovPaused, setOvPaused] = useState(false)
  const [deleteOvTarget, setDeleteOvTarget] = useState<{ owner: string; repo: string } | null>(null)

  const applyGlobalSnapshot = useCallback((next: GlobalPolicy) => {
    setSyncedGlobal(next)
    setForm(next)
    setAllowText(next.repo_allowlist.join(', '))
    setDenyText(next.repo_denylist.join(', '))
    setWfText(next.superseded_main_workflows.join(', '))
    setHoldLabelsText((next.hold_labels ?? []).join(', '))
    setExplicitChecksText((next.explicit_required_checks ?? []).join(', '))
    setPriorityWeightsText(formatPriorityWeights(next.priority_weights))
  }, [])

  const isGlobalDirty = useMemo(() => {
    if (!form || !syncedGlobal) return false
    const parsedWeights = parsePriorityWeights(priorityWeightsText)
    if (!parsedWeights.ok) return true
    const currentSnapshot = {
      ...form,
      repo_allowlist: csvToList(allowText),
      repo_denylist: csvToList(denyText),
      superseded_main_workflows: csvToList(wfText),
      hold_labels: csvToList(holdLabelsText),
      explicit_required_checks: csvToList(explicitChecksText),
      priority_weights: parsedWeights.value,
      labels: {
        queue: form.labels.queue.trim(),
        failed: form.labels.failed.trim(),
        paused: form.labels.paused?.trim() || undefined,
      },
    }
    const baselineSnapshot = {
      ...syncedGlobal,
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
    return JSON.stringify(currentSnapshot) !== JSON.stringify(baselineSnapshot)
  }, [form, syncedGlobal, allowText, denyText, wfText, holdLabelsText, explicitChecksText, priorityWeightsText])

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
    },
    onError: (e: Error) => showToast('error', e.message),
  })

  const savePoolMut = useMutation({
    mutationFn: (pool: RunnerPool) => api.upsertPool(pool),
    onSuccess: () => {
      showToast('success', t.policies.saved)
      setPoolName('')
      void qc.invalidateQueries({ queryKey: ['policy-pools'] })
      void qc.invalidateQueries({ queryKey: ['overview'] })
    },
    onError: (e: Error) => showToast('error', e.message),
  })

  const deletePoolMut = useMutation({
    mutationFn: (name: string) => api.deletePool(name),
    onSuccess: () => {
      setDeletePoolTarget(null)
      void qc.invalidateQueries({ queryKey: ['policy-pools'] })
      void qc.invalidateQueries({ queryKey: ['overview'] })
    },
    onError: (e: Error) => showToast('error', e.message),
  })

  function resetOverrideEditor() {
    setOvRepo('')
    setOvEnrollmentMode('')
    setOvMergeMethod('')
    setOvUpdateStyle('')
    setOvDeleteBranch('')
    setOvCiTimeoutMin('')
    setOvBatchMaxSize('')
    setOvDryRun('inherit')
    setOvCancelMain('inherit')
    setOvCancelQueued('inherit')
    setOvBatchEnabled('inherit')
    setOvPRStatusComment('inherit')
    setOvPaused(false)
  }

  const saveOverrideMut = useMutation({
    mutationFn: ({ owner, repo, ov }: { owner: string; repo: string; ov: RepoOverride }) =>
      api.upsertRepoOverride(owner, repo, ov),
    onSuccess: () => {
      showToast('success', t.policies.saved)
      resetOverrideEditor()
      void qc.invalidateQueries({ queryKey: ['policy-repos'] })
      void qc.invalidateQueries({ queryKey: ['queues'] })
    },
    onError: (e: Error) => showToast('error', e.message),
  })

  const deleteOverrideMut = useMutation({
    mutationFn: ({ owner, repo }: { owner: string; repo: string }) => api.deleteRepoOverride(owner, repo),
    onSuccess: () => {
      setDeleteOvTarget(null)
      void qc.invalidateQueries({ queryKey: ['policy-repos'] })
      void qc.invalidateQueries({ queryKey: ['queues'] })
    },
    onError: (e: Error) => showToast('error', e.message),
  })

  function handleSaveGlobal(e: React.FormEvent) {
    e.preventDefault()
    if (!form) return
    const parsedWeights = parsePriorityWeights(priorityWeightsText)
    if (!parsedWeights.ok) {
      showToast('error', t.policies.priorityWeightsInvalid)
      return
    }
    saveGlobalMut.mutate({
      ...form,
      repo_allowlist: csvToList(allowText),
      repo_denylist: csvToList(denyText),
      superseded_main_workflows: csvToList(wfText),
      hold_labels: csvToList(holdLabelsText),
      explicit_required_checks: csvToList(explicitChecksText),
      priority_weights: parsedWeights.value,
      labels: {
        queue: form.labels.queue.trim(),
        failed: form.labels.failed.trim(),
        paused: form.labels.paused?.trim() || undefined,
      },
    })
  }

  function handleSavePool(e: React.FormEvent) {
    e.preventDefault()
    if (!poolName.trim()) return
    savePoolMut.mutate({
      name: poolName.trim(),
      max_active: Math.max(1, Number(poolMax) || 1),
      repo_patterns: csvToList(poolPatterns),
      enabled: poolEnabled,
    })
  }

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
    const parsedCiTimeout = ovCiTimeoutMin.trim() === '' ? null : Number(ovCiTimeoutMin)
    const parsedBatchMax = ovBatchMaxSize.trim() === '' ? null : Number(ovBatchMaxSize)
    const ov: RepoOverride = {
      ...(existing ?? {}),
      repo_full_name: fullName,
      paused: ovPaused,
      enrollment_mode: ovEnrollmentMode || undefined,
      merge_method: ovMergeMethod || undefined,
      update_style: ovUpdateStyle || undefined,
      delete_branch_after_merge: ovDeleteBranch || undefined,
      ci_timeout_min: parsedCiTimeout !== null && Number.isFinite(parsedCiTimeout) ? parsedCiTimeout : null,
      batch_max_size: parsedBatchMax !== null && Number.isFinite(parsedBatchMax) ? parsedBatchMax : null,
      dry_run: ovDryRun === 'inherit' ? null : ovDryRun === 'true',
      cancel_superseded_main_ci: ovCancelMain === 'inherit' ? null : ovCancelMain === 'true',
      cancel_queued_pr_ci: ovCancelQueued === 'inherit' ? null : ovCancelQueued === 'true',
      batch_enabled: ovBatchEnabled === 'inherit' ? null : ovBatchEnabled === 'true',
      pr_status_comment_enabled: ovPRStatusComment === 'inherit' ? null : ovPRStatusComment === 'true',
    }
    saveOverrideMut.mutate({ owner, repo, ov })
  }

  function populateOverrideEditor(ov: RepoOverride) {
    setOvRepo(ov.repo_full_name)
    setOvEnrollmentMode(ov.enrollment_mode ?? '')
    setOvMergeMethod(ov.merge_method ?? '')
    setOvUpdateStyle(ov.update_style ?? '')
    setOvDeleteBranch(ov.delete_branch_after_merge ?? '')
    setOvCiTimeoutMin(ov.ci_timeout_min !== null && ov.ci_timeout_min !== undefined ? String(ov.ci_timeout_min) : '')
    setOvBatchMaxSize(ov.batch_max_size !== null && ov.batch_max_size !== undefined ? String(ov.batch_max_size) : '')
    setOvDryRun(triBoolToSelect(ov.dry_run))
    setOvCancelMain(triBoolToSelect(ov.cancel_superseded_main_ci))
    setOvCancelQueued(triBoolToSelect(ov.cancel_queued_pr_ci))
    setOvBatchEnabled(triBoolToSelect(ov.batch_enabled))
    setOvPRStatusComment(triBoolToSelect(ov.pr_status_comment_enabled))
    setOvPaused(Boolean(ov.paused))
  }

  function formatMergeMethodLabel(method: string): string {
    switch (method) {
      case 'auto':
        return t.policies.mergeMethodAuto
      case 'merge':
        return t.policies.mergeMethodMerge
      case 'squash':
        return t.policies.mergeMethodSquash
      case 'rebase':
        return t.policies.mergeMethodRebase
      case 'rebase-merge':
        return t.policies.mergeMethodRebaseMerge
      case 'fast-forward-only':
        return t.policies.mergeMethodFastForward
      default:
        return method
    }
  }

  return (
    <div className="min-w-0 space-y-6">
      <PageHeader title={t.policies.title} description={t.policies.subtitle} />

      <Tabs value={activeTab} onValueChange={handleTabChange} className="space-y-5">
        <TabsList>
          <TabsTrigger value="global">
            <Sliders className="h-4 w-4" />
            <span>{t.policies.globalTab}</span>
          </TabsTrigger>
          <TabsTrigger value="pools">
            <Cpu className="h-4 w-4" />
            <span>{t.policies.poolsTab}</span>
          </TabsTrigger>
          <TabsTrigger value="repos">
            <FolderCog className="h-4 w-4" />
            <span>{t.policies.reposTab}</span>
          </TabsTrigger>
        </TabsList>

        <TabsContent value="global">
          {form && (
            <form onSubmit={handleSaveGlobal} className="space-y-6">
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
                <div className="grid grid-cols-1 md:grid-cols-2 gap-3 sm:gap-4 min-w-0">
                  <div className="flex items-start justify-between gap-3 rounded-xl border border-[var(--app-border)] bg-[var(--app-surface-muted)]/40 p-3.5 sm:p-4 min-w-0">
                    <div className="min-w-0 space-y-1">
                      <div className="text-sm font-medium text-[var(--app-fg)]">{t.policies.enabled}</div>
                      <p className="text-xs text-[var(--app-fg-muted)] leading-relaxed">{t.policies.enabledHint}</p>
                    </div>
                    <Switch
                      checked={form.enabled}
                      disabled={!canWritePolicies}
                      onCheckedChange={(v) => setForm({ ...form, enabled: v })}
                    />
                  </div>
                  <div className="flex items-start justify-between gap-3 rounded-xl border border-[var(--app-border)] bg-[var(--app-surface-muted)]/40 p-3.5 sm:p-4 min-w-0">
                    <div className="min-w-0 space-y-1">
                      <div className="text-sm font-medium text-[var(--app-fg)]">{t.policies.dryRun}</div>
                      <p className="text-xs text-[var(--app-fg-muted)] leading-relaxed">{t.policies.dryRunHint}</p>
                    </div>
                    <Switch
                      checked={form.dry_run}
                      disabled={!canWritePolicies}
                      onCheckedChange={(v) => setForm({ ...form, dry_run: v })}
                    />
                  </div>
                  <div className="flex items-start justify-between gap-3 rounded-xl border border-[var(--app-border)] bg-[var(--app-surface-muted)]/40 p-3.5 sm:p-4 min-w-0">
                    <div className="min-w-0 space-y-1">
                      <div className="text-sm font-medium text-[var(--app-fg)]">{t.policies.cancelMainCI}</div>
                      <p className="text-xs text-[var(--app-fg-muted)] leading-relaxed">{t.policies.cancelMainCIHint}</p>
                    </div>
                    <Switch
                      checked={form.cancel_superseded_main_ci}
                      disabled={!canWritePolicies}
                      onCheckedChange={(v) => setForm({ ...form, cancel_superseded_main_ci: v })}
                    />
                  </div>
                  <div className="flex items-start justify-between gap-3 rounded-xl border border-[var(--app-border)] bg-[var(--app-surface-muted)]/40 p-3.5 sm:p-4 min-w-0">
                    <div className="min-w-0 space-y-1">
                      <div className="text-sm font-medium text-[var(--app-fg)]">{t.policies.cancelQueuedPRCI}</div>
                      <p className="text-xs text-[var(--app-fg-muted)] leading-relaxed">{t.policies.cancelQueuedPRCIHint}</p>
                    </div>
                    <Switch
                      checked={Boolean(form.cancel_queued_pr_ci)}
                      disabled={!canWritePolicies}
                      onCheckedChange={(v) => setForm({ ...form, cancel_queued_pr_ci: v })}
                    />
                  </div>
                </div>
              </DomainCard>

              <DomainCard title={t.policies.sectionBatch} icon={Layers}>
                <div className="space-y-4">
                  <div className="flex items-start justify-between gap-3 rounded-xl border border-[var(--app-border)] bg-[var(--app-surface-muted)]/40 p-3.5 sm:p-4 min-w-0">
                    <div className="min-w-0 space-y-1">
                      <div className="text-sm font-medium text-[var(--app-fg)]">{t.policies.batchEnabled}</div>
                      <p className="text-xs text-[var(--app-fg-muted)] leading-relaxed">{t.policies.batchEnabledHint}</p>
                    </div>
                    <Switch
                      checked={Boolean(form.batch_enabled)}
                      disabled={!canWritePolicies}
                      onCheckedChange={(v) => setForm({ ...form, batch_enabled: v })}
                    />
                  </div>
                  <div className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-4 gap-4 min-w-0">
                    <div className="space-y-1.5">
                      <Label>{t.policies.batchMaxSize}</Label>
                      <Input
                        type="number"
                        min={2}
                        max={10}
                        disabled={!canWritePolicies}
                        value={form.batch_max_size ?? 3}
                        onChange={(e) => setForm({ ...form, batch_max_size: Number(e.target.value) })}
                      />
                    </div>
                    <div className="space-y-1.5">
                      <Label>{t.policies.batchMinWaitSec}</Label>
                      <Input
                        type="number"
                        min={0}
                        max={300}
                        disabled={!canWritePolicies}
                        value={form.batch_min_wait_sec ?? 15}
                        onChange={(e) => setForm({ ...form, batch_min_wait_sec: Number(e.target.value) })}
                      />
                    </div>
                    <div className="space-y-1.5">
                      <Label>{t.policies.batchFallbackStrategy}</Label>
                      <AppSelect
                        value={form.batch_fallback_strategy ?? 'bisect'}
                        onValueChange={(v) =>
                          setForm({
                            ...form,
                            batch_fallback_strategy: v as GlobalPolicy['batch_fallback_strategy'],
                          })
                        }
                        options={[
                          { value: 'bisect', label: t.policies.batchFallbackBisect },
                          { value: 'serial', label: t.policies.batchFallbackSerial },
                        ]}
                      />
                    </div>
                    <div className="space-y-1.5">
                      <Label>{t.policies.batchCommitStyle}</Label>
                      <AppSelect
                        value={form.batch_commit_style ?? 'merge'}
                        onValueChange={(v) =>
                          setForm({
                            ...form,
                            batch_commit_style: v as GlobalPolicy['batch_commit_style'],
                          })
                        }
                        options={[
                          { value: 'merge', label: t.policies.batchCommitMerge },
                          { value: 'squash', label: t.policies.batchCommitSquash },
                        ]}
                      />
                    </div>
                  </div>
                </div>
              </DomainCard>

              <div className="grid grid-cols-1 xl:grid-cols-2 gap-6 min-w-0">
                <DomainCard title={t.policies.sectionMerge}>
                  <div className="grid grid-cols-1 sm:grid-cols-2 gap-4 min-w-0">
                    <div className="space-y-1.5 sm:col-span-2">
                      <Label>{t.policies.enrollmentMode}</Label>
                      <AppSelect
                        value={form.enrollment_mode}
                        onValueChange={(v) =>
                          setForm({ ...form, enrollment_mode: v as GlobalPolicy['enrollment_mode'] })
                        }
                        options={[
                          { value: 'label', label: t.policies.enrollmentModeLabel },
                          { value: 'auto_ready', label: t.policies.enrollmentModeAutoReady },
                        ]}
                      />
                    </div>
                    <div className="space-y-1.5">
                      <Label>{t.policies.mergeMethod}</Label>
                      <AppSelect
                        value={form.merge_method}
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
                        value={form.update_style}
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
                        value={form.delete_branch_after_merge}
                        onValueChange={(v) =>
                          setForm({
                            ...form,
                            delete_branch_after_merge: v as GlobalPolicy['delete_branch_after_merge'],
                          })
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
                        value={form.required_checks_mode}
                        onValueChange={(v) =>
                          setForm({
                            ...form,
                            required_checks_mode: v as GlobalPolicy['required_checks_mode'],
                          })
                        }
                        options={[
                          { value: 'branch_protection', label: t.policies.checksModeBranchProtection },
                          { value: 'explicit', label: t.policies.checksModeExplicit },
                          { value: 'any_success', label: t.policies.checksModeAnySuccess },
                        ]}
                      />
                    </div>
                    <div className="space-y-1.5 sm:col-span-2">
                      <Label>{t.policies.onActivePush}</Label>
                      <AppSelect
                        value={form.on_active_push}
                        onValueChange={(v) =>
                          setForm({ ...form, on_active_push: v as GlobalPolicy['on_active_push'] })
                        }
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
                      <Label>{t.policies.ciTimeout}</Label>
                      <Input
                        type="number"
                        min={1}
                        max={360}
                        value={form.ci_timeout_min}
                        onChange={(e) => setForm({ ...form, ci_timeout_min: Number(e.target.value) })}
                      />
                    </div>
                    <div className="space-y-1.5">
                      <Label>{t.policies.ciAppearTimeout}</Label>
                      <Input
                        type="number"
                        min={10}
                        max={1800}
                        value={form.ci_appear_timeout_sec}
                        onChange={(e) => setForm({ ...form, ci_appear_timeout_sec: Number(e.target.value) })}
                      />
                    </div>
                    <div className="space-y-1.5">
                      <Label>{t.policies.reconcileActive}</Label>
                      <Input
                        type="number"
                        min={3}
                        max={300}
                        value={form.reconcile_active_sec}
                        onChange={(e) => setForm({ ...form, reconcile_active_sec: Number(e.target.value) })}
                      />
                    </div>
                    <div className="space-y-1.5">
                      <Label>{t.policies.reconcileIdle}</Label>
                      <Input
                        type="number"
                        min={15}
                        max={3600}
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
                    <Label>{t.policies.holdLabels}</Label>
                    <Input
                      value={holdLabelsText}
                      onChange={(e) => setHoldLabelsText(e.target.value)}
                      placeholder="do-not-merge, wip, hold"
                    />
                  </div>
                  <div className="space-y-1.5">
                    <Label>{t.policies.mainWorkflows}</Label>
                    <Input value={wfText} onChange={(e) => setWfText(e.target.value)} placeholder="ci.yml, ci.yaml" />
                  </div>
                  <div className="space-y-1.5">
                    <Label>{t.policies.allowlist}</Label>
                    <Input value={allowText} onChange={(e) => setAllowText(e.target.value)} placeholder="acme/*" />
                  </div>
                  <div className="space-y-1.5">
                    <Label>{t.policies.denylist}</Label>
                    <Input value={denyText} onChange={(e) => setDenyText(e.target.value)} placeholder="org/legacy-*" />
                  </div>
                </div>
              </DomainCard>

              <DomainCard
                title={t.policies.sectionAdvanced}
                description={t.policies.advancedDesc}
                icon={Wrench}
                actions={
                  <Button
                    ref={advancedTriggerRef}
                    type="button"
                    size="sm"
                    variant="outline"
                    data-testid="toggle-advanced-policy"
                    aria-expanded={advancedOpen}
                    onClick={() => setAdvancedOpen((v) => !v)}
                  >
                    <ChevronDown className={cn('h-3.5 w-3.5 transition-transform duration-[var(--app-motion-ui)] ease-[var(--app-motion-easing)]', advancedOpen && 'rotate-180')} />
                    <span>{advancedOpen ? t.policies.advancedCollapse : t.policies.advancedExpand}</span>
                  </Button>
                }
              >
                <AppCollapsible open={advancedOpen} triggerRef={advancedTriggerRef} testId="advanced-policy-fields" innerClassName="space-y-4">
                    <div className="flex items-start justify-between gap-3 rounded-xl border border-[var(--app-border)] bg-[var(--app-surface-muted)]/40 p-3.5 sm:p-4 min-w-0">
                      <div className="min-w-0 space-y-1">
                        <div className="text-sm font-medium text-[var(--app-fg)]">
                          {t.policies.prStatusCommentEnabled}
                        </div>
                        <p className="text-xs text-[var(--app-fg-muted)] leading-relaxed">
                          {t.policies.prStatusCommentEnabledHint}
                        </p>
                      </div>
                      <Switch
                        checked={Boolean(form.pr_status_comment_enabled)}
                        disabled={!canWritePolicies}
                        aria-label={t.policies.prStatusCommentEnabled}
                        onCheckedChange={(v) => setForm({ ...form, pr_status_comment_enabled: v })}
                      />
                    </div>

                    <div className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-4 gap-4 min-w-0">
                      <div className="space-y-1.5">
                        <Label htmlFor="policy-label-queue">{t.policies.labelQueue}</Label>
                        <Input
                          id="policy-label-queue"
                          disabled={!canWritePolicies}
                          value={form.labels.queue}
                          onChange={(e) => setForm({ ...form, labels: { ...form.labels, queue: e.target.value } })}
                        />
                      </div>
                      <div className="space-y-1.5">
                        <Label htmlFor="policy-label-failed">{t.policies.labelFailed}</Label>
                        <Input
                          id="policy-label-failed"
                          disabled={!canWritePolicies}
                          value={form.labels.failed}
                          onChange={(e) => setForm({ ...form, labels: { ...form.labels, failed: e.target.value } })}
                        />
                      </div>
                      <div className="space-y-1.5">
                        <Label htmlFor="policy-label-paused">{t.policies.labelPaused}</Label>
                        <Input
                          id="policy-label-paused"
                          disabled={!canWritePolicies}
                          value={form.labels.paused ?? ''}
                          onChange={(e) => setForm({ ...form, labels: { ...form.labels, paused: e.target.value } })}
                        />
                      </div>
                      <div className="space-y-1.5">
                        <Label htmlFor="policy-max-push-retries">{t.policies.maxActivePushRetries}</Label>
                        <Input
                          id="policy-max-push-retries"
                          type="number"
                          min={0}
                          max={20}
                          disabled={!canWritePolicies}
                          value={form.max_active_push_retries}
                          onChange={(e) => setForm({ ...form, max_active_push_retries: Number(e.target.value) })}
                        />
                      </div>
                    </div>

                    <div className="grid grid-cols-1 md:grid-cols-2 gap-4 min-w-0">
                      <div className="space-y-1.5">
                        <Label htmlFor="policy-explicit-checks">{t.policies.explicitRequiredChecks}</Label>
                        <Input
                          id="policy-explicit-checks"
                          disabled={!canWritePolicies}
                          value={explicitChecksText}
                          onChange={(e) => setExplicitChecksText(e.target.value)}
                          placeholder="ci / test, ci / lint"
                        />
                        <p className="text-xs text-[var(--app-fg-muted)]">{t.policies.explicitRequiredChecksHint}</p>
                      </div>
                      <div className="space-y-1.5">
                        <Label htmlFor="policy-priority-weights">{t.policies.priorityWeights}</Label>
                        <textarea
                          id="policy-priority-weights"
                          rows={4}
                          disabled={!canWritePolicies}
                          value={priorityWeightsText}
                          onChange={(e) => setPriorityWeightsText(e.target.value)}
                          placeholder={'priority/urgent=0\npriority/high=10\npriority/low=80'}
                          className="flex w-full rounded-lg border border-[var(--app-border-control)] bg-[var(--app-surface)] px-3 py-2 font-mono text-xs text-[var(--app-fg)] placeholder:text-[var(--app-fg-faint)] shadow-2xs transition-colors focus-visible:outline-none focus-visible:border-[var(--app-primary)] focus-visible:ring-2 focus-visible:ring-[var(--app-ring)] disabled:opacity-50"
                        />
                        <p className="text-xs text-[var(--app-fg-muted)]">{t.policies.priorityWeightsHint}</p>
                      </div>
                    </div>
                </AppCollapsible>

                <div className="flex flex-wrap items-center justify-between gap-3 pt-5 mt-5 border-t border-[var(--app-border)]">
                  <div className="flex flex-wrap items-center gap-2">
                    <Badge variant="neutral" className="font-mono">
                      CAS v{form.version}
                    </Badge>
                    {isGlobalDirty && (
                      <Badge variant="warning" dot>
                        {t.policies.unsavedChanges}
                      </Badge>
                    )}
                  </div>
                  {canWritePolicies && (
                    <Button type="submit" disabled={saveGlobalMut.isPending}>
                      <Save className="h-4 w-4" />
                      <span>{t.policies.save}</span>
                    </Button>
                  )}
                </div>
              </DomainCard>
            </form>
          )}
        </TabsContent>

        <TabsContent value="pools" className="space-y-5">
          {canWritePolicies && (
            <DomainCard title={t.policies.poolsTab} icon={Cpu}>
              <form onSubmit={handleSavePool} className="grid grid-cols-1 md:grid-cols-12 gap-4 items-end min-w-0">
                <div className="space-y-1.5 min-w-0 md:col-span-3">
                  <Label>{t.policies.poolName}</Label>
                  <Input value={poolName} onChange={(e) => setPoolName(e.target.value)} placeholder="shared-ci" required />
                </div>
                <div className="space-y-1.5 min-w-0 md:col-span-2">
                  <Label>{t.policies.maxActive}</Label>
                  <Input
                    type="number"
                    min={1}
                    max={100}
                    value={poolMax}
                    onChange={(e) => setPoolMax(Number(e.target.value))}
                  />
                </div>
                <div className="space-y-1.5 min-w-0 md:col-span-4">
                  <Label>{t.policies.repoPatterns}</Label>
                  <Input
                    value={poolPatterns}
                    onChange={(e) => setPoolPatterns(e.target.value)}
                    placeholder="acme/core-engine, acme/web-app"
                  />
                </div>
                <div className="flex flex-wrap items-center gap-3 md:col-span-3">
                  <Switch checked={poolEnabled} onCheckedChange={setPoolEnabled} />
                  <Button type="submit" className="flex-1 min-w-[7rem]" disabled={savePoolMut.isPending}>
                    <Plus className="h-4 w-4" />
                    <span>{t.policies.addPool}</span>
                  </Button>
                </div>
              </form>
            </DomainCard>
          )}

          <div className="grid grid-cols-1 md:grid-cols-2 gap-4 min-w-0">
            {(poolsData?.pools ?? []).map((p) => (
              <DomainCard
                key={p.name}
                title={p.name}
                icon={Cpu}
                actions={
                  canWritePolicies ? (
                    <div className="flex flex-wrap items-center gap-1.5">
                      <Button
                        size="sm"
                        variant="outline"
                        onClick={() => {
                          setPoolName(p.name)
                          setPoolMax(p.max_active)
                          setPoolPatterns(p.repo_patterns.join(', '))
                          setPoolEnabled(p.enabled)
                        }}
                      >
                        <Pencil className="h-3.5 w-3.5" />
                        <span>{t.policies.edit}</span>
                      </Button>
                      <Button
                        size="iconSm"
                        variant="danger"
                        aria-label={t.policies.delete}
                        onClick={() => setDeletePoolTarget(p.name)}
                      >
                        <Trash2 className="h-3.5 w-3.5" />
                      </Button>
                    </div>
                  ) : undefined
                }
              >
                <div className="space-y-3">
                  <Badge variant={p.enabled ? 'success' : 'neutral'} dot>
                    {t.policies.maxActiveBadge.replace('{count}', String(p.max_active))}
                  </Badge>
                  <div className="flex flex-wrap gap-1.5">
                    {(p.repo_patterns.length ? p.repo_patterns : ['*']).map((pat) => (
                      <span
                        key={pat}
                        className="rounded-md border border-[var(--app-border)] bg-[var(--app-surface-muted)] px-2 py-1 font-mono text-xs text-[var(--app-fg-muted)] break-all"
                      >
                        {pat}
                      </span>
                    ))}
                  </div>
                </div>
              </DomainCard>
            ))}
          </div>
        </TabsContent>

        <TabsContent value="repos" className="space-y-5">
          <DomainCard title={t.policies.reposTab} icon={FolderCog}>
            <form onSubmit={handleSaveOverride} className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-6 gap-4 items-end min-w-0">
              <div className="space-y-1.5 min-w-0 sm:col-span-2">
                <Label>{t.policies.repoName}</Label>
                <Input value={ovRepo} onChange={(e) => setOvRepo(e.target.value)} placeholder="acme/core-engine" required />
              </div>
              <div className="space-y-1.5">
                <Label>{t.policies.enrollmentMode}</Label>
                <AppSelect
                  value={ovEnrollmentMode}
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
                  value={ovMergeMethod}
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
                  value={ovDryRun}
                  onValueChange={(v) => setOvDryRun(v as 'inherit' | 'true' | 'false')}
                  options={[
                    { value: 'inherit', label: t.policies.inheritGlobal },
                    { value: 'false', label: t.policies.overrideDryRunLive },
                    { value: 'true', label: t.policies.overrideDryRunEnabled },
                  ]}
                />
              </div>
              <div className="space-y-1.5">
                <Label>{t.policies.overrideCancelMainLabel}</Label>
                <AppSelect
                  value={ovCancelMain}
                  onValueChange={(v) => setOvCancelMain(v as 'inherit' | 'true' | 'false')}
                  options={[
                    { value: 'inherit', label: t.policies.inheritGlobal },
                    { value: 'true', label: t.policies.optionTrue },
                    { value: 'false', label: t.policies.optionFalse },
                  ]}
                />
              </div>
              <div className="space-y-1.5">
                <Label>{t.policies.overrideCancelQueuedLabel}</Label>
                <AppSelect
                  value={ovCancelQueued}
                  onValueChange={(v) => setOvCancelQueued(v as 'inherit' | 'true' | 'false')}
                  options={[
                    { value: 'inherit', label: t.policies.inheritGlobal },
                    { value: 'true', label: t.policies.optionTrue },
                    { value: 'false', label: t.policies.optionFalse },
                  ]}
                />
              </div>
              <div className="space-y-1.5">
                <Label>{t.policies.overrideBatchLabel}</Label>
                <AppSelect
                  value={ovBatchEnabled}
                  onValueChange={(v) => setOvBatchEnabled(v as 'inherit' | 'true' | 'false')}
                  options={[
                    { value: 'inherit', label: t.policies.inheritGlobal },
                    { value: 'true', label: t.policies.optionTrue },
                    { value: 'false', label: t.policies.optionFalse },
                  ]}
                />
              </div>
              <div className="space-y-1.5">
                <Label>{t.policies.overrideUpdateStyle}</Label>
                <AppSelect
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
                <Label>{t.policies.overridePRStatusComment}</Label>
                <AppSelect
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
              <div className="flex flex-wrap items-center justify-between gap-3 sm:col-span-2 lg:col-span-6 pt-1">
                <label className="inline-flex items-center gap-2.5 text-sm text-[var(--app-fg-muted)] cursor-pointer">
                  <Switch checked={ovPaused} disabled={!canWritePolicies} onCheckedChange={setOvPaused} />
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
              {(overridesData?.overrides ?? []).map((ov) => {
                const [o, r] = ov.repo_full_name.split('/')
                return (
                  <div
                    key={ov.repo_full_name}
                    className="app-surface-card px-4 sm:px-5 py-3.5 sm:py-4 flex flex-wrap items-center justify-between gap-3"
                  >
                    <div className="flex min-w-0 items-center flex-wrap gap-2">
                      <span className="font-mono text-sm font-semibold text-[var(--app-fg)] break-all">
                        {ov.repo_full_name}
                      </span>
                      {ov.paused && <Badge variant="warning" dot>{t.status.paused}</Badge>}
                      {ov.enrollment_mode && (
                        <Badge variant="info">
                          {t.policies.badgeMode.replace('{value}', ov.enrollment_mode === 'auto_ready' ? t.dashboard.enrollmentAutoReady : t.dashboard.enrollmentLabel)}
                        </Badge>
                      )}
                      {ov.dry_run !== null && ov.dry_run !== undefined && (
                        <Badge variant={ov.dry_run ? 'warning' : 'success'}>
                          {t.policies.badgeDryRun.replace('{value}', ov.dry_run ? t.status.dryRun : t.status.live)}
                        </Badge>
                      )}
                      {ov.merge_method && <Badge variant="neutral">{t.policies.badgeMerge.replace('{value}', formatMergeMethodLabel(ov.merge_method))}</Badge>}
                      {ov.batch_enabled !== null && ov.batch_enabled !== undefined && (
                        <Badge variant={ov.batch_enabled ? 'primary' : 'neutral'}>
                          {t.policies.badgeBatch.replace('{value}', ov.batch_enabled ? t.policies.optionTrue : t.policies.optionFalse)}
                        </Badge>
                      )}
                      {ov.cancel_queued_pr_ci !== null && ov.cancel_queued_pr_ci !== undefined && (
                        <Badge variant="info">
                          {t.policies.badgeCancelQueued.replace('{value}', ov.cancel_queued_pr_ci ? t.policies.optionTrue : t.policies.optionFalse)}
                        </Badge>
                      )}
                      {ov.ci_timeout_min !== null && ov.ci_timeout_min !== undefined && (
                        <Badge variant="neutral">{t.policies.badgeCiTimeout.replace('{value}', String(ov.ci_timeout_min))}</Badge>
                      )}
                      {ov.update_style && (
                        <Badge variant="neutral">
                          {t.policies.badgeUpdateStyle.replace('{value}', ov.update_style === 'rebase' ? t.policies.updateStyleRebase : t.policies.updateStyleMerge)}
                        </Badge>
                      )}
                      {ov.delete_branch_after_merge && (
                        <Badge variant="neutral">
                          {t.policies.badgeDeleteBranch.replace('{value}', ov.delete_branch_after_merge === 'true' ? t.policies.deleteBranchTrue : ov.delete_branch_after_merge === 'false' ? t.policies.deleteBranchFalse : t.policies.deleteBranchRepoDefault)}
                        </Badge>
                      )}
                      {ov.batch_max_size !== null && ov.batch_max_size !== undefined && (
                        <Badge variant="neutral">{t.policies.badgeBatchMaxSize.replace('{value}', String(ov.batch_max_size))}</Badge>
                      )}
                      {ov.pr_status_comment_enabled !== null && ov.pr_status_comment_enabled !== undefined && (
                        <Badge variant={ov.pr_status_comment_enabled ? 'info' : 'neutral'}>
                          {t.policies.badgePRStatusComment.replace('{value}', ov.pr_status_comment_enabled ? t.policies.optionTrue : t.policies.optionFalse)}
                        </Badge>
                      )}
                    </div>
                    {canWritePolicies && (
                      <div className="flex flex-wrap items-center gap-1.5">
                        <Button
                          size="sm"
                          variant="outline"
                          onClick={() => populateOverrideEditor(ov)}
                        >
                          <Pencil className="h-3.5 w-3.5" />
                          <span>{t.policies.edit}</span>
                        </Button>
                        <Button
                          size="iconSm"
                          variant="danger"
                          aria-label={t.policies.delete}
                          onClick={() => setDeleteOvTarget({ owner: o, repo: r })}
                        >
                          <Trash2 className="h-3.5 w-3.5" />
                        </Button>
                      </div>
                    )}
                  </div>
                )
              })}
            </div>
          )}
        </TabsContent>
      </Tabs>

      <ConfirmDialog
        open={Boolean(deletePoolTarget)}
        onOpenChange={(open) => !open && setDeletePoolTarget(null)}
        title={t.policies.deletePoolConfirmTitle}
        description={
          deletePoolTarget
            ? `${deletePoolTarget} — ${t.policies.deletePoolConfirmDesc}`
            : t.policies.deletePoolConfirmDesc
        }
        confirmLabel={t.policies.delete}
        cancelLabel={t.status.cancel}
        danger
        loading={deletePoolMut.isPending}
        onConfirm={() => {
          if (deletePoolTarget) deletePoolMut.mutate(deletePoolTarget)
        }}
      />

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
