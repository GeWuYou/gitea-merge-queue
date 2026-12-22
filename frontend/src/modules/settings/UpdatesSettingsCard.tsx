import { useQuery } from '@tanstack/react-query'
import { AlertTriangle, Bell } from 'lucide-react'
import { api, type SystemUpdateChannel } from '@/api/client'
import { Badge } from '@/components/ui/badge'
import { DomainCard } from '@/components/ui/card'
import { AppScrollArea, AppSelect, Label, Switch } from '@/components/ui/controls'
import { getMessages } from '@/locales'
import { useUIStore } from '@/stores/uiStore'

const SIDECAR_UPDATE_COMMAND =
  'docker compose --profile self-update pull mergerail-updater && docker compose --profile self-update up -d mergerail-updater'

interface UpdatesSettingsCardProps {
  updateCheckEnabled: boolean
  updateCleanupOldArtifacts: boolean
  updateChannel: SystemUpdateChannel
  onChange: (patch: {
    update_check_enabled?: boolean
    update_cleanup_old_artifacts?: boolean
    update_channel?: SystemUpdateChannel
  }) => void
}

export function UpdatesSettingsCard({
  updateCheckEnabled,
  updateCleanupOldArtifacts,
  updateChannel,
  onChange,
}: UpdatesSettingsCardProps) {
  const { locale } = useUIStore()
  const t = getMessages(locale)
  const { data: updateInfo } = useQuery({
    queryKey: ['system-update'],
    queryFn: api.getSystemUpdate,
    retry: false,
  })

  return (
    <DomainCard title={t.settings.sections.updates} description={t.settings.sections.updatesDesc} icon={Bell}>
      <div className="space-y-4">
        {updateInfo?.executor_version && (
          <div
            role={updateInfo.executor_update_recommended ? 'alert' : undefined}
            data-testid={
              updateInfo.executor_update_recommended ? 'updater-sidecar-drift-warning' : 'updater-sidecar-version'
            }
            className={
              updateInfo.executor_update_recommended
                ? 'rounded-xl border border-[var(--app-warning-border)] bg-[var(--app-warning-soft)] p-4 space-y-2.5 min-w-0'
                : 'flex flex-wrap items-center justify-between gap-2 rounded-xl border border-[var(--app-border)] bg-[var(--app-surface-muted)]/40 px-4 py-3 min-w-0'
            }
          >
            {updateInfo.executor_update_recommended ? (
              <>
                <div className="flex items-start gap-2.5 min-w-0">
                  <AlertTriangle className="h-4 w-4 text-[var(--app-warning)] shrink-0 mt-0.5" />
                  <div className="min-w-0 space-y-1">
                    <div className="text-sm font-semibold text-[var(--app-warning)]">
                      {t.settings.updates.sidecarDriftTitle}
                    </div>
                    <p className="text-xs text-[var(--app-fg-muted)] leading-relaxed">
                      {t.settings.updates.sidecarDriftDesc
                        .replace('{executorVersion}', updateInfo.executor_version)
                        .replace('{serverVersion}', updateInfo.current_version)}
                    </p>
                  </div>
                </div>
                <AppScrollArea
                  orientation="horizontal"
                  className="w-full min-w-0 rounded-lg border border-[var(--app-border)] bg-[var(--app-surface)]"
                >
                  <code className="block whitespace-nowrap px-3 py-2 text-xs font-mono text-[var(--app-fg)]">
                    {SIDECAR_UPDATE_COMMAND}
                  </code>
                </AppScrollArea>
              </>
            ) : (
              <>
                <span className="text-xs font-medium text-[var(--app-fg-muted)]">
                  {t.settings.updates.sidecarVersion}
                </span>
                <div className="flex items-center gap-2">
                  <span className="text-xs font-mono font-semibold text-[var(--app-fg)]">
                    {updateInfo.executor_version}
                  </span>
                  <Badge variant="success">{t.settings.updates.sidecarSynced}</Badge>
                </div>
              </>
            )}
          </div>
        )}
        <div className="flex items-start justify-between gap-3 rounded-xl border border-[var(--app-border)] bg-[var(--app-surface-muted)]/40 p-4 min-w-0">
          <div className="min-w-0 space-y-1">
            <div className="text-sm font-medium text-[var(--app-fg)]">{t.settings.updates.updateCheckEnabled}</div>
            <p className="text-xs text-[var(--app-fg-muted)] leading-relaxed">{t.settings.updates.updateCheckHint}</p>
          </div>
          <Switch
            checked={updateCheckEnabled}
            aria-label={t.settings.updates.updateCheckEnabled}
            onCheckedChange={(v) => onChange({ update_check_enabled: v })}
          />
        </div>
        <div className="flex items-start justify-between gap-3 rounded-xl border border-[var(--app-border)] bg-[var(--app-surface-muted)]/40 p-4 min-w-0">
          <div className="min-w-0 space-y-1">
            <div className="text-sm font-medium text-[var(--app-fg)]">{t.settings.updates.cleanupOldArtifacts}</div>
            <p className="text-xs text-[var(--app-fg-muted)] leading-relaxed">
              {t.settings.updates.cleanupOldArtifactsHint}
            </p>
          </div>
          <Switch
            checked={updateCleanupOldArtifacts}
            aria-label={t.settings.updates.cleanupOldArtifacts}
            onCheckedChange={(v) => onChange({ update_cleanup_old_artifacts: v })}
          />
        </div>
        <div className="space-y-1.5">
          <Label>{t.settings.updates.updateChannel}</Label>
          <AppSelect
            layout="field"
            value={updateChannel}
            ariaLabel={t.settings.updates.updateChannel}
            onValueChange={(v) => onChange({ update_channel: v as SystemUpdateChannel })}
            options={[
              { value: 'stable', label: t.settings.updates.channelStable },
              { value: 'prerelease', label: t.settings.updates.channelPrerelease },
            ]}
          />
        </div>
      </div>
    </DomainCard>
  )
}
