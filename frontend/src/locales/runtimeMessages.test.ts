import { describe, expect, it } from 'vitest'
import { ApiError, resolveApiErrorMessage } from '@/api/clientError'
import { getMessages } from '@/locales'
import { getNamingErrorCopy, getNamingPresetCopy, getRefPrefixDesc } from '@/locales/namingPresentation'
import {
  formatBatchIncompatibility,
  formatUserSource,
  formatWebhookOutcome,
  resolveLocalizedMessage,
} from '@/locales/runtimeMessages'

describe('runtimeMessages & namingPresentation', () => {
  it('resolves localized runtime messages with enum parameter localization', () => {
    expect(
      resolveLocalizedMessage(
        'audit_summary.global_policy_updated',
        { version: '3', enabled: 'true', dry_run: 'false', batch: 'true' },
        'Updated global policy to v3',
        'zh-CN',
      ),
    ).toBe('更新全局策略至 v3（启用=是，演练=否，批次=是）')

    expect(
      resolveLocalizedMessage(
        'ci.actions_run_concluded',
        { run: '12', path: 'ci.yml', conclusion: 'failure' },
        'Actions run #12 failed',
        'zh-CN',
      ),
    ).toBe('Actions 运行 #12（ci.yml）以 失败 结束')

    expect(
      resolveLocalizedMessage(
        'ci.train_waiting_predecessor',
        { position: '2' },
        '[Train #2] CI passed; waiting for predecessor',
        'zh-CN',
      ),
    ).toBe('[列车 #2] CI 已通过，等待前序候选合并')
  })

  it('supports nested ci.prefixed_summary and falls back cleanly for legacy rows', () => {
    expect(
      resolveLocalizedMessage(
        'ci.prefixed_summary',
        {
          ref: 'B-11',
          summary_key: 'ci.waiting_required_checks',
          summary_params_json: JSON.stringify({ checks: 'build, test' }),
        },
        '[B-11] Waiting for required check(s): build, test',
        'zh-CN',
      ),
    ).toBe('[B-11] 等待必需检查：build, test')

    expect(resolveLocalizedMessage(undefined, undefined, 'Legacy row text', 'zh-CN')).toBe('Legacy row text')
    expect(resolveLocalizedMessage('unknown.key', {}, 'Fallback text', 'zh-CN')).toBe('Fallback text')
  })

  it('formats user sources, webhook outcomes, batch incompatibilities, and apiErrors', () => {
    const zh = getMessages('zh-CN')
    expect(formatUserSource('gitea_oauth', zh)).toBe('Gitea OAuth')
    expect(formatUserSource('break_glass', zh)).toBe('应急管理员令牌')
    expect(formatWebhookOutcome('accepted', zh)).toBe('已接受')
    expect(formatWebhookOutcome('invalid_signature', zh)).toBe('签名无效')
    expect(formatBatchIncompatibility('repo.batch.approvals_required', 'fallback', zh)).toContain('人工审批')
    expect(resolveApiErrorMessage(new ApiError(409, 'update_in_progress', 'busy'), zh.apiErrors)).toContain(
      '更新正在进行中',
    )
    expect(resolveApiErrorMessage(new ApiError(400, 'invalid_naming', 'bad naming'), zh.apiErrors)).toContain(
      '命名模板配置无效',
    )
  })

  it('localizes naming presets, ref prefixes, and validation errors', () => {
    expect(getNamingPresetCopy('mergerail_default', 'zh-CN').label).toBe('MergeRail 默认')
    expect(getRefPrefixDesc('B', 'zh-CN')).toContain('验证候选')
    const errCopy = getNamingErrorCopy(
      { code: 'naming.hash_before_internal_ref', slot: 'candidate_pr_title', offset: 0, message: 'raw', hint: 'raw' },
      'zh-CN',
    )
    expect(errCopy.message).toContain('禁止在 {ref} 前添加 #')
  })
})
