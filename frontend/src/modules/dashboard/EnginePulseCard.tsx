import { useState } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { ArrowUpCircle, ExternalLink, Pause, Play, Radio, Server } from 'lucide-react'
import {
  api,
  type EngineRuntimeStats,
  type OverviewResponse,
  type UpdateInfoResponse,
  type WebhookTelemetry,
} from '@/api/client'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { DomainCard } from '@/components/ui/card'
import { ConfirmDialog } from '@/components/ui/controls'
import { formatDuration, formatNumber, formatRelativeTime } from '@/lib/utils'
import { useAuthCapabilities } from '@/lib/useAuthCapabilities'
import { resolveApiErrorMessage } from '@/api/clientError'
import { getMessages } from '@/locales'
import { formatWebhookOutcome } from '@/locales/runtimeMessages'
import { useUIStore } from '@/stores/uiStore'

interface EnginePulseCardProps {
  overview?: OverviewResponse
  webhook?: WebhookTelemetry
  runtime?: EngineRuntimeStats
  updateInfo?: UpdateInfoResponse
}

export function EnginePulseCard({ overview, webhook, runtime, updateInfo }: EnginePulseCardProps) {
  const { locale, showToast, setUpdateModalOpen } = useUIStore()
  const t = getMessages(locale)
  const qc = useQueryClient()
  const { can } = useAuthCapabilities()
  const canWritePolicies = can('policies.write')
  const [confirmToggleOpen, setConfirmToggleOpen] = useState(false)

  const globalEnabled = overview?.global_enabled ?? true

  const toggleGlobalMut = useMutation({
    mutationFn: async (nextEnabled: boolean) => {
      const current = await api.getGlobalPolicy()
      return api.updateGlobalPolicy({ ...current, enabled: nextEnabled })
    },
    onSuccess: (updated) => {
      setConfirmToggleOpen(false)
      showToast('success', updated.enabled ? t.dashboard.globalResumedToast : t.dashboard.globalPausedToast)
      void qc.invalidateQueries({ queryKey: ['overview'] })
      void qc.invalidateQueries({ queryKey: ['analytics'] })
      void qc.invalidateQueries({ queryKey: ['policy-global'] })
    },
    onError: (e: Error) => {
      setConfirmToggleOpen(false)
      showToast('error', resolveApiErrorMessage(e, t.apiErrors))
    },
  })

  const webhookHealthy = (webhook?.invalid_sig_24h ?? 0) === 0 && (webhook?.failed_24h ?? 0) === 0

  return (
    <DomainCard title={t.dashboard.engineHealth} description={t.dashboard.engineHealthDesc} icon={Server}>
      <div className="space-y-3 text-sm">
        <div className="flex flex-wrap items-center justify-between gap-2 py-2 border-b border-[var(--app-border)]/70">
          <span className="text-xs text-[var(--app-fg-muted)]">{t.dashboard.forgeInstance}</span>
          {overview?.forge_url ? (
            <a
              href={overview.forge_url}
              target="_blank"
              rel="noreferrer"
              className="inline-flex items-center gap-1 font-mono text-xs text-[var(--app-primary-text)] hover:underline truncate max-w-[200px]"
            >
              <span className="truncate">{overview.forge_url.replace(/^https?:\/\//, '')}</span>
              <ExternalLink className="h-3 w-3 shrink-0" />
            </a>
          ) : (
            <span className="text-xs text-[var(--app-fg-faint)]">—</span>
          )}
        </div>

        <div className="flex flex-wrap items-center justify-between gap-2 py-2 border-b border-[var(--app-border)]/70">
          <span className="text-xs text-[var(--app-fg-muted)]">{t.dashboard.engineState}</span>
          <div className="flex items-center gap-2">
            {globalEnabled ? (
              overview?.global_dry_run ? (
                <Badge variant="warning" dot>
                  {t.status.dryRun}
                </Badge>
              ) : (
                <Badge variant="success" dot pulse>
                  {t.status.live}
                </Badge>
              )
            ) : (
              <Badge variant="neutral" dot>
                {t.status.paused}
              </Badge>
            )}
            {canWritePolicies && (
              <Button
                size="sm"
                variant={globalEnabled ? 'outline' : 'default'}
                className="h-9 px-2.5 text-xs"
                onClick={() => setConfirmToggleOpen(true)}
              >
                {globalEnabled ? <Pause className="h-3 w-3" /> : <Play className="h-3 w-3" />}
                <span>{globalEnabled ? t.dashboard.globalPauseBtn : t.dashboard.globalResumeBtn}</span>
              </Button>
            )}
          </div>
        </div>

        {/* Webhook Pulse Block */}
        <div className="rounded-xl border border-[var(--app-border)] bg-[var(--app-surface-muted)]/45 p-3 space-y-2">
          <div className="flex items-center justify-between gap-2">
            <span className="inline-flex items-center gap-1.5 text-xs font-semibold text-[var(--app-fg)]">
              <Radio className="h-3.5 w-3.5 text-[var(--app-primary-text)]" />
              {t.dashboard.webhookPulse}
            </span>
            <Badge variant={!webhookHealthy ? 'danger' : (webhook?.received_24h ?? 0) > 0 ? 'success' : 'neutral'} dot>
              {formatNumber(webhook?.received_24h ?? 0, locale)} / {formatNumber(webhook?.accepted_24h ?? 0, locale)}
            </Badge>
          </div>
          <div className="flex items-center justify-between gap-2 text-xs text-[var(--app-fg-muted)]">
            <span>{t.dashboard.webhookLastHit}</span>
            <span className="tabular-nums text-right truncate max-w-[190px]">
              {webhook?.last_received_at
                ? formatRelativeTime(webhook.last_received_at, locale)
                : t.dashboard.webhookNever}
            </span>
          </div>
          {webhook?.last_event && (
            <div className="font-mono text-[11px] text-[var(--app-fg-faint)] truncate">
              {webhook.last_event}
              {webhook.last_repo ? ` · ${webhook.last_repo}` : ''}
              {webhook.last_outcome ? ` (${formatWebhookOutcome(webhook.last_outcome, t)})` : ''}
            </div>
          )}
          {(webhook?.invalid_sig_24h ?? 0) > 0 && (
            <div className="text-[11px] font-medium text-[var(--app-danger)]">
              {t.dashboard.webhookSigErrors}: {webhook?.invalid_sig_24h}
            </div>
          )}
        </div>

        <div className="flex items-center justify-between gap-3 py-1.5 border-b border-[var(--app-border)]/70 text-xs">
          <span className="text-[var(--app-fg-muted)]">{t.dashboard.engineUptime}</span>
          <span className="font-mono tabular-nums text-[var(--app-fg)]">
            {formatDuration(runtime?.uptime_sec ?? overview?.uptime_sec)}
          </span>
        </div>

        <div className="flex items-center justify-between gap-3 py-1.5 border-b border-[var(--app-border)]/70 text-xs">
          <span className="text-[var(--app-fg-muted)]">{t.dashboard.lastReconcile}</span>
          <span className="tabular-nums text-[var(--app-fg)]">
            {runtime?.last_reconcile_at ? formatRelativeTime(runtime.last_reconcile_at, locale) : '—'}
          </span>
        </div>

        <div className="flex items-center justify-between gap-3 py-1.5">
          <span className="text-xs text-[var(--app-fg-muted)]">{t.update.currentVersion}</span>
          <div className="flex items-center gap-2">
            <span className="font-mono text-xs font-semibold text-[var(--app-fg)]">
              {updateInfo?.current_version || overview?.version || 'dev'}
            </span>
            {updateInfo?.update_available && (
              <Badge variant="primary" dot pulse>
                {updateInfo.latest_tag}
              </Badge>
            )}
          </div>
        </div>

        <Button
          variant={updateInfo?.update_available ? 'default' : 'outline'}
          size="sm"
          className="w-full mt-1"
          onClick={() => setUpdateModalOpen(true)}
        >
          <ArrowUpCircle className="h-4 w-4" />
          <span>
            {updateInfo?.update_available
              ? `${t.update.applyButton} ${updateInfo.latest_tag}`
              : t.dashboard.openUpdateCenter}
          </span>
        </Button>
      </div>

      <ConfirmDialog
        open={confirmToggleOpen}
        onOpenChange={setConfirmToggleOpen}
        title={globalEnabled ? t.dashboard.globalPauseConfirmTitle : t.dashboard.globalResumeConfirmTitle}
        description={globalEnabled ? t.dashboard.globalPauseConfirmDesc : t.dashboard.globalResumeConfirmDesc}
        confirmLabel={globalEnabled ? t.dashboard.globalPauseBtn : t.dashboard.globalResumeBtn}
        cancelLabel={t.status.cancel}
        danger={globalEnabled}
        loading={toggleGlobalMut.isPending}
        onConfirm={() => toggleGlobalMut.mutate(!globalEnabled)}
      />
    </DomainCard>
  )
}
