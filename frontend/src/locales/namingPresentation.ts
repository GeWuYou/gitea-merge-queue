import type { NamingPreviewResponse, NamingSlot } from '@/api/naming'
import type { Locale } from '@/locales'

type NamingError = NamingPreviewResponse['errors'][number]

export interface NamingPresetCopy {
  readonly label: string
  readonly summary: string
  readonly highlight: string
}

export interface NamingSlotCopy {
  readonly label: string
  readonly description: string
}

export interface NamingErrorCopy {
  readonly message: string
  readonly hint: string
}

const NAMING_PRESET_COPY: Record<Locale, Record<string, NamingPresetCopy>> = {
  'zh-CN': {
    mergerail_default: {
      label: 'MergeRail 默认',
      summary: '清晰标注 MergeRail 前缀、候选类型、安全编号 B-N、成员 PR 与 Git trailers。',
      highlight: '含 kind / B-N / Git trailer',
    },
    conventional: {
      label: 'Conventional Commits 规范',
      summary: '使用符合约定式提交（Conventional Commits）规范的标题，适合启用了提交检查的仓库。',
      highlight: '兼容提交标题 lint 检查',
    },
    passthrough: {
      label: '单 PR 标题透传',
      summary: '在候选 PR 标题中直接透传经过脱敏处理的首个成员 PR 标题。',
      highlight: '直接展示首个成员标题',
    },
    minimal_clean: {
      label: '极简（无 Trailer）',
      summary: '紧凑的 ASCII 候选 PR 标题与简洁提交主题，不附加任何 Git trailer。',
      highlight: '无 Git trailer，纯 ASCII',
    },
  },
  en: {
    mergerail_default: {
      label: 'MergeRail Default',
      summary:
        'Clear MergeRail prefix with kind, safe B-N reference, member PRs, native merge subjects, and Git trailers.',
      highlight: 'Includes kind, B-N, and Git trailers',
    },
    conventional: {
      label: 'Conventional Commits',
      summary: 'Conventional Commit titles for repositories enforcing PR title or commit subject linting.',
      highlight: 'Compatible with commit-lint checks',
    },
    passthrough: {
      label: 'Single-PR Passthrough',
      summary: 'Surfaces the sanitized first member PR title directly in candidate PR titles.',
      highlight: 'Surfaces first member PR title',
    },
    minimal_clean: {
      label: 'Minimal (No Trailers)',
      summary: 'Compact ASCII candidate PR titles and clean commit subjects with no trailers appended.',
      highlight: 'Compact ASCII, no trailers',
    },
  },
}

const NAMING_SLOT_COPY: Record<Locale, Record<NamingSlot, NamingSlotCopy>> = {
  'zh-CN': {
    candidate_pr_title: {
      label: '候选 PR 标题',
      description: 'MergeRail 为批次、列车或单 PR 候选创建的临时验证 PR 标题。',
    },
    merge_commit_title: {
      label: '合并提交标题',
      description: '批次/单 PR/列车或串行 merge / rebase-merge 模式创建的合并提交首行主题。',
    },
    merge_commit_body: {
      label: '合并提交正文',
      description: '合并提交空行后附加的可选正文。留空可省略默认 Git trailers。',
    },
    squash_commit_title: {
      label: '压缩提交标题',
      description: '批次 squash 或串行 squash 模式创建的压缩提交首行主题。',
    },
    squash_commit_body: {
      label: '压缩提交正文',
      description: '压缩提交空行后附加的可选正文。留空可省略默认 Git trailers。',
    },
  },
  en: {
    candidate_pr_title: {
      label: 'Candidate PR Title',
      description: 'Title of ephemeral verification PRs created by MergeRail for batch, train, or single candidates.',
    },
    merge_commit_title: {
      label: 'Merge Commit Title',
      description:
        'First line (subject) of merge commits created in batch/single/train or serial merge/rebase-merge mode.',
    },
    merge_commit_body: {
      label: 'Merge Commit Body',
      description: 'Optional commit body appended after a blank line on merge commits. Set empty to omit trailers.',
    },
    squash_commit_title: {
      label: 'Squash Commit Title',
      description: 'First line (subject) of squash commits created in batch squash or serial squash mode.',
    },
    squash_commit_body: {
      label: 'Squash Commit Body',
      description: 'Optional commit body appended after a blank line on squash commits. Set empty to omit trailers.',
    },
  },
}

const NAMING_VARIABLE_DESC: Record<Locale, Record<string, string>> = {
  'zh-CN': {
    ref: 'MergeRail 内部引用编号（候选为 B-<id>，串行尝试为 A-<id>），绝不使用 #N。',
    kind: '当前候选类型（batch、train 或 single）。',
    members: '真实成员 PR 编号列表（超过 5 项折叠为 … +N）。',
    count: '当前候选包含的成员 PR 数量。',
    base: '目标基准分支名称。',
    pr: '格式化为 #N 的真实成员 PR 编号。',
    title: '原样保留的成员 PR 标题，用于提交信息并保持作者 issue 关键词完整。',
    head: '成员 PR 的源分支名称。',
    first_title: '经 PR 标题安全脱敏的首个成员标题（单行，#N 转为 ＃N，最长 72 字符）。',
    trailers: '标识 MergeRail 候选（MergeRail-Candidate: B-N）或串行尝试（MergeRail-Attempt: A-N）的标准 Git trailer。',
  },
  en: {
    ref: 'Internal MergeRail reference (B-<id> for candidates, A-<id> for serial attempts); never uses #N.',
    kind: 'Active candidate kind (batch, train, or single).',
    members: 'Real member PR numbers (folds beyond 5 items as "… +N").',
    count: 'Number of included member PRs in the candidate.',
    base: 'Target base branch name.',
    pr: 'Real member PR number formatted as #N.',
    title: 'Original member PR title preserved verbatim so author issue keywords remain intact.',
    head: 'Member PR head branch name.',
    first_title: 'First member PR title sanitized for PR titles (single line, #N neutralized, max 72 chars).',
    trailers: 'Standard Git trailer identifying the candidate (B-N) or serial attempt (A-N).',
  },
}

const NAMING_ERROR_COPY: Record<Locale, Record<string, NamingErrorCopy>> = {
  'zh-CN': {
    'naming.empty': { message: '此模板槽位不能为空。', hint: '请填写包含必需变量的模板文本。' },
    'naming.hash_before_internal_ref': {
      message: '禁止在 {ref} 前添加 #。',
      hint: '请直接使用 {ref}（已自带安全前缀 B-/A-），避免误引用无关 issue。',
    },
    'naming.malformed_placeholder': {
      message: '占位符语法不正确。',
      hint: '请检查大括号是否成对闭合且仅包含字母、数字和下划线。',
    },
    'naming.missing_required_variable': {
      message: '缺少必需的模板变量。',
      hint: '请在模板中保留此槽位要求的全部必需变量。',
    },
    'naming.newline_in_title': {
      message: '标题模板不允许包含换行符。',
      hint: '请将标题模板保持为单行文本。',
    },
    'naming.too_long': {
      message: '模板内容超出最大长度限制。',
      hint: '请精简模板文本以符合该槽位的长度上限。',
    },
    'naming.unknown_slot': {
      message: '未知的命名模板槽位。',
      hint: '请仅配置系统支持的标准槽位。',
    },
    'naming.unknown_variable': {
      message: '使用了未知的模板变量。',
      hint: '请从下方变量芯片中选择受支持的变量。',
    },
    'naming.variable_not_allowed_in_slot': {
      message: '当前槽位不允许使用该变量。',
      hint: '请改用下方为本槽位列出的允许变量。',
    },
  },
  en: {
    'naming.empty': {
      message: 'Template cannot be empty for this slot.',
      hint: 'Provide a template with required variables.',
    },
    'naming.hash_before_internal_ref': {
      message: 'Forbidden "#" before {ref}.',
      hint: 'Use {ref} directly without # so Forge never links unrelated issues.',
    },
    'naming.malformed_placeholder': {
      message: 'Malformed placeholder syntax.',
      hint: 'Ensure braces are balanced and contain only letters, digits, or underscores.',
    },
    'naming.missing_required_variable': {
      message: 'Missing required variable in template.',
      hint: 'Include all required variables for this slot.',
    },
    'naming.newline_in_title': {
      message: 'Title templates cannot contain newlines.',
      hint: 'Keep title templates on a single line.',
    },
    'naming.too_long': {
      message: 'Template exceeds maximum allowed length.',
      hint: 'Shorten the template to fit the slot limit.',
    },
    'naming.unknown_slot': {
      message: 'Unknown naming template slot.',
      hint: 'Only configure supported naming slots.',
    },
    'naming.unknown_variable': {
      message: 'Unknown template variable.',
      hint: 'Choose one of the allowlisted variables shown below.',
    },
    'naming.variable_not_allowed_in_slot': {
      message: 'Variable is not allowed in this slot.',
      hint: 'Use one of the allowed variables listed for this slot.',
    },
  },
}

const REF_PREFIX_DESC: Record<Locale, Record<string, string>> = {
  'zh-CN': {
    A: 'PR 入队合并尝试引用（用于 CLI 诊断与串行合并 trailer）。',
    B: '验证候选引用（批次、推测列车槽位或单 PR 候选）。',
    E: '预留：不可变队列状态迁移事件引用。',
    P: '预留：Runner 算力池引用。',
    Q: '预留：队列条目直接引用。',
    R: '预留：自动化回滚操作引用。',
    S: '预留：策略版本快照引用。',
  },
  en: {
    A: 'Queue merge attempt for a PR entry (used in CLI diagnostics and serial merge trailers).',
    B: 'Verification candidate (batch, speculative train slot, or single-PR candidate).',
    E: 'Reserved for immutable queue state transition event references.',
    P: 'Reserved for runner pool references.',
    Q: 'Reserved for direct queue item references.',
    R: 'Reserved for automated rollback operations.',
    S: 'Reserved for policy version snapshot references.',
  },
}

const REGISTRY_STATUS_LABEL: Record<Locale, Record<string, string>> = {
  'zh-CN': { active: '启用中', reserved: '预留' },
  en: { active: 'Active', reserved: 'Reserved' },
}

const CANDIDATE_KIND_LABEL: Record<Locale, Record<string, string>> = {
  'zh-CN': {
    batch: '批次（batch）',
    bisect: '二分隔离（bisect）',
    priority: '高优插队（priority）',
    rollback: '回滚（rollback）',
    single: '单 PR（single）',
    train: '列车（train）',
  },
  en: {
    batch: 'batch',
    bisect: 'bisect',
    priority: 'priority',
    rollback: 'rollback',
    single: 'single',
    train: 'train',
  },
}

const FROZEN_IDENTIFIER_DESC: Record<Locale, Record<string, string>> = {
  'zh-CN': {
    'mq-batch-': '临时候选分支前缀；故障恢复与下游 CI 过滤依赖此标识，不可更改。',
    'mq:batch': '内部候选 PR 标签；Webhook 与调度器过滤依赖此标识，不可更改。',
  },
  en: {
    'mq-batch-': 'Ephemeral candidate branch prefix; recovery logic and CI filters depend on it.',
    'mq:batch': 'Internal candidate PR label; webhook and scheduler filtering depend on it.',
  },
}

const FROZEN_IDENTIFIER_KIND_LABEL: Record<Locale, Record<string, string>> = {
  'zh-CN': { branch_prefix: '分支前缀', label: '标签' },
  en: { branch_prefix: 'Branch prefix', label: 'Label' },
}

export function getNamingPresetCopy(
  id: string,
  locale: Locale,
  fallbackName?: string,
  fallbackDesc?: string,
): NamingPresetCopy {
  return (
    NAMING_PRESET_COPY[locale][id] ?? {
      label: fallbackName || id,
      summary: fallbackDesc || '',
      highlight: '',
    }
  )
}

export function getNamingSlotCopy(
  slot: NamingSlot,
  locale: Locale,
  fallbackLabel?: string,
  fallbackDesc?: string,
): NamingSlotCopy {
  return (
    NAMING_SLOT_COPY[locale][slot] ?? {
      label: fallbackLabel || slot,
      description: fallbackDesc || '',
    }
  )
}

export function getNamingVariableDesc(key: string, locale: Locale, fallback?: string): string {
  return NAMING_VARIABLE_DESC[locale][key] ?? fallback ?? ''
}

export function getNamingErrorCopy(err: NamingError, locale: Locale): NamingErrorCopy {
  const entry = NAMING_ERROR_COPY[locale][err.code]
  if (entry) return entry
  return { message: err.message, hint: err.hint ?? '' }
}

export function getRefPrefixDesc(prefix: string, locale: Locale, fallback?: string): string {
  return REF_PREFIX_DESC[locale][prefix] ?? fallback ?? ''
}

export function getRegistryStatusLabel(status: string, locale: Locale): string {
  return REGISTRY_STATUS_LABEL[locale][status] ?? status
}

export function getCandidateKindLabel(kind: string, locale: Locale): string {
  return CANDIDATE_KIND_LABEL[locale][kind] ?? kind
}

export function getFrozenIdentifierDesc(identifier: string, locale: Locale, fallback?: string): string {
  return FROZEN_IDENTIFIER_DESC[locale][identifier] ?? fallback ?? ''
}

export function getFrozenIdentifierKindLabel(kind: string, locale: Locale): string {
  return FROZEN_IDENTIFIER_KIND_LABEL[locale][kind] ?? kind
}

export const NAMING_PRESENTATION_KEYS = {
  namingPresets: Object.keys(NAMING_PRESET_COPY['zh-CN']),
  namingSlots: Object.keys(NAMING_SLOT_COPY['zh-CN']),
  namingVariables: Object.keys(NAMING_VARIABLE_DESC['zh-CN']),
  namingErrorCodes: Object.keys(NAMING_ERROR_COPY['zh-CN']),
  refPrefixes: Object.keys(REF_PREFIX_DESC['zh-CN']),
  registryStatuses: Object.keys(REGISTRY_STATUS_LABEL['zh-CN']),
  candidateKinds: Object.keys(CANDIDATE_KIND_LABEL['zh-CN']),
  frozenIdentifiers: Object.keys(FROZEN_IDENTIFIER_DESC['zh-CN']),
  frozenIdentifierKinds: Object.keys(FROZEN_IDENTIFIER_KIND_LABEL['zh-CN']),
} as const

export const NAMING_PRESENTATION_TABLES = {
  presetCopy: NAMING_PRESET_COPY,
  slotCopy: NAMING_SLOT_COPY,
  variableDesc: NAMING_VARIABLE_DESC,
  errorCopy: NAMING_ERROR_COPY,
  refPrefixDesc: REF_PREFIX_DESC,
  registryStatusLabel: REGISTRY_STATUS_LABEL,
  candidateKindLabel: CANDIDATE_KIND_LABEL,
  frozenIdentifierDesc: FROZEN_IDENTIFIER_DESC,
  frozenIdentifierKindLabel: FROZEN_IDENTIFIER_KIND_LABEL,
} as const
