import type { EjectCategory } from '@/api/client'
import type { Locale } from '@/locales'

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
  queued_pr_ci_cancelled: { zh: '取消排队抢跑 CI', en: 'Cancelled Queued PR CI', tone: 'warning' },
  batch_created: { zh: '创建打包批次', en: 'Batch Created', tone: 'info' },
  batch_conflict_ejected: { zh: '批次冲突单踢', en: 'Batch Conflict Ejected', tone: 'danger' },
  batch_ci_passed: { zh: '批次 CI 通过', en: 'Batch CI Passed', tone: 'success' },
  batch_merged: { zh: '批次整体合入', en: 'Batch Merged', tone: 'success' },
  batch_fallback: { zh: '批次失败回退', en: 'Batch Fallback', tone: 'warning' },
  batch_aborted: { zh: '批次中止重排', en: 'Batch Aborted', tone: 'warning' },
  batch_prerequisites_enabled: { zh: '开启 Batch 前置', en: 'Batch Prereqs Enabled', tone: 'info' },
  auth_login: { zh: '用户登录', en: 'User Sign-In', tone: 'info' },
  auth_token_reuse_detected: { zh: '令牌重放吊销', en: 'Token Replay Revoked', tone: 'danger' },
  role_updated: { zh: '角色权限变更', en: 'Role Updated', tone: 'warning' },
  policy_updated: { zh: '策略热更新', en: 'Policy Updated', tone: 'info' },
  system_settings_updated: { zh: '系统设置更新', en: 'System Settings Updated', tone: 'info' },
  system_backup_created: { zh: '创建数据库备份', en: 'SQLite Backup Created', tone: 'success' },
  repo_paused: { zh: '暂停单仓队列', en: 'Repo Paused', tone: 'warning' },
  repo_resumed: { zh: '恢复单仓队列', en: 'Repo Resumed', tone: 'success' },
  api_token_created: { zh: '创建 API Token', en: 'API Token Created', tone: 'info' },
  api_token_revoked: { zh: '吊销 API Token', en: 'API Token Revoked', tone: 'warning' },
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
  'queued_pr_ci_cancelled',
  'batch_created',
  'batch_conflict_ejected',
  'batch_merged',
  'batch_fallback',
  'batch_aborted',
  'auth_login',
  'auth_token_reuse_detected',
  'role_updated',
  'policy_updated',
  'system_settings_updated',
  'system_backup_created',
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
