import { useEffect, useMemo, useState } from 'react'
import { useMutation, useQuery } from '@tanstack/react-query'
import { AlertTriangle, CheckCircle2, Layers, Play, ShieldAlert, Snowflake } from 'lucide-react'
import { api, type PolicyFieldProvenance, type PolicySimulationPR, type PolicySimulationResponse } from '@/api/client'
import { resolveApiErrorMessage } from '@/api/clientError'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  AppScrollArea,
  AppSelect,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  EmptyState,
  Input,
  Label,
} from '@/components/ui/controls'
import { getMessages } from '@/locales'
import { useUIStore } from '@/stores/uiStore'

interface PolicySimulatorDialogProps {
  open: boolean
  onOpenChange: (open: boolean) => void
}

function sourceBadgeVariant(source: PolicyFieldProvenance['source']): 'neutral' | 'info' | 'primary' | 'warning' {
  switch (source) {
    case 'repo_override':
      return 'primary'
    case 'repo_file':
      return 'info'
    case 'draft':
      return 'warning'
    default:
      return 'neutral'
  }
}

function formatProvenanceValue(value: unknown): string {
  if (value === null || value === undefined) return '—'
  if (typeof value === 'boolean' || typeof value === 'number' || typeof value === 'string') return String(value)
  try {
    return JSON.stringify(value)
  } catch {
    return String(value)
  }
}

export function PolicySimulatorDialog({ open, onOpenChange }: PolicySimulatorDialogProps) {
  const { locale, showToast } = useUIStore()
  const t = getMessages(locale)

  const [selectedRepo, setSelectedRepo] = useState('')
  const [baseBranch, setBaseBranch] = useState('')
  const [result, setResult] = useState<PolicySimulationResponse | null>(null)

  const { data: reposData } = useQuery({
    queryKey: ['policy-simulator-repos'],
    queryFn: api.listRepos,
    enabled: open,
    staleTime: 30_000,
  })

  const repoOptions = useMemo(() => {
    const names = (reposData?.repos ?? []).map((r) => r.full_name).sort()
    return names.map((name) => ({ value: name, label: name }))
  }, [reposData?.repos])

  useEffect(() => {
    if (open && !selectedRepo && repoOptions.length > 0) {
      setSelectedRepo(repoOptions[0].value)
    }
  }, [open, selectedRepo, repoOptions])

  const simulateMut = useMutation({
    mutationFn: () =>
      api.simulatePolicy({
        repo: selectedRepo.trim(),
        base_branch: baseBranch.trim() || undefined,
      }),
    onSuccess: setResult,
    onError: (err: Error) => showToast('error', resolveApiErrorMessage(err, t.apiErrors)),
  })

  function handleRun(e: React.FormEvent) {
    e.preventDefault()
    if (!selectedRepo.trim()) return
    simulateMut.mutate()
  }

  function renderPRItem(pr: PolicySimulationPR) {
    return (
      <li
        key={pr.pr_number}
        className="rounded-lg border border-[var(--app-border)] bg-[var(--app-surface-muted)]/35 px-3 py-2 space-y-1 text-xs"
      >
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex flex-wrap items-center gap-1.5 min-w-0">
            <span className="font-mono font-semibold text-[var(--app-fg)]">#{pr.pr_number}</span>
            <span className="text-[var(--app-fg)] truncate max-w-[260px]">{pr.title}</span>
          </div>
          <div className="flex flex-wrap items-center gap-1 shrink-0">
            {pr.urgent && <Badge variant="warning">{t.policies.simulateUrgentBadge}</Badge>}
            {pr.cycle_detected && <Badge variant="danger">{t.policies.simulateCycleBadge}</Badge>}
            {pr.priority_label && (
              <Badge variant="info" className="font-mono">
                {pr.priority_label}
              </Badge>
            )}
            <Badge variant="neutral" className="font-mono tabular-nums">
              {pr.priority_weight}
            </Badge>
          </div>
        </div>
        <div className="flex flex-wrap items-center gap-2 text-[11px] text-[var(--app-fg-muted)]">
          <span className="font-mono">{pr.author}</span>
          <span>→</span>
          <span className="font-mono">{pr.base_branch}</span>
          {pr.depends_on && pr.depends_on.length > 0 && (
            <span className="font-mono">
              {t.policies.simulateDependsOn}: {pr.depends_on.map((n) => `#${n}`).join(', ')}
            </span>
          )}
        </div>
        {pr.reason && <p className="text-[11px] text-[var(--app-danger)] m-0 break-words">{pr.reason}</p>}
      </li>
    )
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent
        scrollable={false}
        className="sm:w-[min(96vw,52rem)] p-4 sm:p-6 gap-4"
        data-testid="policy-simulator-dialog"
      >
        <DialogHeader>
          <DialogTitle>{t.policies.simulateTitle}</DialogTitle>
          <DialogDescription>{t.policies.simulateDesc}</DialogDescription>
        </DialogHeader>

        <form onSubmit={handleRun} className="grid grid-cols-1 sm:grid-cols-[1fr_12rem_auto] gap-3 items-end shrink-0">
          <div className="space-y-1.5 min-w-0">
            <Label htmlFor="sim-repo-input">{t.policies.simulateRepoLabel}</Label>
            {repoOptions.length > 0 ? (
              <AppSelect
                layout="field"
                value={selectedRepo}
                ariaLabel={t.policies.simulateRepoLabel}
                onValueChange={setSelectedRepo}
                options={repoOptions}
              />
            ) : (
              <Input
                id="sim-repo-input"
                value={selectedRepo}
                onChange={(e) => setSelectedRepo(e.target.value)}
                placeholder={t.policies.simulateRepoPlaceholder}
                required
              />
            )}
          </div>
          <div className="space-y-1.5">
            <Label htmlFor="sim-base-branch">{t.policies.simulateBaseBranchLabel}</Label>
            <Input
              id="sim-base-branch"
              value={baseBranch}
              onChange={(e) => setBaseBranch(e.target.value)}
              placeholder={t.policies.simulateBaseBranchPlaceholder}
            />
          </div>
          <Button type="submit" disabled={simulateMut.isPending || !selectedRepo.trim()}>
            <Play className="h-4 w-4" />
            <span>{simulateMut.isPending ? t.policies.simulateRunning : t.policies.simulateRun}</span>
          </Button>
        </form>

        <AppScrollArea className="flex-1 min-h-0" viewportClassName="max-h-[55vh] pr-1">
          {!result ? (
            <EmptyState icon={Layers} title={t.policies.simulateEmpty} />
          ) : (
            <div data-testid="policy-simulation-result" className="space-y-4">
              {/* Freeze Status & Summary */}
              <div className="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-[var(--app-border)] bg-[var(--app-surface-muted)]/40 px-3.5 py-2.5 text-xs">
                <div className="flex flex-wrap items-center gap-2">
                  <Badge variant={result.freeze_active ? 'warning' : 'success'}>
                    <Snowflake className="h-3 w-3" />
                    <span>
                      {result.freeze_active
                        ? `${t.policies.simulateFreezeActive}${result.freeze_window_name ? ` (${result.freeze_window_name})` : ''}`
                        : t.policies.simulateFreezeClear}
                    </span>
                  </Badge>
                  <span className="font-mono text-[var(--app-fg-muted)]">
                    {result.repo_full_name} ({result.base_branch})
                  </span>
                </div>
                <div className="flex flex-wrap items-center gap-1.5">
                  <Badge variant="neutral">
                    {t.policies.simulateSummaryEvaluated.replace('{count}', String(result.open_prs_evaluated))}
                  </Badge>
                  <Badge variant="success">
                    {t.policies.simulateSummaryEligible.replace('{count}', String(result.eligible_prs.length))}
                  </Badge>
                  <Badge variant={result.rejected_prs.length > 0 ? 'danger' : 'neutral'}>
                    {t.policies.simulateSummaryRejected.replace('{count}', String(result.rejected_prs.length))}
                  </Badge>
                  <Badge variant="primary">
                    {t.policies.simulateSummaryBatches.replace('{count}', String(result.batch_preview.length))}
                  </Badge>
                </div>
              </div>

              {/* Candidate Batch Preview */}
              <section className="space-y-2">
                <h3 className="text-xs font-semibold uppercase tracking-wide text-[var(--app-fg-muted)] flex items-center gap-1.5">
                  <Layers className="h-3.5 w-3.5" />
                  <span>{t.policies.simulateBatchesTitle}</span>
                </h3>
                {result.batch_preview.length === 0 ? (
                  <p className="text-xs text-[var(--app-fg-muted)] m-0">{t.policies.simulateNoBatches}</p>
                ) : (
                  <div className="flex flex-wrap gap-2">
                    {result.batch_preview.map((batch, idx) => (
                      <div
                        key={`${batch.base_branch}-${idx}`}
                        className="rounded-lg border border-[var(--app-border)] bg-[var(--app-surface)] px-3 py-2 flex flex-wrap items-center gap-1.5 text-xs"
                      >
                        <Badge variant="primary" className="font-mono">
                          {batch.candidate_kind}
                        </Badge>
                        <span className="font-mono text-[var(--app-fg-muted)]">{batch.base_branch}</span>
                        {batch.member_prs.map((pr) => (
                          <Badge key={pr} variant="neutral" className="font-mono">
                            #{pr}
                          </Badge>
                        ))}
                      </div>
                    ))}
                  </div>
                )}
              </section>

              {/* Eligible & Rejected PRs */}
              <div className="grid grid-cols-1 md:grid-cols-2 gap-4">
                <section className="space-y-2 min-w-0">
                  <h3 className="text-xs font-semibold uppercase tracking-wide text-[var(--app-success)] flex items-center gap-1.5">
                    <CheckCircle2 className="h-3.5 w-3.5" />
                    <span>{t.policies.simulateEligibleTitle}</span>
                  </h3>
                  {result.eligible_prs.length === 0 ? (
                    <p className="text-xs text-[var(--app-fg-muted)] m-0">{t.policies.simulateNoEligible}</p>
                  ) : (
                    <ul className="space-y-2">{result.eligible_prs.map(renderPRItem)}</ul>
                  )}
                </section>

                <section className="space-y-2 min-w-0">
                  <h3 className="text-xs font-semibold uppercase tracking-wide text-[var(--app-danger)] flex items-center gap-1.5">
                    <ShieldAlert className="h-3.5 w-3.5" />
                    <span>{t.policies.simulateRejectedTitle}</span>
                  </h3>
                  {result.rejected_prs.length === 0 ? (
                    <p className="text-xs text-[var(--app-fg-muted)] m-0">{t.policies.simulateNoRejected}</p>
                  ) : (
                    <ul className="space-y-2">{result.rejected_prs.map(renderPRItem)}</ul>
                  )}
                </section>
              </div>

              {/* 4-Layer Field Provenance */}
              <section className="space-y-2">
                <h3 className="text-xs font-semibold uppercase tracking-wide text-[var(--app-fg-muted)] flex items-center gap-1.5">
                  <AlertTriangle className="h-3.5 w-3.5" />
                  <span>{t.policies.simulateProvenanceTitle}</span>
                </h3>
                <div className="grid grid-cols-1 sm:grid-cols-2 gap-2">
                  {result.provenance.map((p) => (
                    <div
                      key={p.field}
                      className="rounded-lg border border-[var(--app-border)] bg-[var(--app-surface-muted)]/30 px-2.5 py-1.5 flex items-center justify-between gap-2 text-xs min-w-0"
                    >
                      <span className="font-mono text-[var(--app-fg-muted)] truncate">{p.field}</span>
                      <div className="flex items-center gap-1.5 shrink-0">
                        <span className="font-mono font-medium text-[var(--app-fg)] truncate max-w-[120px]">
                          {formatProvenanceValue(p.value)}
                        </span>
                        <Badge variant={sourceBadgeVariant(p.source)} className="text-[10px] px-1.5 py-0">
                          {t.policies.simulateSources[p.source]}
                        </Badge>
                      </div>
                    </div>
                  ))}
                </div>
              </section>
            </div>
          )}
        </AppScrollArea>

        <DialogFooter className="mt-0 shrink-0">
          <Button type="button" variant="outline" onClick={() => onOpenChange(false)}>
            {t.status.close}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
