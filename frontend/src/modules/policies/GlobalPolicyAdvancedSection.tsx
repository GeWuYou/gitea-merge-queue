import { useRef, useState } from 'react'
import { ChevronDown, Save, Wrench } from 'lucide-react'
import type { GlobalPolicy } from '@/api/client'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { DomainCard } from '@/components/ui/card'
import { AppCollapsible } from '@/components/ui/collapsible'
import { Input, Label, Switch } from '@/components/ui/controls'
import { cn } from '@/lib/utils'
import type { getMessages } from '@/locales'
import { GlobalPolicyHygieneFields } from './GlobalPolicyHygieneFields'

interface GlobalPolicyAdvancedSectionProps {
  form: GlobalPolicy
  canWritePolicies: boolean
  isDirty: boolean
  saving: boolean
  explicitChecksText: string
  flakyJobPatternsText: string
  priorityWeightsText: string
  botAuthorsText: string
  authorPriorityWeightsText: string
  t: ReturnType<typeof getMessages>
  onChangeForm: (next: GlobalPolicy) => void
  onChangeExplicitChecks: (value: string) => void
  onChangeFlakyJobPatterns: (value: string) => void
  onChangePriorityWeights: (value: string) => void
  onChangeBotAuthors: (value: string) => void
  onChangeAuthorPriorityWeights: (value: string) => void
}

export function GlobalPolicyAdvancedSection({
  form,
  canWritePolicies,
  isDirty,
  saving,
  explicitChecksText,
  flakyJobPatternsText,
  priorityWeightsText,
  botAuthorsText,
  authorPriorityWeightsText,
  t,
  onChangeForm,
  onChangeExplicitChecks,
  onChangeFlakyJobPatterns,
  onChangePriorityWeights,
  onChangeBotAuthors,
  onChangeAuthorPriorityWeights,
}: GlobalPolicyAdvancedSectionProps) {
  const [advancedOpen, setAdvancedOpen] = useState(false)
  const advancedTriggerRef = useRef<HTMLButtonElement | null>(null)

  return (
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
          <ChevronDown
            className={cn(
              'h-3.5 w-3.5 transition-transform duration-[var(--app-motion-ui)] ease-[var(--app-motion-easing)]',
              advancedOpen && 'rotate-180',
            )}
          />
          <span>{advancedOpen ? t.policies.advancedCollapse : t.policies.advancedExpand}</span>
        </Button>
      }
    >
      <AppCollapsible
        open={advancedOpen}
        triggerRef={advancedTriggerRef}
        testId="advanced-policy-fields"
        innerClassName="space-y-4"
      >
        <div className="grid grid-cols-1 md:grid-cols-2 gap-3 min-w-0">
          <div className="flex items-start justify-between gap-3 rounded-xl border border-[var(--app-border)] bg-[var(--app-surface-muted)]/40 p-3.5 sm:p-4 min-w-0">
            <div className="min-w-0 space-y-1">
              <div className="text-sm font-medium text-[var(--app-fg)]">{t.policies.prStatusCommentEnabled}</div>
              <p className="text-xs text-[var(--app-fg-muted)] leading-relaxed">
                {t.policies.prStatusCommentEnabledHint}
              </p>
            </div>
            <Switch
              checked={Boolean(form.pr_status_comment_enabled)}
              disabled={!canWritePolicies}
              aria-label={t.policies.prStatusCommentEnabled}
              onCheckedChange={(v) => onChangeForm({ ...form, pr_status_comment_enabled: v })}
            />
          </div>
          <div className="flex items-start justify-between gap-3 rounded-xl border border-[var(--app-border)] bg-[var(--app-surface-muted)]/40 p-3.5 sm:p-4 min-w-0">
            <div className="min-w-0 space-y-1">
              <div className="text-sm font-medium text-[var(--app-fg)]">{t.policies.ciEarlyFailFast}</div>
              <p className="text-xs text-[var(--app-fg-muted)] leading-relaxed">{t.policies.ciEarlyFailFastHint}</p>
            </div>
            <Switch
              checked={Boolean(form.ci_early_fail_fast)}
              disabled={!canWritePolicies}
              aria-label={t.policies.ciEarlyFailFast}
              onCheckedChange={(v) => onChangeForm({ ...form, ci_early_fail_fast: v })}
            />
          </div>
          <div className="flex items-start justify-between gap-3 rounded-xl border border-[var(--app-border)] bg-[var(--app-surface-muted)]/40 p-3.5 sm:p-4 min-w-0 md:col-span-2">
            <div className="min-w-0 space-y-1">
              <div className="text-sm font-medium text-[var(--app-fg)]">{t.policies.runnerBackpressureEnabled}</div>
              <p className="text-xs text-[var(--app-fg-muted)] leading-relaxed">
                {t.policies.runnerBackpressureEnabledHint}
              </p>
            </div>
            <Switch
              checked={Boolean(form.runner_backpressure_enabled)}
              disabled={!canWritePolicies}
              aria-label={t.policies.runnerBackpressureEnabled}
              onCheckedChange={(v) => onChangeForm({ ...form, runner_backpressure_enabled: v })}
            />
          </div>
        </div>

        <div className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-4 gap-4 min-w-0">
          <div className="space-y-1.5">
            <Label htmlFor="policy-runner-backpressure-threshold">
              {t.policies.runnerBackpressureWaitingThreshold}
            </Label>
            <Input
              id="policy-runner-backpressure-threshold"
              type="number"
              min={1}
              max={200}
              disabled={!canWritePolicies}
              value={form.runner_backpressure_waiting_threshold ?? 4}
              onChange={(e) => onChangeForm({ ...form, runner_backpressure_waiting_threshold: Number(e.target.value) })}
            />
            <p className="text-xs text-[var(--app-fg-muted)]">{t.policies.runnerBackpressureWaitingThresholdHint}</p>
          </div>
        </div>

        <div className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-4 gap-4 min-w-0">
          <div className="space-y-1.5">
            <Label htmlFor="policy-ci-queue-wait-timeout">{t.policies.ciQueueWaitTimeoutMin}</Label>
            <Input
              id="policy-ci-queue-wait-timeout"
              type="number"
              min={0}
              max={1440}
              disabled={!canWritePolicies}
              value={form.ci_queue_wait_timeout_min ?? 0}
              onChange={(e) => onChangeForm({ ...form, ci_queue_wait_timeout_min: Number(e.target.value) })}
            />
            <p className="text-xs text-[var(--app-fg-muted)]">{t.policies.ciQueueWaitTimeoutMinHint}</p>
          </div>
          <div className="space-y-1.5">
            <Label htmlFor="policy-ci-flaky-retry-max">{t.policies.ciFlakyRetryMax}</Label>
            <Input
              id="policy-ci-flaky-retry-max"
              type="number"
              min={0}
              max={3}
              disabled={!canWritePolicies}
              value={form.ci_flaky_retry_max ?? 0}
              onChange={(e) => onChangeForm({ ...form, ci_flaky_retry_max: Number(e.target.value) })}
            />
          </div>
          <div className="space-y-1.5">
            <Label htmlFor="policy-ci-flaky-retry-max-jobs">{t.policies.ciFlakyRetryMaxFailedJobs}</Label>
            <Input
              id="policy-ci-flaky-retry-max-jobs"
              type="number"
              min={1}
              max={5}
              disabled={!canWritePolicies}
              value={form.ci_flaky_retry_max_failed_jobs ?? 2}
              onChange={(e) => onChangeForm({ ...form, ci_flaky_retry_max_failed_jobs: Number(e.target.value) })}
            />
          </div>
          <div className="space-y-1.5">
            <Label htmlFor="policy-ci-flaky-job-patterns">{t.policies.ciFlakyRetryJobPatterns}</Label>
            <Input
              id="policy-ci-flaky-job-patterns"
              disabled={!canWritePolicies}
              value={flakyJobPatternsText}
              onChange={(e) => onChangeFlakyJobPatterns(e.target.value)}
              placeholder="e2e-*, flaky/*"
            />
            <p className="text-xs text-[var(--app-fg-muted)]">{t.policies.ciFlakyRetryJobPatternsHint}</p>
          </div>
        </div>

        <div className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-4 gap-4 min-w-0">
          <div className="space-y-1.5">
            <Label htmlFor="policy-label-queue">{t.policies.labelQueue}</Label>
            <Input
              id="policy-label-queue"
              disabled={!canWritePolicies}
              value={form.labels.queue}
              onChange={(e) => onChangeForm({ ...form, labels: { ...form.labels, queue: e.target.value } })}
            />
          </div>
          <div className="space-y-1.5">
            <Label htmlFor="policy-label-failed">{t.policies.labelFailed}</Label>
            <Input
              id="policy-label-failed"
              disabled={!canWritePolicies}
              value={form.labels.failed}
              onChange={(e) => onChangeForm({ ...form, labels: { ...form.labels, failed: e.target.value } })}
            />
          </div>
          <div className="space-y-1.5">
            <Label htmlFor="policy-label-paused">{t.policies.labelPaused}</Label>
            <Input
              id="policy-label-paused"
              disabled={!canWritePolicies}
              value={form.labels.paused ?? ''}
              onChange={(e) => onChangeForm({ ...form, labels: { ...form.labels, paused: e.target.value } })}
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
              onChange={(e) => onChangeForm({ ...form, max_active_push_retries: Number(e.target.value) })}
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
              onChange={(e) => onChangeExplicitChecks(e.target.value)}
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
              onChange={(e) => onChangePriorityWeights(e.target.value)}
              placeholder={'priority/urgent=0\npriority/high=10\npriority/low=80'}
              className="flex w-full rounded-lg border border-[var(--app-border-control)] bg-[var(--app-surface)] px-3 py-2 font-mono text-xs text-[var(--app-fg)] placeholder:text-[var(--app-fg-faint)] shadow-2xs transition-colors focus-visible:outline-none focus-visible:border-[var(--app-primary)] focus-visible:ring-2 focus-visible:ring-[var(--app-ring)] disabled:opacity-50"
            />
            <p className="text-xs text-[var(--app-fg-muted)]">{t.policies.priorityWeightsHint}</p>
          </div>
        </div>

        <GlobalPolicyHygieneFields
          form={form}
          canWritePolicies={canWritePolicies}
          botAuthorsText={botAuthorsText}
          authorPriorityWeightsText={authorPriorityWeightsText}
          t={t}
          onChangeForm={onChangeForm}
          onChangeBotAuthors={onChangeBotAuthors}
          onChangeAuthorPriorityWeights={onChangeAuthorPriorityWeights}
        />
      </AppCollapsible>

      <div className="flex flex-wrap items-center justify-between gap-3 pt-5 mt-5 border-t border-[var(--app-border)]">
        <div className="flex flex-wrap items-center gap-2">
          <Badge variant="neutral" className="font-mono">
            CAS v{form.version}
          </Badge>
          {isDirty && (
            <Badge variant="warning" dot>
              {t.policies.unsavedChanges}
            </Badge>
          )}
        </div>
        {canWritePolicies && (
          <Button type="submit" disabled={saving}>
            <Save className="h-4 w-4" />
            <span>{t.policies.save}</span>
          </Button>
        )}
      </div>
    </DomainCard>
  )
}
