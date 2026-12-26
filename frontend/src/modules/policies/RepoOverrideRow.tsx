import { Pencil, Trash2 } from 'lucide-react'
import type { RepoOverride } from '@/api/client'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import type { getMessages } from '@/locales'
import { countNamingOverrides, formatMergeMethodLabel } from './policyHelpers'

export function RepoOverrideRow({
  override: ov,
  canWritePolicies,
  t,
  onEdit,
  onDelete,
}: {
  override: RepoOverride
  canWritePolicies: boolean
  t: ReturnType<typeof getMessages>
  onEdit: (ov: RepoOverride) => void
  onDelete: (target: { owner: string; repo: string }) => void
}) {
  const [owner, repo] = ov.repo_full_name.split('/')
  const renderMergeMethodLabel = (method: string) => formatMergeMethodLabel(method, t.policies)

  return (
    <div className="app-surface-card px-4 sm:px-5 py-3.5 sm:py-4 flex flex-wrap items-center justify-between gap-3">
      <div className="flex min-w-0 items-center flex-wrap gap-2">
        <span className="font-mono text-sm font-semibold text-[var(--app-fg)] break-all">{ov.repo_full_name}</span>
        {ov.paused && (
          <Badge variant="warning" dot>
            {t.status.paused}
          </Badge>
        )}
        {ov.enrollment_mode && (
          <Badge variant="info">
            {t.policies.badgeMode.replace(
              '{value}',
              ov.enrollment_mode === 'auto_ready' ? t.dashboard.enrollmentAutoReady : t.dashboard.enrollmentLabel,
            )}
          </Badge>
        )}
        {ov.dry_run !== null && ov.dry_run !== undefined && (
          <Badge variant={ov.dry_run ? 'warning' : 'success'}>
            {t.policies.badgeDryRun.replace('{value}', ov.dry_run ? t.status.dryRun : t.status.live)}
          </Badge>
        )}
        {ov.merge_method && (
          <Badge variant="neutral">
            {t.policies.badgeMerge.replace('{value}', renderMergeMethodLabel(ov.merge_method))}
          </Badge>
        )}
        {ov.batch_enabled !== null && ov.batch_enabled !== undefined && (
          <Badge variant={ov.batch_enabled ? 'primary' : 'neutral'}>
            {t.policies.badgeBatch.replace(
              '{value}',
              ov.batch_enabled ? t.policies.optionTrue : t.policies.optionFalse,
            )}
          </Badge>
        )}
        {ov.cancel_queued_pr_ci !== null && ov.cancel_queued_pr_ci !== undefined && (
          <Badge variant="info">
            {t.policies.badgeCancelQueued.replace(
              '{value}',
              ov.cancel_queued_pr_ci ? t.policies.optionTrue : t.policies.optionFalse,
            )}
          </Badge>
        )}
        {ov.preempt_on_urgent !== null && ov.preempt_on_urgent !== undefined && (
          <Badge variant={ov.preempt_on_urgent ? 'warning' : 'neutral'}>
            {t.policies.badgePreemptOnUrgent.replace(
              '{value}',
              ov.preempt_on_urgent ? t.policies.optionTrue : t.policies.optionFalse,
            )}
          </Badge>
        )}
        {ov.ci_timeout_min !== null && ov.ci_timeout_min !== undefined && (
          <Badge variant="neutral">{t.policies.badgeCiTimeout.replace('{value}', String(ov.ci_timeout_min))}</Badge>
        )}
        {ov.ci_queue_wait_timeout_min !== null && ov.ci_queue_wait_timeout_min !== undefined && (
          <Badge variant="neutral">
            {t.policies.badgeCIQueueWaitTimeoutMin.replace('{value}', String(ov.ci_queue_wait_timeout_min))}
          </Badge>
        )}
        {ov.ci_early_fail_fast !== null && ov.ci_early_fail_fast !== undefined && (
          <Badge variant={ov.ci_early_fail_fast ? 'warning' : 'neutral'}>
            {t.policies.badgeCIEarlyFailFast.replace(
              '{value}',
              ov.ci_early_fail_fast ? t.policies.optionTrue : t.policies.optionFalse,
            )}
          </Badge>
        )}
        {ov.ci_flaky_retry_max !== null && ov.ci_flaky_retry_max !== undefined && (
          <Badge variant="info">
            {t.policies.badgeCIFlakyRetryMax.replace('{value}', String(ov.ci_flaky_retry_max))}
          </Badge>
        )}
        {ov.update_style && (
          <Badge variant="neutral">
            {t.policies.badgeUpdateStyle.replace(
              '{value}',
              ov.update_style === 'rebase' ? t.policies.updateStyleRebase : t.policies.updateStyleMerge,
            )}
          </Badge>
        )}
        {ov.delete_branch_after_merge && (
          <Badge variant="neutral">
            {t.policies.badgeDeleteBranch.replace(
              '{value}',
              ov.delete_branch_after_merge === 'true'
                ? t.policies.deleteBranchTrue
                : ov.delete_branch_after_merge === 'false'
                  ? t.policies.deleteBranchFalse
                  : t.policies.deleteBranchRepoDefault,
            )}
          </Badge>
        )}
        {ov.batch_max_size !== null && ov.batch_max_size !== undefined && (
          <Badge variant="neutral">{t.policies.badgeBatchMaxSize.replace('{value}', String(ov.batch_max_size))}</Badge>
        )}
        {ov.speculative_depth !== null && ov.speculative_depth !== undefined && (
          <Badge variant="info">
            {t.policies.badgeSpeculativeDepth.replace('{value}', String(ov.speculative_depth))}
          </Badge>
        )}
        {ov.runner_backpressure_enabled !== null && ov.runner_backpressure_enabled !== undefined && (
          <Badge variant={ov.runner_backpressure_enabled ? 'warning' : 'neutral'}>
            {t.policies.badgeRunnerBackpressureEnabled.replace(
              '{value}',
              ov.runner_backpressure_enabled ? t.policies.optionTrue : t.policies.optionFalse,
            )}
          </Badge>
        )}
        {ov.runner_backpressure_waiting_threshold !== null &&
          ov.runner_backpressure_waiting_threshold !== undefined && (
            <Badge variant="neutral">
              {t.policies.badgeRunnerBackpressureThreshold.replace(
                '{value}',
                String(ov.runner_backpressure_waiting_threshold),
              )}
            </Badge>
          )}
        {ov.pr_status_comment_enabled !== null && ov.pr_status_comment_enabled !== undefined && (
          <Badge variant={ov.pr_status_comment_enabled ? 'info' : 'neutral'}>
            {t.policies.badgePRStatusComment.replace(
              '{value}',
              ov.pr_status_comment_enabled ? t.policies.optionTrue : t.policies.optionFalse,
            )}
          </Badge>
        )}
        {ov.auto_ready_skip_failed_ci !== null && ov.auto_ready_skip_failed_ci !== undefined && (
          <Badge variant={ov.auto_ready_skip_failed_ci ? 'warning' : 'neutral'}>
            {t.policies.badgeAutoReadySkipFailedCI.replace(
              '{value}',
              ov.auto_ready_skip_failed_ci ? t.policies.optionTrue : t.policies.optionFalse,
            )}
          </Badge>
        )}
        {ov.pr_commands_enabled !== null && ov.pr_commands_enabled !== undefined && (
          <Badge variant={ov.pr_commands_enabled ? 'info' : 'neutral'}>
            {t.policies.badgePRCommandsEnabled.replace(
              '{value}',
              ov.pr_commands_enabled ? t.policies.optionTrue : t.policies.optionFalse,
            )}
          </Badge>
        )}
        {(ov.bot_authors?.length ?? 0) > 0 && (
          <Badge variant="neutral">
            {t.policies.badgeBotAuthors.replace('{count}', String(ov.bot_authors?.length ?? 0))}
          </Badge>
        )}
        {ov.author_priority_weights && Object.keys(ov.author_priority_weights).length > 0 && (
          <Badge variant="neutral">
            {t.policies.badgeAuthorPriorityWeights.replace(
              '{count}',
              String(Object.keys(ov.author_priority_weights).length),
            )}
          </Badge>
        )}
        {(ov.lanes?.length ?? 0) > 0 && (
          <Badge variant="info">{t.policies.badgeLanes.replace('{count}', String(ov.lanes?.length ?? 0))}</Badge>
        )}
        {countNamingOverrides(ov.naming) > 0 && (
          <Badge variant="primary">
            {t.policies.badgeNaming.replace('{count}', String(countNamingOverrides(ov.naming)))}
          </Badge>
        )}
      </div>
      {canWritePolicies && (
        <div className="flex flex-wrap items-center gap-1.5">
          <Button size="sm" variant="outline" onClick={() => onEdit(ov)}>
            <Pencil className="h-3.5 w-3.5" />
            <span>{t.policies.edit}</span>
          </Button>
          <Button
            size="iconSm"
            variant="danger"
            className="h-9 w-9 sm:h-8 sm:w-8"
            aria-label={`${t.policies.delete} ${ov.repo_full_name}`}
            onClick={() => onDelete({ owner, repo })}
          >
            <Trash2 className="h-3.5 w-3.5" />
          </Button>
        </div>
      )}
    </div>
  )
}
