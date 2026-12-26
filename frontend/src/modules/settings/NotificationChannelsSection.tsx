import { useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { BellRing, Pencil, Plus, RefreshCw, Send, Trash2 } from 'lucide-react'
import {
  api,
  type NotificationChannel,
  type NotificationChannelRequest,
  type NotificationDeliveryStatus,
  type NotificationEventType,
} from '@/api/client'
import { resolveApiErrorMessage } from '@/api/clientError'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { DomainCard } from '@/components/ui/card'
import { AppSelect, EmptyState, Skeleton } from '@/components/ui/controls'
import { ConfirmDialog } from '@/components/ui/dialog'
import { cn, formatDateTime } from '@/lib/utils'
import { getMessages, type Locale } from '@/locales'
import { useUIStore } from '@/stores/uiStore'
import { NotificationChannelDialog } from './NotificationChannelDialog'

type StatusFilter = 'all' | NotificationDeliveryStatus

export function NotificationChannelsSection({ locale }: { locale: Locale }) {
  const t = getMessages(locale)
  const tc = t.settings.channels
  const showToast = useUIStore((s) => s.showToast)
  const qc = useQueryClient()

  const [dialogOpen, setDialogOpen] = useState(false)
  const [editing, setEditing] = useState<NotificationChannel | null>(null)
  const [deleteTarget, setDeleteTarget] = useState<NotificationChannel | null>(null)
  const [testingId, setTestingId] = useState<string | null>(null)
  const [statusFilter, setStatusFilter] = useState<StatusFilter>('all')

  const {
    data: channelsData,
    isLoading: channelsLoading,
    isError: channelsError,
    refetch: refetchChannels,
  } = useQuery({
    queryKey: ['notification-channels'],
    queryFn: api.listNotificationChannels,
  })

  const {
    data: deliveriesData,
    isLoading: deliveriesLoading,
    isError: deliveriesError,
    isFetching: deliveriesFetching,
    refetch: refetchDeliveries,
  } = useQuery({
    queryKey: ['notification-deliveries', statusFilter],
    queryFn: () =>
      api.listNotificationDeliveries({
        status: statusFilter === 'all' ? undefined : statusFilter,
        limit: 20,
      }),
  })

  const saveMut = useMutation({
    mutationFn: (payload: NotificationChannelRequest) =>
      editing ? api.updateNotificationChannel(editing.id, payload) : api.createNotificationChannel(payload),
    onSuccess: () => {
      setDialogOpen(false)
      setEditing(null)
      void qc.invalidateQueries({ queryKey: ['notification-channels'] })
      showToast('success', tc.savedToast)
    },
    onError: (err: Error) => showToast('error', resolveApiErrorMessage(err, t.apiErrors)),
  })

  const deleteMut = useMutation({
    mutationFn: (id: string) => api.deleteNotificationChannel(id),
    onSuccess: () => {
      setDeleteTarget(null)
      void qc.invalidateQueries({ queryKey: ['notification-channels'] })
      showToast('success', tc.deletedToast)
    },
    onError: (err: Error) => showToast('error', resolveApiErrorMessage(err, t.apiErrors)),
  })

  const testMut = useMutation({
    mutationFn: (ch: NotificationChannel) => {
      setTestingId(ch.id)
      return api.testNotificationChannel(ch.id)
    },
    onSuccess: (res) => {
      void qc.invalidateQueries({ queryKey: ['notification-deliveries'] })
      if (res.ok) {
        showToast('success', tc.testOkToast.replace('{name}', res.channel_name).replace('{ms}', String(res.latency_ms)))
      } else {
        showToast(
          'error',
          tc.testFailToast.replace('{name}', res.channel_name).replace('{error}', res.error ?? 'unknown'),
        )
      }
    },
    onError: (err: Error) => showToast('error', resolveApiErrorMessage(err, t.apiErrors)),
    onSettled: () => setTestingId(null),
  })

  const channels = channelsData?.channels ?? []
  const deliveries = deliveriesData?.deliveries ?? []

  function openCreate() {
    setEditing(null)
    setDialogOpen(true)
  }

  function openEdit(ch: NotificationChannel) {
    setEditing(ch)
    setDialogOpen(true)
  }

  function formatEventLabel(ev: string): string {
    const map = t.settings.updates.events as Record<NotificationEventType, string>
    return map[ev as NotificationEventType] ?? ev
  }

  return (
    <>
      <DomainCard
        title={tc.title}
        description={tc.desc}
        icon={BellRing}
        actions={
          <Button type="button" size="sm" onClick={openCreate}>
            <Plus className="h-3.5 w-3.5" />
            <span>{tc.addBtn}</span>
          </Button>
        }
      >
        {channelsError && !channelsData ? (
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
              onClick={() => void refetchChannels()}
            >
              {t.status.retry}
            </Button>
          </div>
        ) : channelsLoading && !channelsData ? (
          <div className="space-y-2.5">
            <Skeleton className="h-16 w-full rounded-xl" />
          </div>
        ) : channels.length === 0 ? (
          <EmptyState icon={BellRing} title={tc.empty} />
        ) : (
          <div className="space-y-3" data-testid="notification-channels-list">
            {channels.map((ch) => (
              <div
                key={ch.id}
                className="rounded-xl border border-[var(--app-border)] bg-[var(--app-surface-muted)]/30 p-3.5 flex flex-wrap items-start justify-between gap-3"
              >
                <div className="min-w-0 flex-1 space-y-1.5">
                  <div className="flex flex-wrap items-center gap-2">
                    <span className="text-sm font-semibold text-[var(--app-fg)] truncate">{ch.name}</span>
                    <Badge variant="info">{tc.kinds[ch.kind]}</Badge>
                    <Badge variant={ch.enabled ? 'success' : 'neutral'} dot>
                      {ch.enabled ? tc.enabled : tc.disabled}
                    </Badge>
                    <Badge variant={ch.has_secret ? 'success' : 'neutral'}>
                      {ch.has_secret ? tc.secretConfigured : tc.secretNotConfigured}
                    </Badge>
                  </div>
                  <div className="flex flex-wrap items-center gap-1.5 text-xs text-[var(--app-fg-muted)]">
                    <Badge variant="neutral">{tc.eventsCount.replace('{count}', String(ch.events.length))}</Badge>
                    {ch.repo_patterns.length === 0 ? (
                      <Badge variant="neutral">{tc.allReposBadge}</Badge>
                    ) : (
                      ch.repo_patterns.map((pat) => (
                        <Badge key={pat} variant="neutral" className="font-mono">
                          {pat}
                        </Badge>
                      ))
                    )}
                  </div>
                </div>
                <div className="flex flex-wrap items-center gap-1.5">
                  <Button
                    type="button"
                    size="sm"
                    variant="outline"
                    disabled={testingId === ch.id}
                    onClick={() => testMut.mutate(ch)}
                  >
                    <Send className="h-3.5 w-3.5" />
                    <span>{testingId === ch.id ? tc.testing : tc.testBtn}</span>
                  </Button>
                  <Button type="button" size="sm" variant="outline" onClick={() => openEdit(ch)}>
                    <Pencil className="h-3.5 w-3.5" />
                    <span>{tc.editBtn}</span>
                  </Button>
                  <Button type="button" size="sm" variant="danger" onClick={() => setDeleteTarget(ch)}>
                    <Trash2 className="h-3.5 w-3.5" />
                    <span>{tc.deleteBtn}</span>
                  </Button>
                </div>
              </div>
            ))}
          </div>
        )}
      </DomainCard>

      <DomainCard
        title={tc.deliveriesTitle}
        description={tc.deliveriesDesc}
        actions={
          <div className="flex flex-wrap items-center gap-2">
            <AppSelect
              layout="compact"
              value={statusFilter}
              ariaLabel={tc.filterStatus}
              onValueChange={(v) => setStatusFilter(v as StatusFilter)}
              options={[
                { value: 'all', label: tc.statusAll },
                { value: 'sent', label: tc.statusSent },
                { value: 'failed', label: tc.statusFailed },
                { value: 'skipped', label: tc.statusSkipped },
              ]}
            />
            <Button
              type="button"
              size="sm"
              variant="outline"
              disabled={deliveriesFetching}
              onClick={() => void refetchDeliveries()}
            >
              <RefreshCw className={cn('h-3.5 w-3.5', deliveriesFetching && 'animate-spin')} />
              <span>{tc.deliveriesRefresh}</span>
            </Button>
          </div>
        }
      >
        {deliveriesError && !deliveriesData ? (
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
              onClick={() => void refetchDeliveries()}
            >
              {t.status.retry}
            </Button>
          </div>
        ) : deliveriesLoading && !deliveriesData ? (
          <div className="space-y-2">
            <Skeleton className="h-12 w-full rounded-xl" />
          </div>
        ) : deliveries.length === 0 ? (
          <EmptyState icon={BellRing} title={tc.deliveriesEmpty} />
        ) : (
          <div className="space-y-2" data-testid="notification-deliveries-list">
            {deliveries.map((d) => (
              <div
                key={d.id}
                className="rounded-lg border border-[var(--app-border)] bg-[var(--app-surface-muted)]/25 px-3 py-2.5 flex flex-wrap items-center justify-between gap-2 text-xs"
              >
                <div className="min-w-0 flex-1 space-y-1">
                  <div className="flex flex-wrap items-center gap-1.5">
                    <Badge variant={d.status === 'sent' ? 'success' : d.status === 'failed' ? 'danger' : 'neutral'} dot>
                      {d.status === 'sent' ? tc.statusSent : d.status === 'failed' ? tc.statusFailed : tc.statusSkipped}
                    </Badge>
                    <span className="font-medium text-[var(--app-fg)]">{d.channel_name}</span>
                    <Badge variant="neutral">{tc.kinds[d.channel_kind]}</Badge>
                    <span className="text-[var(--app-fg-muted)]">{formatEventLabel(d.event)}</span>
                    {d.repo_full_name && (
                      <span className="font-mono text-[var(--app-fg-faint)]">{d.repo_full_name}</span>
                    )}
                  </div>
                  {d.error_message && <p className="text-[var(--app-danger)] break-all">{d.error_message}</p>}
                </div>
                <div className="flex flex-wrap items-center gap-2 text-[var(--app-fg-faint)] font-mono">
                  {d.http_status > 0 && <span>{`HTTP ${d.http_status}`}</span>}
                  <span>{tc.attemptsLabel.replace('{count}', String(d.attempts))}</span>
                  <span>{formatDateTime(d.created_at, locale)}</span>
                </div>
              </div>
            ))}
          </div>
        )}
      </DomainCard>

      <NotificationChannelDialog
        open={dialogOpen}
        channel={editing}
        locale={locale}
        saving={saveMut.isPending}
        onOpenChange={setDialogOpen}
        onSubmit={(payload) => saveMut.mutate(payload)}
      />

      <ConfirmDialog
        open={deleteTarget !== null}
        onOpenChange={(next) => {
          if (!next) setDeleteTarget(null)
        }}
        title={tc.deleteTitle}
        description={tc.deleteDesc.replace('{name}', deleteTarget?.name ?? '')}
        confirmLabel={tc.deleteBtn}
        cancelLabel={tc.cancel}
        danger
        loading={deleteMut.isPending}
        onConfirm={() => {
          if (deleteTarget) deleteMut.mutate(deleteTarget.id)
        }}
      />
    </>
  )
}
