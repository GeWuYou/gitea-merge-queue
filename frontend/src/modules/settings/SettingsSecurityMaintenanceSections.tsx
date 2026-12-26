import { Shield, Wrench } from 'lucide-react'
import type { SystemBackupResponse, SystemLogLevel, SystemSettings, UserRole } from '@/api/client'
import { DomainCard } from '@/components/ui/card'
import { AppSelect, Input, Label } from '@/components/ui/controls'
import { SettingSwitchList } from '@/components/ui/SettingSwitchList'
import { getMessages, type Locale } from '@/locales'
import { BackupsAndBundleSection } from './BackupsAndBundleSection'

export function SettingsSecuritySection({
  form,
  locale,
  onChange,
}: {
  form: SystemSettings
  locale: Locale
  onChange: (next: SystemSettings) => void
}) {
  const t = getMessages(locale)
  return (
    <DomainCard title={t.settings.sections.security} description={t.settings.sections.securityDesc} icon={Shield}>
      <div className="space-y-5">
        <div className="grid grid-cols-1 sm:grid-cols-2 gap-4 min-w-0">
          <div className="space-y-1.5">
            <Label htmlFor="settings-access-ttl">{t.settings.security.accessTokenTtl}</Label>
            <Input
              id="settings-access-ttl"
              type="number"
              min={5}
              max={120}
              value={form.access_token_ttl_min}
              onChange={(e) => onChange({ ...form, access_token_ttl_min: Number(e.target.value) })}
            />
          </div>
          <div className="space-y-1.5">
            <Label htmlFor="settings-refresh-ttl">{t.settings.security.refreshTokenTtl}</Label>
            <Input
              id="settings-refresh-ttl"
              type="number"
              min={1}
              max={365}
              value={form.refresh_token_ttl_days}
              onChange={(e) => onChange({ ...form, refresh_token_ttl_days: Number(e.target.value) })}
            />
          </div>
          <div className="space-y-1.5">
            <Label htmlFor="settings-cli-ttl">{t.settings.security.cliRefreshTokenTtl}</Label>
            <Input
              id="settings-cli-ttl"
              type="number"
              min={1}
              max={365}
              value={form.cli_refresh_token_ttl_days}
              onChange={(e) => onChange({ ...form, cli_refresh_token_ttl_days: Number(e.target.value) })}
            />
          </div>
          <div className="space-y-1.5">
            <Label>{t.settings.security.defaultOAuthRole}</Label>
            <AppSelect
              layout="field"
              value={form.default_oauth_role}
              ariaLabel={t.settings.security.defaultOAuthRole}
              onValueChange={(v) => onChange({ ...form, default_oauth_role: v as UserRole })}
              options={[
                { value: 'viewer', label: t.access.roleViewer },
                { value: 'operator', label: t.access.roleOperator },
                { value: 'admin', label: t.access.roleAdmin },
              ]}
            />
          </div>
        </div>

        <SettingSwitchList
          items={[
            {
              id: 'settings-webauthn-enabled',
              label: t.settings.security.webauthnEnabled,
              description: t.settings.security.webauthnHint,
              checked: form.webauthn_enabled,
              onCheckedChange: (v) => onChange({ ...form, webauthn_enabled: v }),
            },
          ]}
        />
      </div>
    </DomainCard>
  )
}

export function SettingsMaintenanceSection({
  form,
  locale,
  backupResult,
  backupPending,
  onChange,
  onCreateBackup,
}: {
  form: SystemSettings
  locale: Locale
  backupResult: SystemBackupResponse | null
  backupPending: boolean
  onChange: (next: SystemSettings) => void
  onCreateBackup: () => void
}) {
  const t = getMessages(locale)
  return (
    <>
      <DomainCard
        title={t.settings.sections.maintenance}
        description={t.settings.sections.maintenanceDesc}
        icon={Wrench}
      >
        <div className="grid grid-cols-1 sm:grid-cols-2 gap-4 min-w-0">
          <div className="space-y-1.5">
            <Label>{t.settings.maintenance.logLevel}</Label>
            <AppSelect
              layout="field"
              value={form.log_level}
              ariaLabel={t.settings.maintenance.logLevel}
              onValueChange={(v) => onChange({ ...form, log_level: v as SystemLogLevel })}
              options={[
                { value: 'debug', label: t.settings.maintenance.logLevels.debug },
                { value: 'info', label: t.settings.maintenance.logLevels.info },
                { value: 'warn', label: t.settings.maintenance.logLevels.warn },
                { value: 'error', label: t.settings.maintenance.logLevels.error },
              ]}
            />
            <p className="text-xs text-[var(--app-fg-muted)]">{t.settings.maintenance.logLevelHint}</p>
          </div>
          <div className="space-y-1.5">
            <Label htmlFor="settings-wh-retention">{t.settings.maintenance.webhookRetentionDays}</Label>
            <Input
              id="settings-wh-retention"
              type="number"
              min={1}
              max={365}
              value={form.webhook_retention_days}
              onChange={(e) => onChange({ ...form, webhook_retention_days: Number(e.target.value) })}
            />
          </div>
          <div className="space-y-1.5">
            <Label htmlFor="settings-audit-retention">{t.settings.maintenance.auditRetentionDays}</Label>
            <Input
              id="settings-audit-retention"
              type="number"
              min={7}
              max={3650}
              value={form.audit_retention_days}
              onChange={(e) => onChange({ ...form, audit_retention_days: Number(e.target.value) })}
            />
          </div>
          <div className="space-y-1.5">
            <Label htmlFor="settings-sec-audit-retention">{t.settings.maintenance.securityAuditRetentionDays}</Label>
            <Input
              id="settings-sec-audit-retention"
              type="number"
              min={7}
              max={3650}
              value={form.security_audit_retention_days}
              onChange={(e) => onChange({ ...form, security_audit_retention_days: Number(e.target.value) })}
            />
          </div>
        </div>
      </DomainCard>

      <BackupsAndBundleSection
        locale={locale}
        backupResult={backupResult}
        backupPending={backupPending}
        onCreateBackup={onCreateBackup}
      />
    </>
  )
}
