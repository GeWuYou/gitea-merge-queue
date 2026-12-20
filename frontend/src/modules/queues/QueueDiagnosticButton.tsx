import { useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { ExternalLink } from 'lucide-react'
import { api, type QueueItemDiagnostics } from '@/api/client'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
  Skeleton,
} from '@/components/ui/controls'
import { formatDateTime } from '@/lib/utils'
import { useAdaptiveRefetchInterval } from '@/lib/useRealtimeStream'
import type { Locale } from '@/locales'
import { useUIStore } from '@/stores/uiStore'

const messages = {
  en: {
    button: 'Queue details',
    failure: 'Queue details are unavailable.',
    refresh: 'Try again',
    observed: 'Observed',
    since: 'Since',
    candidate: 'Candidate',
    dependencies: 'Recorded dependencies',
    evidence: 'Evidence',
    next: 'Next step',
    open: 'Open evidence',
    reasons: {
      waiting_dependencies: 'Waiting for dependencies',
      runner_pool_full: 'Runner pool is full',
      checks_not_seen: 'Required checks have not appeared',
      checks_running: 'CI checks are queued or running',
      ci_failed: 'CI checks failed',
      merge_confirmation_pending: 'Waiting for the merge result',
      candidate_confirmation_pending: 'Waiting for the candidate result',
      merged: 'Merged',
      ejected: 'Ejected from the queue',
      removed: 'Removed from the queue',
      unknown: 'Current blocker is unknown',
    },
    actions: {
      review_dependencies: 'Review the recorded dependency PRs.',
      wait_for_slot: 'Wait for a Runner pool slot.',
      inspect_ci: 'Check the CI workflow and its latest run.',
      wait_for_confirmation: 'Wait for Forge confirmation before retrying.',
      inspect_events: 'Review the recorded queue events.',
      none: '',
    },
  },
  'zh-CN': {
    button: '队列详情',
    failure: '暂时无法获取队列详情。',
    refresh: '重新加载',
    observed: '观测时间',
    since: '最早观测时间',
    candidate: '候选提交',
    dependencies: '已记录的依赖',
    evidence: '依据',
    next: '下一步',
    open: '查看来源',
    reasons: {
      waiting_dependencies: '等待依赖合并',
      runner_pool_full: 'Runner 算力池已满',
      checks_not_seen: '必需检查尚未出现',
      checks_running: 'CI 检查正在排队或执行',
      ci_failed: 'CI 检查失败',
      merge_confirmation_pending: '等待确认合并结果',
      candidate_confirmation_pending: '等待确认候选结果',
      merged: '已合并',
      ejected: '已踢出队列',
      removed: '已移出队列',
      unknown: '当前阻塞原因未知',
    },
    actions: {
      review_dependencies: '查看已记录的依赖 PR。',
      wait_for_slot: '等待 Runner 算力池释放槽位。',
      inspect_ci: '检查 CI 工作流和最近一次运行。',
      wait_for_confirmation: '等待代码托管平台确认结果，再考虑重试。',
      inspect_events: '查看已记录的队列事件。',
      none: '',
    },
  },
} satisfies Record<
  Locale,
  {
    reasons: Record<QueueItemDiagnostics['reason'], string>
    actions: Record<QueueItemDiagnostics['next_action'], string>
  } & Record<string, unknown>
>

type DiagnosticProps = {
  repo: string
  pr: number
  attemptId?: number
  compact?: boolean
}

export function QueueDiagnosticButton({ repo, pr, attemptId, compact }: DiagnosticProps) {
  const locale = useUIStore((s) => s.locale)
  const [open, setOpen] = useState(false)
  const t = messages[locale]
  return (
    <Dialog open={open} onOpenChange={setOpen}>
      <DialogTrigger asChild>
        <Button type="button" variant="ghost" size="sm" aria-label={`${t.button} #${pr}`}>
          {compact ? `#${pr}` : t.button}
        </Button>
      </DialogTrigger>
      <DialogContent data-testid="queue-diagnostics-dialog">
        <DialogHeader>
          <DialogTitle>{t.button}</DialogTitle>
          <DialogDescription className="break-words">
            {repo} #{pr}
          </DialogDescription>
        </DialogHeader>
        {open && <DiagnosticDetails repo={repo} pr={pr} attemptId={attemptId} locale={locale} />}
      </DialogContent>
    </Dialog>
  )
}

function DiagnosticDetails({ repo, pr, attemptId, locale }: DiagnosticProps & { locale: Locale }) {
  const t = messages[locale]
  const [owner, name] = repo.split('/')
  const diagPollMs = useAdaptiveRefetchInterval(5000)
  const { data, error, refetch } = useQuery({
    queryKey: ['queue-item-diagnostics', repo, pr, attemptId],
    queryFn: ({ signal }) => api.getQueueItemDiagnostics(owner, name, pr, attemptId, signal),
    gcTime: 0,
    refetchInterval: attemptId === undefined ? diagPollMs : false,
  })
  if (error) {
    return (
      <div className="mt-4 space-y-3">
        <p role="alert" className="text-sm">
          {t.failure}
        </p>
        <Button type="button" variant="outline" size="sm" onClick={() => void refetch()}>
          {t.refresh}
        </Button>
      </div>
    )
  }
  if (!data) {
    return <Skeleton className="mt-4 h-24 w-full" />
  }

  const formatDate = (stamp: string) => formatDateTime(stamp, locale)
  const next = t.actions[data.next_action]
  return (
    <div className="mt-4 space-y-4 text-sm">
      <p className="font-semibold">{t.reasons[data.reason] ?? t.reasons.unknown}</p>
      <dl className="space-y-1 text-[var(--app-fg-muted)]">
        <div className="flex flex-wrap gap-x-2">
          <dt>{t.observed}</dt>
          <dd>
            <time dateTime={data.observed_at}>{formatDate(data.observed_at)}</time>
          </dd>
        </div>
        {data.since && (
          <div className="flex flex-wrap gap-x-2">
            <dt>{t.since}</dt>
            <dd>
              <time dateTime={data.since}>{formatDate(data.since)}</time>
            </dd>
          </div>
        )}
        {data.dependencies && (
          <div className="flex flex-wrap gap-x-2">
            <dt>{t.dependencies}</dt>
            <dd>{data.dependencies.map((n) => `#${n}`).join(', ')}</dd>
          </div>
        )}
        {data.candidate_sha && (
          <div className="flex flex-wrap gap-x-2">
            <dt>{t.candidate}</dt>
            <dd className="font-mono break-all">
              {data.candidate_pr_number ? `#${data.candidate_pr_number} ` : ''}
              {data.candidate_sha}
            </dd>
          </div>
        )}
      </dl>
      {data.evidence.length > 0 && (
        <div className="space-y-2 border-t border-[var(--app-border)] pt-3">
          <h3 className="font-medium">{t.evidence}</h3>
          <ul className="space-y-2">
            {data.evidence.map((entry, index) => (
              <li
                key={`${entry.kind}-${entry.observed_at ?? ''}-${index}`}
                className="space-y-0.5 text-[var(--app-fg-muted)]"
              >
                <p className="break-words">{entry.message}</p>
                {entry.observed_at && (
                  <time className="block text-xs" dateTime={entry.observed_at}>
                    {formatDate(entry.observed_at)}
                  </time>
                )}
                {entry.url && (
                  <a
                    href={entry.url}
                    target="_blank"
                    rel="noreferrer"
                    className="inline-flex items-center gap-1 text-[var(--app-primary-text)] hover:underline"
                  >
                    {t.open}
                    <ExternalLink className="h-3.5 w-3.5" />
                  </a>
                )}
              </li>
            ))}
          </ul>
        </div>
      )}
      {next && (
        <div className="space-y-1 border-t border-[var(--app-border)] pt-3">
          <h3 className="font-medium">{t.next}</h3>
          <p>{next}</p>
        </div>
      )}
    </div>
  )
}
