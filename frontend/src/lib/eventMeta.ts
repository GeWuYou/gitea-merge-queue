import type { EjectCategory } from '@/api/client'
import type { Locale } from '@/locales'

export type EventTone = 'success' | 'danger' | 'warning' | 'info' | 'neutral'

export interface EventDisplayMeta {
  label: string
  tone: EventTone
  dotClass: string
}

const DOT_BY_TONE: Record<EventTone, string> = {
  success: 'bg-[var(--app-success)]',
  danger: 'bg-[var(--app-danger)]',
  warning: 'bg-[var(--app-warning)]',
  info: 'bg-[var(--app-primary)]',
  neutral: 'bg-[var(--app-fg-faint)]',
}

const EVENT_LABELS: Record<string, { zh: string; en: string; tone: EventTone }> = {
  enqueued: { zh: '进入队列', en: 'Enqueued', tone: 'info' },
  promoted_to_head: { zh: '晋升队首', en: 'Promoted to Head', tone: 'info' },
  promoted_priority: { zh: '置顶优先', en: 'Priority Promoted', tone: 'info' },
  dependencies_satisfied: { zh: '依赖已满足', en: 'Deps Satisfied', tone: 'info' },
  behind_base: { zh: '落后主干', en: 'Behind Base', tone: 'warning' },
  up_to_date: { zh: '已对齐主干', en: 'Up to Date', tone: 'info' },
  branch_updated: { zh: '自动更新分支', en: 'Branch Updated', tone: 'info' },
  ci_passed: { zh: 'CI 检查通过', en: 'CI Passed', tone: 'success' },
  merged: { zh: '自动合入', en: 'Auto-Merged', tone: 'success' },
  merged_externally: { zh: '外部手动合入', en: 'Merged Externally', tone: 'neutral' },
  ejected: { zh: '拦截踢出', en: 'Ejected', tone: 'danger' },
  removed: { zh: '移出队列', en: 'Removed', tone: 'neutral' },
  superseded_main_ci_cancelled: { zh: '取消冗余 main CI', en: 'Cancelled Main CI', tone: 'warning' },
  base_drifted: { zh: '主干推进重同步', en: 'Base Drifted', tone: 'warning' },
  base_drifted_before_merge: { zh: '合并前主干推进', en: 'Base Drifted (Pre-Merge)', tone: 'warning' },
  head_drifted_before_merge: { zh: '合并前新提交重验', en: 'Head Drifted (Pre-Merge)', tone: 'warning' },
  merge_head_drift: { zh: '乐观锁检出新提交', en: 'Head Commit Drift', tone: 'warning' },
  author_push_reverify: { zh: '检测到新提交重验', en: 'Author Push Reverify', tone: 'warning' },
  author_push_requeued: { zh: '新提交回队尾', en: 'Requeued on Push', tone: 'warning' },
  author_push_limit_requeued: { zh: '超推送上限回队尾', en: 'Push Limit Requeued', tone: 'warning' },
  manual_retry: { zh: '手动重试入队', en: 'Manual Retry', tone: 'info' },
  conflict_auto_resolve: { zh: '尝试自动解冲突', en: 'Auto-Resolving Conflict', tone: 'warning' },
  conflict_resolved: { zh: '自动解冲突完成', en: 'Conflict Resolved', tone: 'success' },
  dry_run_skip: { zh: '演练跳过写入', en: 'Dry-Run Skip', tone: 'warning' },
  dry_run_waiting_ci: { zh: '演练观测 CI', en: 'Dry-Run Wait CI', tone: 'warning' },
  dry_run_merge_ready: { zh: '演练就绪未合入', en: 'Dry-Run Merge Ready', tone: 'warning' },
}

export const ALL_EVENT_KINDS = [
  'enqueued',
  'promoted_to_head',
  'branch_updated',
  'ci_passed',
  'merged',
  'merged_externally',
  'ejected',
  'removed',
  'superseded_main_ci_cancelled',
  'base_drifted',
  'author_push_reverify',
  'manual_retry',
  'dry_run_skip',
] as const

export function getEventMeta(kind: string, locale: Locale): EventDisplayMeta {
  const rec = EVENT_LABELS[kind]
  if (rec) {
    return {
      label: locale === 'zh-CN' ? rec.zh : rec.en,
      tone: rec.tone,
      dotClass: DOT_BY_TONE[rec.tone],
    }
  }
  let tone: EventTone = 'neutral'
  if (kind.includes('merged') || kind === 'ci_passed') tone = 'success'
  else if (kind.includes('eject') || kind.includes('fail')) tone = 'danger'
  else if (kind.includes('dry_run') || kind.includes('cancel') || kind.includes('drift')) tone = 'warning'
  else if (kind.includes('enqueued') || kind.includes('updated') || kind.includes('promoted')) tone = 'info'
  return {
    label: kind,
    tone,
    dotClass: DOT_BY_TONE[tone],
  }
}

export interface EjectCategoryMeta {
  label: string
  colorKey: 'danger' | 'warning' | 'primary' | 'info' | 'secondary' | 'fgMuted'
}

const EJECT_CATEGORY_MAP: Record<EjectCategory, { zh: string; en: string; colorKey: EjectCategoryMeta['colorKey'] }> = {
  ci_failed: { zh: 'CI 检查失败', en: 'CI Check Failed', colorKey: 'danger' },
  conflict: { zh: '代码合并冲突', en: 'Merge Conflict', colorKey: 'warning' },
  ci_timeout: { zh: 'CI 看门狗超时', en: 'CI Watchdog Timeout', colorKey: 'secondary' },
  ci_missing: { zh: 'CI 未触发', en: 'CI Never Appeared', colorKey: 'info' },
  active_push: { zh: '活跃期推送踢出', en: 'Pushed While Active', colorKey: 'primary' },
  manual: { zh: '人工手动踢出', en: 'Manually Ejected', colorKey: 'fgMuted' },
  update_failed: { zh: '更新分支失败', en: 'Branch Update Failed', colorKey: 'warning' },
  merge_rejected: { zh: 'Gitea 拒绝合并', en: 'Merge Rejected', colorKey: 'danger' },
  other: { zh: '其他原因', en: 'Other', colorKey: 'fgMuted' },
}

export function getEjectCategoryMeta(category: EjectCategory | undefined, locale: Locale): EjectCategoryMeta {
  const rec = category ? EJECT_CATEGORY_MAP[category] : EJECT_CATEGORY_MAP.other
  const safe = rec ?? EJECT_CATEGORY_MAP.other
  return {
    label: locale === 'zh-CN' ? safe.zh : safe.en,
    colorKey: safe.colorKey,
  }
}
