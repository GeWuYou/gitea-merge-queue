import { useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { ChevronDown, ChevronUp, Radio, RefreshCw, RotateCcw } from 'lucide-react'
import { api } from '@/api/client'
import { resolveApiErrorMessage } from '@/api/clientError'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { DomainCard } from '@/components/ui/card'
import { AppScrollArea, AppSelect, EmptyState, Input, Skeleton } from '@/components/ui/controls'
import { useAuthCapabilities } from '@/lib/useAuthCapabilities'
import { cn, formatRelativeTime } from '@/lib/utils'
import { getMessages, type Locale } from '@/locales'
import { formatWebhookOutcome } from '@/locales/runtimeMessages'
import { useUIStore } from '@/stores/uiStore'

function outcomeVariant(outcome: string): 'success' | 'danger' | 'warning' | 'neutral' {
  if (outcome === 'accepted') return 'success'
  if (outcome === 'invalid_signature' || outcome === 'bad_request') return 'danger'
  if (outcome === 'ignored') return 'neutral'
  return 'warning'
}

function prettyPayload(raw?: string): string {
  if (!raw) return ''
  try {
    return JSON.stringify(JSON.parse(raw), null, 2)
  } catch {
    return raw
  }
}

export function WebhookDeliveriesSection({ locale }: { locale: Locale }) {
  const showToast = useUIStore((s) => s.showToast)
  const t = getMessages(locale)
  const qc = useQueryClient()
  const { can } = useAuthCapabilities()
  const canOperateQueues = can('queues.operate')

  const [repoFilter, setRepoFilter] = useState('')
  const [outcomeFilter, setOutcomeFilter] = useState('')
  const [expandedId, setExpandedId] = useState<number | null>(null)
  const [replayingId, setReplayingId] = useState<number | null>(null)

  const { data, isLoading, isError, isFetching, refetch } = useQuery({
    queryKey: ['webhook-deliveries', repoFilter.trim(), outcomeFilter],
    queryFn: () =>
      api.listWebhookDeliveries({
        repo: repoFilter.trim() || undefined,
        outcome: outcomeFilter || undefined,
        limit: 20,
      }),
    refetchOnWindowFocus: false,
  })

  const { data: detail, isLoading: loadingDetail } = useQuery({
    queryKey: ['webhook-delivery-detail', expandedId],
    queryFn: () => api.getWebhookDelivery(expandedId as number),
    enabled: expandedId !== null,
  })

  const replayMut = useMutation({
    mutationFn: (id: number) => api.replayWebhookDelivery(id),
    onMutate: (id) => setReplayingId(id),
    onSuccess: () => {
      showToast('success', t.settings.webhooks.replayedToast)
      void qc.invalidateQueries({ queryKey: ['webhook-deliveries'] })
      if (expandedId !== null) {
        void qc.invalidateQueries({ queryKey: ['webhook-delivery-detail', expandedId] })
      }
    },
    onError: (err: Error) => showToast('error', resolveApiErrorMessage(err, t.apiErrors)),
    onSettled: () => setReplayingId(null),
  })

  const deliveries = data?.deliveries ?? []

  return (
    <DomainCard
      title={t.settings.webhooks.title}
      description={t.settings.webhooks.desc}
      icon={Radio}
      actions={
        <Button type="button" size="sm" variant="outline" onClick={() => void refetch()} disabled={isFetching}>
          <RefreshCw className={cn('h-3.5 w-3.5', isFetching && 'animate-spin')} />
          <span>{t.settings.webhooks.refresh}</span>
        </Button>
      }
    >
      <div className="space-y-4">
        <div className="flex flex-col sm:flex-row sm:items-center gap-2.5 min-w-0">
          <Input
            value={repoFilter}
            onChange={(e) => setRepoFilter(e.target.value)}
            placeholder={t.settings.webhooks.filterRepoPlaceholder}
            aria-label={t.settings.webhooks.filterRepoPlaceholder}
            className="sm:max-w-xs h-9 text-xs"
          />
          <AppSelect
            layout="compact"
            value={outcomeFilter}
            onValueChange={setOutcomeFilter}
            ariaLabel={t.settings.webhooks.filterOutcomeLabel}
            className="h-9 text-xs"
            options={[
              { value: '', label: t.settings.webhooks.outcomeAll },
              { value: 'accepted', label: t.webhookOutcomes.accepted },
              { value: 'ignored', label: t.webhookOutcomes.ignored },
              { value: 'invalid_signature', label: t.webhookOutcomes.invalid_signature },
              { value: 'bad_request', label: t.webhookOutcomes.bad_request },
            ]}
          />
        </div>

        {isError && !data ? (
          <div
            role="alert"
            className="rounded-xl border border-[var(--app-danger-border)] bg-[var(--app-danger-soft)] px-4 py-3 flex flex-wrap items-center justify-between gap-2 text-xs font-medium text-[var(--app-danger)]"
          >
            <span>{t.status.loadFailed}</span>
            <Button
              type="button"
              variant="outline"
              size="sm"
              className="h-8 text-xs bg-[var(--app-surface)]"
              onClick={() => void refetch()}
            >
              {t.status.retry}
            </Button>
          </div>
        ) : isLoading && !data ? (
          <div className="space-y-2.5">
            <Skeleton className="h-14 w-full rounded-xl" />
            <Skeleton className="h-14 w-full rounded-xl" />
          </div>
        ) : deliveries.length === 0 ? (
          <EmptyState icon={Radio} title={t.settings.webhooks.empty} />
        ) : (
          <ul data-testid="webhook-deliveries-list" className="space-y-2.5">
            {deliveries.map((d) => {
              const isExpanded = expandedId === d.id
              const isReplayingThis = replayingId === d.id && replayMut.isPending
              return (
                <li
                  key={d.id}
                  className="rounded-xl border border-[var(--app-border)] bg-[var(--app-surface-muted)]/35 p-3.5 space-y-2.5"
                >
                  <div className="flex flex-wrap items-start justify-between gap-2.5">
                    <div className="min-w-0 space-y-1">
                      <div className="flex flex-wrap items-center gap-1.5">
                        <Badge variant={outcomeVariant(d.outcome)} dot>
                          {formatWebhookOutcome(d.outcome, t)}
                        </Badge>
                        <span className="font-mono text-xs font-semibold text-[var(--app-fg)]">
                          {d.event_type || d.event}
                          {d.action ? `.${d.action}` : ''}
                        </span>
                        {d.repo_full_name && (
                          <span className="font-mono text-xs text-[var(--app-fg-muted)] break-all">
                            {d.repo_full_name}
                          </span>
                        )}
                        {d.http_status !== undefined && (
                          <Badge variant="neutral" className="font-mono text-[10px]">
                            HTTP {d.http_status}
                          </Badge>
                        )}
                        {d.replayed_at && (
                          <Badge variant="info" className="text-[10px]" data-testid={`webhook-replayed-${d.id}`}>
                            {t.settings.webhooks.replayedBadge} · {formatRelativeTime(d.replayed_at, locale)}
                            {d.replayed_by
                              ? ` (${t.settings.webhooks.replayedBy.replace('{actor}', d.replayed_by)})`
                              : ''}
                          </Badge>
                        )}
                      </div>
                      <div className="flex flex-wrap items-center gap-2 text-[11px] text-[var(--app-fg-muted)]">
                        <span className="font-mono">#{d.id}</span>
                        {d.delivery_id && <span className="font-mono truncate max-w-[180px]">{d.delivery_id}</span>}
                        <span className="tabular-nums">{formatRelativeTime(d.created_at, locale)}</span>
                        {d.message && <span className="break-words">{d.message}</span>}
                      </div>
                    </div>

                    <div className="flex flex-wrap items-center gap-1.5 shrink-0">
                      <Button
                        type="button"
                        size="sm"
                        variant="outline"
                        aria-expanded={isExpanded}
                        onClick={() => setExpandedId(isExpanded ? null : d.id)}
                      >
                        {isExpanded ? <ChevronUp className="h-3.5 w-3.5" /> : <ChevronDown className="h-3.5 w-3.5" />}
                        <span>{isExpanded ? t.settings.webhooks.hidePayload : t.settings.webhooks.inspectPayload}</span>
                      </Button>
                      {canOperateQueues && (
                        <Button
                          type="button"
                          size="sm"
                          variant="outline"
                          disabled={d.has_payload === false || isReplayingThis}
                          onClick={() => replayMut.mutate(d.id)}
                        >
                          <RotateCcw className={cn('h-3.5 w-3.5', isReplayingThis && 'animate-spin')} />
                          <span>{isReplayingThis ? t.settings.webhooks.replaying : t.settings.webhooks.replayBtn}</span>
                        </Button>
                      )}
                    </div>
                  </div>

                  {isExpanded && (
                    <div
                      data-testid={`webhook-payload-${d.id}`}
                      className="rounded-lg border border-[var(--app-border)] bg-[var(--app-bg)] p-3"
                    >
                      {loadingDetail ? (
                        <p className="text-xs text-[var(--app-fg-muted)] m-0">{t.settings.webhooks.payloadLoading}</p>
                      ) : detail?.payload_json ? (
                        <AppScrollArea orientation="both" viewportClassName="max-h-64">
                          <pre className="m-0 font-mono text-[11px] leading-5 text-[var(--app-fg)] whitespace-pre">
                            {prettyPayload(detail.payload_json)}
                          </pre>
                        </AppScrollArea>
                      ) : (
                        <p className="text-xs text-[var(--app-fg-muted)] m-0">
                          {t.settings.webhooks.payloadUnavailable}
                        </p>
                      )}
                    </div>
                  )}
                </li>
              )
            })}
          </ul>
        )}
      </div>
    </DomainCard>
  )
}
