import { useQuery } from '@tanstack/react-query'
import { Check, Copy, Flame } from 'lucide-react'
import { api } from '@/api/client'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { DomainCard } from '@/components/ui/card'
import { EmptyState, Skeleton } from '@/components/ui/controls'
import { useCopyWithFeedback } from '@/lib/useCopyWithFeedback'
import { formatNumber, formatRelativeTime } from '@/lib/utils'
import { getMessages } from '@/locales'
import { useUIStore } from '@/stores/uiStore'

interface FlakyJobsCardProps {
  timeWindow: '24h' | '7d' | '30d' | 'all'
  selectedRepo: string
  refetchInterval: number
}

export function FlakyJobsCard({ timeWindow, selectedRepo, refetchInterval }: FlakyJobsCardProps) {
  const locale = useUIStore((s) => s.locale)
  const t = getMessages(locale)
  const { copiedKey, handleCopy } = useCopyWithFeedback(t.status.copied, t.status.clipboardUnavailable)

  const { data, isLoading } = useQuery({
    queryKey: ['flaky-jobs', timeWindow, selectedRepo],
    queryFn: () =>
      api.getFlakyJobs({
        window: timeWindow,
        repo: selectedRepo || undefined,
        limit: 8,
      }),
    refetchInterval,
  })

  const jobs = data?.jobs ?? []

  return (
    <DomainCard
      title={t.dashboard.flakyJobsTitle}
      description={t.dashboard.flakyJobsDesc}
      icon={Flame}
      actions={
        jobs.length > 0 ? (
          <Badge variant="warning" className="tabular-nums">
            {formatNumber(jobs.length, locale)}
          </Badge>
        ) : undefined
      }
    >
      {isLoading && !data ? (
        <div className="space-y-2.5">
          <Skeleton className="h-14 w-full rounded-xl" />
          <Skeleton className="h-14 w-full rounded-xl" />
        </div>
      ) : jobs.length === 0 ? (
        <EmptyState icon={Flame} title={t.dashboard.flakyJobsEmpty} />
      ) : (
        <ul data-testid="flaky-jobs-list" className="space-y-2.5">
          {jobs.map((job) => {
            const copyKey = `${job.repo_full_name}:${job.job_name}`
            const copied = copiedKey === copyKey
            return (
              <li
                key={copyKey}
                className="rounded-xl border border-[var(--app-border)] bg-[var(--app-surface-muted)]/35 px-3.5 py-2.5 flex flex-col sm:flex-row sm:items-center justify-between gap-2.5 min-w-0"
              >
                <div className="min-w-0 space-y-1">
                  <div className="flex flex-wrap items-center gap-2 min-w-0">
                    <span className="font-mono text-xs font-semibold text-[var(--app-fg)] truncate max-w-full">
                      {job.job_name}
                    </span>
                    <span className="font-mono text-[11px] text-[var(--app-fg-muted)] truncate">
                      {job.repo_full_name}
                    </span>
                  </div>
                  <div className="flex flex-wrap items-center gap-1.5 text-[11px]">
                    <Badge variant="warning" className="tabular-nums text-[10px] px-1.5 py-0">
                      {t.dashboard.flakyRetriesCount.replace('{count}', formatNumber(job.retry_count, locale))}
                    </Badge>
                    <Badge variant="danger" className="tabular-nums text-[10px] px-1.5 py-0">
                      {t.dashboard.flakyFailedCount.replace('{count}', formatNumber(job.failed_count, locale))}
                    </Badge>
                    <span className="text-[var(--app-fg-faint)] tabular-nums">
                      {formatRelativeTime(job.last_seen_at, locale)}
                    </span>
                  </div>
                </div>
                <div className="flex items-center gap-1.5 shrink-0 min-w-0">
                  <code className="rounded-md border border-[var(--app-border)] bg-[var(--app-surface)] px-2 py-1 font-mono text-[11px] text-[var(--app-fg)] min-w-0 flex-1 sm:flex-none sm:max-w-[160px] truncate">
                    {job.suggested_glob}
                  </code>
                  <Button
                    type="button"
                    size="sm"
                    variant="outline"
                    className="h-9 sm:h-7 px-2 text-xs shrink-0"
                    aria-label={t.dashboard.flakyCopyGlobAria.replace('{glob}', job.suggested_glob)}
                    onClick={() => void handleCopy(copyKey, job.suggested_glob)}
                  >
                    {copied ? (
                      <Check className="h-3.5 w-3.5 text-[var(--app-success)]" />
                    ) : (
                      <Copy className="h-3.5 w-3.5" />
                    )}
                    <span>{copied ? t.status.copied : t.dashboard.flakyCopyGlob}</span>
                  </Button>
                </div>
              </li>
            )
          })}
        </ul>
      )}
    </DomainCard>
  )
}
