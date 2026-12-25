import { DatabaseBackup, Shield, Wrench } from 'lucide-react'
import type { SystemBackupResponse, SystemLogLevel, SystemSettings, UserRole } from '@/api/client'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { DomainCard } from '@/components/ui/card'
import { AppSelect, Input, Label, Switch } from '@/components/ui/controls'
import { formatBytes, formatDateTime } from '@/lib/utils'
import { getMessages, type Locale } from '@/locales'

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

        <div className="flex items-start justify-between gap-3 rounded-xl border border-[var(--app-border)] bg-[var(--app-surface-muted)]/40 p-4 min-w-0">
          <div className="min-w-0 space-y-1">
            <div className="text-sm font-medium text-[var(--app-fg)]">{t.settings.security.webauthnEnabled}</div>
            <p className="text-xs text-[var(--app-fg-muted)] leading-relaxed">{t.settings.security.webauthnHint}</p>
          </div>
          <Switch
            checked={form.webauthn_enabled}
            aria-label={t.settings.security.webauthnEnabled}
            onCheckedChange={(v) => onChange({ ...form, webauthn_enabled: v })}
          />
        </div>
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

      <DomainCard
        title={t.settings.maintenance.backupTitle}
        description={t.settings.maintenance.backupDesc}
        icon={DatabaseBackup}
        contentClassName={backupResult ? undefined : 'hidden'}
        actions={
          <Button type="button" size="sm" variant="outline" disabled={backupPending} onClick={onCreateBackup}>
            <DatabaseBackup className="h-3.5 w-3.5" />
            <span>{backupPending ? t.settings.maintenance.backingUp : t.settings.maintenance.backupBtn}</span>
          </Button>
        }
      >
        {backupResult && (
          <div
            data-testid="sqlite-backup-result"
            className="rounded-xl border border-[var(--app-success-border)] bg-[var(--app-success-soft)]/50 p-3.5 flex flex-wrap items-center gap-3 text-xs"
          >
            <span className="font-mono font-medium text-[var(--app-fg)] break-all">
              {t.settings.maintenance.backupResultFile.replace('{filename}', backupResult.filename)}
            </span>
            <Badge variant="neutral">
              {t.settings.maintenance.backupResultSize.replace('{size}', formatBytes(backupResult.size_bytes, locale))}
            </Badge>
            <span className="text-[var(--app-fg-muted)]">
              {t.settings.maintenance.backupResultTime.replace(
                '{time}',
                formatDateTime(backupResult.created_at, locale),
              )}
            </span>
          </div>
        )}
      </DomainCard>
    </>
  )
}
