import type { getMessages, Locale } from '@/locales'
import { RUNTIME_MESSAGES_EN } from './runtime/en'
import { RUNTIME_MESSAGES_ZH_CN } from './runtime/zh-CN'

const RUNTIME_CATALOGS: Record<Locale, Readonly<Record<string, string>>> = {
  'zh-CN': RUNTIME_MESSAGES_ZH_CN,
  en: RUNTIME_MESSAGES_EN,
}

const BOOL_LABELS: Record<Locale, Record<string, string>> = {
  'zh-CN': { true: '是', false: '否' },
  en: { true: 'true', false: 'false' },
}

const ROLE_LABELS: Record<Locale, Record<string, string>> = {
  'zh-CN': { admin: '管理员', operator: '操作员', viewer: '只读访客' },
  en: { admin: 'Admin', operator: 'Operator', viewer: 'Viewer' },
}

const CI_STATUS_LABELS: Record<Locale, Record<string, string>> = {
  'zh-CN': {
    queued: '排队中',
    in_progress: '运行中',
    waiting: '等待中',
    pending: '待定',
    completed: '已完成',
    success: '成功',
    failure: '失败',
    failed: '失败',
    error: '错误',
    cancelled: '已取消',
    skipped: '已跳过',
    timed_out: '已超时',
  },
  en: {
    queued: 'queued',
    in_progress: 'in progress',
    waiting: 'waiting',
    pending: 'pending',
    completed: 'completed',
    success: 'success',
    failure: 'failure',
    failed: 'failed',
    error: 'error',
    cancelled: 'cancelled',
    skipped: 'skipped',
    timed_out: 'timed out',
  },
}

function localizeParamValue(key: string, value: string, locale: Locale): string {
  if (key === 'enabled' || key === 'dry_run' || key === 'batch' || key === 'disabled') {
    return BOOL_LABELS[locale][value] ?? value
  }
  if (key === 'role') {
    return ROLE_LABELS[locale][value] ?? value
  }
  if (key === 'status' || key === 'conclusion') {
    return CI_STATUS_LABELS[locale][value] ?? value
  }
  if (key === 'summary_key') {
    return RUNTIME_CATALOGS[locale][value] ?? value
  }
  return value
}

export function resolveLocalizedMessage(
  key: string | null | undefined,
  params: Readonly<Record<string, string>> | null | undefined,
  fallback: string,
  locale: Locale,
): string {
  if (!key) return fallback
  const template = RUNTIME_CATALOGS[locale][key]
  if (!template) return fallback

  // Support nested ci.prefixed_summary pointing at summary_key + summary_params_json if present.
  const effectiveParams: Record<string, string> = params ? { ...params } : {}
  if (key === 'ci.prefixed_summary' && effectiveParams.summary_key && !effectiveParams.summary) {
    let nestedParams: Record<string, string> | undefined
    if (effectiveParams.summary_params_json) {
      try {
        nestedParams = JSON.parse(effectiveParams.summary_params_json) as Record<string, string>
      } catch {
        nestedParams = undefined
      }
    }
    effectiveParams.summary = resolveLocalizedMessage(
      effectiveParams.summary_key,
      nestedParams,
      effectiveParams.summary_key,
      locale,
    )
  }

  return template.replace(/\{([a-zA-Z0-9_]+)\}/g, (match, paramName: string) => {
    if (Object.prototype.hasOwnProperty.call(effectiveParams, paramName)) {
      return localizeParamValue(paramName, effectiveParams[paramName], locale)
    }
    return match
  })
}

export function formatUserSource(source: string, t: ReturnType<typeof getMessages>): string {
  const map: Readonly<Record<string, string>> = t.userSources
  return map[source] ?? source
}

export function formatWebhookOutcome(outcome: string, t: ReturnType<typeof getMessages>): string {
  const map: Readonly<Record<string, string>> = t.webhookOutcomes
  return map[outcome] ?? outcome
}

export function formatBatchIncompatibility(
  code: string | null | undefined,
  fallback: string | null | undefined,
  t: ReturnType<typeof getMessages>,
): string {
  if (code) {
    const map: Readonly<Record<string, string>> = t.batchIncompatibility
    if (map[code]) return map[code]
  }
  return fallback ?? ''
}

export const RUNTIME_MESSAGE_CATALOGS = {
  'zh-CN': RUNTIME_MESSAGES_ZH_CN,
  en: RUNTIME_MESSAGES_EN,
} as const
