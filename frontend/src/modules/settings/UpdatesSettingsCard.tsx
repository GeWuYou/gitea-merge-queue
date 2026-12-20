import { Bell } from 'lucide-react'
import type { SystemUpdateChannel } from '@/api/client'
import { DomainCard } from '@/components/ui/card'
import { AppSelect, Label, Switch } from '@/components/ui/controls'
import { getMessages } from '@/locales'
import { useUIStore } from '@/stores/uiStore'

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

  return (
    <DomainCard
      title={t.settings.sections.updates}
      description={t.settings.sections.updatesDesc}
      icon={Bell}
    >
      <div className="space-y-4">
        <div className="flex items-start justify-between gap-3 rounded-xl border border-[var(--app-border)] bg-[var(--app-surface-muted)]/40 p-4 min-w-0">
          <div className="min-w-0 space-y-1">
            <div className="text-sm font-medium text-[var(--app-fg)]">
              {t.settings.updates.updateCheckEnabled}
            </div>
            <p className="text-xs text-[var(--app-fg-muted)] leading-relaxed">
              {t.settings.updates.updateCheckHint}
            </p>
          </div>
          <Switch
            checked={updateCheckEnabled}
            aria-label={t.settings.updates.updateCheckEnabled}
            onCheckedChange={(v) => onChange({ update_check_enabled: v })}
          />
        </div>
        <div className="flex items-start justify-between gap-3 rounded-xl border border-[var(--app-border)] bg-[var(--app-surface-muted)]/40 p-4 min-w-0">
          <div className="min-w-0 space-y-1">
            <div className="text-sm font-medium text-[var(--app-fg)]">
              {t.settings.updates.cleanupOldArtifacts}
            </div>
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
