import type { EjectCategory } from '@/api/client'
import { getMessages, type Locale } from '@/locales'

type EventTone = 'success' | 'danger' | 'warning' | 'info' | 'neutral'

export interface EventDisplayMeta {
  label: string
  tone: EventTone
  dotClass: string
}

const DOT_BY_TONE: Record<EventTone, string> = {
  success: 'bg-[var(--app-success)]',
  danger: 'bg-[var(--app-danger)]',
  warning: 'bg-[var(--app-warning)]',
  info: 'bg-[var(--app-info)]',
  neutral: 'bg-[var(--app-fg-faint)]',
}

const QUEUE_EVENT_TONES = {
  enqueued: 'info',
  promoted_to_head: 'info',
  promoted_priority: 'info',
  manual_retry: 'info',
  dependencies_satisfied: 'info',
  dependencies_changed: 'warning',
  base_retargeted: 'warning',
  behind_base: 'warning',
  up_to_date: 'info',
  up_to_date_ci_retriggered: 'info',
  branch_updated: 'info',
  conflict_auto_resolve: 'warning',
  conflict_resolved: 'success',
  ci_passed: 'success',
  ci_flaky_retried: 'warning',
  ci_early_fail_fast: 'danger',
  merged: 'success',
  merge_reconciled: 'success',
  merged_externally: 'neutral',
  ejected: 'danger',
  removed: 'neutral',
  base_drifted: 'warning',
  base_drifted_before_merge: 'warning',
  head_drifted_before_merge: 'warning',
  merge_head_drift: 'warning',
  author_push_reverify: 'warning',
  author_push_requeued: 'warning',
  author_push_limit_requeued: 'warning',
  verified_candidate_drifted: 'warning',
  verified_candidate_requires_build: 'warning',
  verified_checks_changed: 'warning',
  superseded_main_ci_cancelled: 'warning',
  queued_pr_ci_cancelled: 'warning',
  queued_pr_ci_retriggered: 'info',
  candidate_ci_cancelled: 'warning',
  batch_created: 'info',
  batch_ci_passed: 'success',
  batch_member_changed: 'warning',
  batch_member_deferred: 'warning',
  batch_merged: 'success',
  batch_conflict_ejected: 'danger',
  batch_fallback: 'warning',
  batch_aborted: 'warning',
  batch_preempted: 'warning',
  train_promoted: 'info',
  train_cascade_aborted: 'warning',
  dry_run_check: 'info',
  dry_run_merge_ready: 'warning',
  dry_run_requeued: 'warning',
  pr_command: 'info',
} as const satisfies Record<string, EventTone>

export type QueueEventKind = keyof typeof QUEUE_EVENT_TONES

export const ALL_EVENT_KINDS = Object.keys(QUEUE_EVENT_TONES) as readonly QueueEventKind[]

export function getEventMeta(kind: string, locale: Locale): EventDisplayMeta {
  const kinds = getMessages(locale).events.kinds as Record<string, string>
  const tone = (QUEUE_EVENT_TONES as Record<string, EventTone | undefined>)[kind]
  if (tone) {
    return {
      label: kinds[kind] ?? kind,
      tone,
      dotClass: DOT_BY_TONE[tone],
    }
  }
  let fallbackTone: EventTone = 'neutral'
  if (kind.includes('merged') || kind === 'ci_passed') fallbackTone = 'success'
  else if (kind.includes('eject') || kind.includes('fail')) fallbackTone = 'danger'
  else if (kind.includes('dry_run') || kind.includes('cancel') || kind.includes('drift')) fallbackTone = 'warning'
  else if (kind.includes('enqueued') || kind.includes('updated') || kind.includes('promoted')) fallbackTone = 'info'
  return {
    label: kinds[kind] ?? kind,
    tone: fallbackTone,
    dotClass: DOT_BY_TONE[fallbackTone],
  }
}

type ChartColorKey =
  | 'chartEjected'
  | 'chartSavedCI'
  | 'chartTimeout'
  | 'chartMissing'
  | 'chartPush'
  | 'chartUpdates'
  | 'chartRejected'
  | 'chartNeutral'

export interface EjectCategoryMeta {
  label: string
  colorKey: ChartColorKey
}

const EJECT_CATEGORY_MAP: Record<EjectCategory, { zh: string; en: string; colorKey: ChartColorKey }> = {
  ci_failed: { zh: 'CI 检查失败', en: 'CI Check Failed', colorKey: 'chartEjected' },
  conflict: { zh: '代码合并冲突', en: 'Merge Conflict', colorKey: 'chartSavedCI' },
  ci_timeout: { zh: 'CI 看门狗超时', en: 'CI Watchdog Timeout', colorKey: 'chartTimeout' },
  ci_missing: { zh: 'CI 未触发', en: 'CI Never Appeared', colorKey: 'chartMissing' },
  active_push: { zh: '活跃期推送踢出', en: 'Pushed While Active', colorKey: 'chartPush' },
  manual: { zh: '人工手动踢出', en: 'Manually Ejected', colorKey: 'chartNeutral' },
  update_failed: { zh: '更新分支失败', en: 'Branch Update Failed', colorKey: 'chartUpdates' },
  merge_rejected: { zh: 'Forge 拒绝合并', en: 'Merge Rejected', colorKey: 'chartRejected' },
  other: { zh: '其他原因', en: 'Other', colorKey: 'chartNeutral' },
}

export function getEjectCategoryMeta(category: EjectCategory | undefined, locale: Locale): EjectCategoryMeta {
  const rec = category ? EJECT_CATEGORY_MAP[category] : EJECT_CATEGORY_MAP.other
  const safe = rec ?? EJECT_CATEGORY_MAP.other
  return {
    label: locale === 'zh-CN' ? safe.zh : safe.en,
    colorKey: safe.colorKey,
  }
}
