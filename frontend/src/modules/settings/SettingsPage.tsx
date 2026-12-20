import { useCallback, useEffect, useMemo, useState } from 'react'
import { useSearchParams } from 'react-router-dom'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import {
  Activity,
  AlertTriangle,
  Bell,
  Check,
  Copy,
  DatabaseBackup,
  RefreshCw,
  RotateCcw,
  Save,
  Send,
  Shield,
  ShieldAlert,
  Wrench,
} from 'lucide-react'
import {
  api,
  ApiError,
  type ForgeProbeResponse,
  type NotifyEventType,
  type NotifyTestResponse,
  type SystemBackupResponse,
  type SystemLogLevel,
  type SystemSettings,
  type SystemSettingsResponse,
  type UserRole,
} from '@/api/client'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { AppCheckbox } from '@/components/ui/checkbox'
import { DomainCard } from '@/components/ui/card'
import { AppSelect, EmptyState, Input, Label, PageHeader, Switch } from '@/components/ui/controls'
import { useAuthCapabilities } from '@/lib/useAuthCapabilities'
import { cn, formatBytes, formatDateTime } from '@/lib/utils'
import { getMessages } from '@/locales'
import { useUIStore } from '@/stores/uiStore'
import { UpdatesSettingsCard } from './UpdatesSettingsCard'

type SettingsSection = 'diagnostics' | 'security' | 'maintenance' | 'updates'

const VALID_SECTIONS: readonly SettingsSection[] = ['diagnostics', 'security', 'maintenance', 'updates']

const ALL_NOTIFY_EVENTS: readonly NotifyEventType[] = [
  'pr_ejected',
  'batch_fallback',
  'webhook_signature_error',
  'update_available',
]

function parseSection(raw: string | null): SettingsSection {
  if (raw && (VALID_SECTIONS as readonly string[]).includes(raw)) {
    return raw as SettingsSection
  }
  return 'diagnostics'
}

function normalizeEvents(events: readonly NotifyEventType[]): NotifyEventType[] {
  const seen = new Set<NotifyEventType>()
  const out: NotifyEventType[] = []
  for (const ev of ALL_NOTIFY_EVENTS) {
    if (events.includes(ev) && !seen.has(ev)) {
      seen.add(ev)
      out.push(ev)
    }
  }
  return out
}

export function SettingsPage() {
  const { locale, showToast } = useUIStore()
  const t = getMessages(locale)
  const qc = useQueryClient()
  const { auth, isAdmin } = useAuthCapabilities()
  const authResolved = auth !== undefined
  const [searchParams, setSearchParams] = useSearchParams()
  const activeSection = parseSection(searchParams.get('section'))

  const { data, isLoading, refetch } = useQuery({
    queryKey: ['system-settings'],
    queryFn: api.getSystemSettings,
    enabled: authResolved && isAdmin,
    refetchOnWindowFocus: false,
    refetchOnReconnect: false,
  })

  const [syncedData, setSyncedData] = useState<SystemSettingsResponse | null>(null)
  const [form, setForm] = useState<SystemSettings | null>(null)
  const [secretInput, setSecretInput] = useState('')
  const [clearSecret, setClearSecret] = useState(false)
  const [conflictDetected, setConflictDetected] = useState(false)
  const [copiedKey, setCopiedKey] = useState<string | null>(null)
  const [probeResult, setProbeResult] = useState<ForgeProbeResponse | null>(null)
  const [backupResult, setBackupResult] = useState<SystemBackupResponse | null>(null)
  const [notifyTestResult, setNotifyTestResult] = useState<NotifyTestResponse | null>(null)

  const applyServerSnapshot = useCallback((next: SystemSettingsResponse) => {
    setSyncedData(next)
    setForm({ ...next.settings, notify_events: normalizeEvents(next.settings.notify_events ?? []) })
    setSecretInput('')
    setClearSecret(false)
    setConflictDetected(false)
  }, [])

  const isDirty = useMemo(() => {
    if (!form || !syncedData) return false
    if (secretInput.trim() !== '' || clearSecret) return true
    const currentNorm = { ...form, notify_events: normalizeEvents(form.notify_events ?? []) }
    const baseNorm = { ...syncedData.settings, notify_events: normalizeEvents(syncedData.settings.notify_events ?? []) }
    return JSON.stringify(currentNorm) !== JSON.stringify(baseNorm)
  }, [form, syncedData, secretInput, clearSecret])

  useEffect(() => {
    if (!data || data === syncedData) return
    if (!syncedData || !isDirty) {
      applyServerSnapshot(data)
    }
  }, [data, syncedData, isDirty, applyServerSnapshot])

  const hasRemoteUpdate = useMemo(() => {
    if (!syncedData || !data || !isDirty) return false
    return JSON.stringify(data) !== JSON.stringify(syncedData)
  }, [data, syncedData, isDirty])

  function handleSectionChange(next: SettingsSection) {
    setSearchParams(
      (prev) => {
        const params = new URLSearchParams(prev)
        if (next === 'diagnostics') params.delete('section')
        else params.set('section', next)
        return params
      },
      { replace: true },
    )
  }

  async function copyText(key: string, value: string) {
    if (!navigator.clipboard || typeof navigator.clipboard.writeText !== 'function') {
      showToast('error', t.status.clipboardUnavailable)
      return
    }
    try {
      await navigator.clipboard.writeText(value)
      setCopiedKey(key)
      showToast('success', t.status.copied)
      window.setTimeout(() => setCopiedKey((cur) => (cur === key ? null : cur)), 1800)
    } catch {
      showToast('error', t.status.clipboardUnavailable)
    }
  }

  const saveMut = useMutation({
    mutationFn: async () => {
      if (!form || !data) throw new Error('settings not loaded')
      return api.updateSystemSettings({
        expected_version: (syncedData ?? data).version,
        clear_notify_webhook_secret: clearSecret,
        settings: {
          ...form,
          notify_events: normalizeEvents(form.notify_events ?? []),
          notify_webhook_secret: clearSecret ? '' : secretInput.trim() || undefined,
        },
      })
    },
    onSuccess: (updated: SystemSettingsResponse) => {
      applyServerSnapshot(updated)
      qc.setQueryData(['system-settings'], updated)
      void qc.invalidateQueries({ queryKey: ['system-update'] })
      void qc.invalidateQueries({ queryKey: ['auth'] })
      showToast('success', t.settings.savedToast)
    },
    onError: (err: Error) => {
      if (err instanceof ApiError && err.status === 409) {
        setConflictDetected(true)
      }
      showToast('error', err.message)
    },
  })

  const probeMut = useMutation({
    mutationFn: api.probeForgeConnection,
    onSuccess: (res) => {
      setProbeResult(res)
    },
    onError: (err: Error) => showToast('error', err.message),
  })

  const backupMut = useMutation({
    mutationFn: api.createSystemBackup,
    onSuccess: (res) => {
      setBackupResult(res)
      showToast('success', t.settings.maintenance.backupCreatedToast)
    },
    onError: (err: Error) => showToast('error', err.message),
  })

  const notifyTestMut = useMutation({
    mutationFn: api.sendTestNotification,
    onSuccess: (res) => {
      setNotifyTestResult(res)
    },
    onError: (err: Error) => showToast('error', err.message),
  })

  function handleReset() {
    if (data) applyServerSnapshot(data)
  }

  function toggleNotifyEvent(ev: NotifyEventType) {
    if (!form) return
    const current = new Set(form.notify_events ?? [])
    if (current.has(ev)) current.delete(ev)
    else current.add(ev)
    setForm({
      ...form,
      notify_events: normalizeEvents([...current]),
    })
  }

  if (!authResolved) {
    return (
      <div className="min-w-0 space-y-6">
        <PageHeader title={t.settings.title} description={t.settings.subtitle} />
        <div className="py-12 text-center text-sm text-[var(--app-fg-muted)]">{t.settings.loading}</div>
      </div>
    )
  }

  if (!isAdmin) {
    return (
      <div className="min-w-0 space-y-6" data-testid="settings-access-denied">
        <PageHeader title={t.settings.title} description={t.settings.subtitle} />
        <EmptyState
          icon={ShieldAlert}
          title={t.settings.accessDeniedTitle}
          description={t.settings.accessDeniedDesc}
        />
      </div>
    )
  }

  const navItems: { id: SettingsSection; label: string; icon: typeof Activity }[] = [
    { id: 'diagnostics', label: t.settings.sections.diagnostics, icon: Activity },
    { id: 'security', label: t.settings.sections.security, icon: Shield },
    { id: 'maintenance', label: t.settings.sections.maintenance, icon: Wrench },
    { id: 'updates', label: t.settings.sections.updates, icon: Bell },
  ]

  return (
    <div className="min-w-0 space-y-6">
      <PageHeader
        title={t.settings.title}
        description={t.settings.subtitle}
        actions={
          data && (
            <>
              <Badge variant="neutral" className="font-mono" data-testid="settings-version-badge">
                {t.settings.versionBadge.replace('{version}', String(data.version))}
              </Badge>
              {isDirty && (
                <Badge variant="warning" dot data-testid="settings-dirty-badge">
                  {t.settings.unsavedBadge}
                </Badge>
              )}
              <Button
                type="button"
                variant="outline"
                size="sm"
                disabled={!isDirty || saveMut.isPending}
                onClick={handleReset}
              >
                <RotateCcw className="h-3.5 w-3.5" />
                <span>{t.settings.reset}</span>
              </Button>
              <Button
                type="button"
                size="sm"
                disabled={!isDirty || saveMut.isPending}
                onClick={() => saveMut.mutate()}
              >
                <Save className="h-3.5 w-3.5" />
                <span>{saveMut.isPending ? t.settings.saving : t.settings.save}</span>
              </Button>
            </>
          )
        }
      />

      {conflictDetected && (
        <div
          role="alert"
          data-testid="settings-conflict-banner"
          className="rounded-xl border border-[var(--app-warning-border)] bg-[var(--app-warning-soft)] px-4 py-3.5 flex flex-wrap items-center justify-between gap-3"
        >
          <div className="flex items-start gap-2.5 min-w-0">
            <AlertTriangle className="h-4.5 w-4.5 text-[var(--app-warning)] shrink-0 mt-0.5" />
            <div className="min-w-0 space-y-0.5">
              <div className="text-sm font-semibold text-[var(--app-fg)]">{t.settings.conflictTitle}</div>
              <p className="text-xs text-[var(--app-fg-muted)]">{t.settings.conflictDesc}</p>
            </div>
          </div>
          <Button
            type="button"
            size="sm"
            variant="outline"
            onClick={() => {
              setConflictDetected(false)
              void refetch().then((res) => {
                if (res.data) applyServerSnapshot(res.data)
              })
            }}
          >
            <RefreshCw className="h-3.5 w-3.5" />
            <span>{t.settings.reloadLatest}</span>
          </Button>
        </div>
      )}

      {!conflictDetected && hasRemoteUpdate && data && (
        <div
          role="alert"
          data-testid="settings-remote-update-banner"
          className="rounded-xl border border-[var(--app-warning-border)] bg-[var(--app-warning-soft)] px-4 py-3 flex flex-wrap items-center justify-between gap-3"
        >
          <div className="flex items-start gap-2.5 min-w-0">
            <AlertTriangle className="h-4.5 w-4.5 text-[var(--app-warning)] shrink-0 mt-0.5" />
            <div className="min-w-0 space-y-0.5">
              <div className="text-sm font-semibold text-[var(--app-fg)]">{t.settings.remoteUpdateTitle}</div>
              <p className="text-xs text-[var(--app-fg-muted)]">{t.settings.remoteUpdateDesc}</p>
            </div>
          </div>
          <Button type="button" size="sm" variant="outline" onClick={() => applyServerSnapshot(data)}>
            <RefreshCw className="h-3.5 w-3.5" />
            <span>{t.settings.reloadLatest}</span>
          </Button>
        </div>
      )}

      {isLoading || !data || !form ? (
        <div className="py-12 text-center text-sm text-[var(--app-fg-muted)]">{t.settings.loading}</div>
      ) : (
        <div className="flex flex-col lg:flex-row gap-6 min-w-0 items-start">
          {/* Responsive Section Navigation (horizontal scroll chips on mobile/tablet, sticky left rail on desktop) */}
          <nav
            aria-label={t.settings.navLabel}
            className="w-full lg:w-60 shrink-0 lg:sticky lg:top-4 rounded-xl border border-[var(--app-border)] bg-[var(--app-surface)] p-2 flex flex-nowrap overflow-x-auto [scrollbar-width:none] [&::-webkit-scrollbar]:hidden lg:overflow-visible lg:flex-col gap-1.5 lg:gap-1"
          >
            {navItems.map((item) => {
              const Icon = item.icon
              const active = activeSection === item.id
              return (
                <button
                  key={item.id}
                  type="button"
                  data-section={item.id}
                  aria-current={active ? 'page' : undefined}
                  onClick={() => handleSectionChange(item.id)}
                  className={cn(
                    'flex items-center gap-2 lg:gap-2.5 rounded-lg px-3 py-2 text-xs sm:text-sm font-medium transition-colors cursor-pointer text-left shrink-0 whitespace-nowrap lg:shrink lg:min-w-0 lg:w-full',
                    active
                      ? 'bg-[var(--app-primary-soft)] text-[var(--app-primary-text)] border border-[var(--app-primary-border)]'
                      : 'text-[var(--app-fg-muted)] hover:text-[var(--app-fg)] hover:bg-[var(--app-surface-muted)] border border-transparent',
                  )}
                >
                  <Icon className="h-4 w-4 shrink-0" />
                  <span className="whitespace-nowrap lg:truncate">{item.label}</span>
                </button>
              )
            })}
          </nav>

          {/* Right Workspace Pane */}
          <div className="flex-1 min-w-0 w-full space-y-6">
            {activeSection === 'diagnostics' && (
              <>
                <DomainCard
                  title={t.settings.diagnostics.endpointsTitle}
                  description={t.settings.sections.diagnosticsDesc}
                  icon={Activity}
                >
                  <div className="space-y-4">
                    <div className="space-y-1.5">
                      <Label>{t.settings.diagnostics.webhookUrl}</Label>
                      <div className="flex items-center gap-2 min-w-0">
                        <Input readOnly value={data.webhook_url} className="font-mono text-xs" />
                        <Button
                          type="button"
                          variant="outline"
                          size="icon"
                          aria-label={t.settings.copyValue}
                          onClick={() => void copyText('webhook', data.webhook_url)}
                        >
                          {copiedKey === 'webhook' ? <Check className="h-4 w-4" /> : <Copy className="h-4 w-4" />}
                        </Button>
                      </div>
                    </div>
                    <div className="space-y-1.5">
                      <Label>{t.settings.diagnostics.oauthCallbackUrl}</Label>
                      <div className="flex items-center gap-2 min-w-0">
                        <Input readOnly value={data.oauth_callback_url} className="font-mono text-xs" />
                        <Button
                          type="button"
                          variant="outline"
                          size="icon"
                          aria-label={t.settings.copyValue}
                          onClick={() => void copyText('oauth', data.oauth_callback_url)}
                        >
                          {copiedKey === 'oauth' ? <Check className="h-4 w-4" /> : <Copy className="h-4 w-4" />}
                        </Button>
                      </div>
                    </div>
                  </div>
                </DomainCard>

                <DomainCard title={t.settings.diagnostics.runtimeTitle}>
                  <dl className="grid grid-cols-1 sm:grid-cols-2 gap-4 text-sm min-w-0">
                    <div className="rounded-xl border border-[var(--app-border)] bg-[var(--app-surface-muted)]/40 p-3.5 min-w-0">
                      <dt className="text-xs text-[var(--app-fg-muted)]">{t.settings.diagnostics.forgeType}</dt>
                      <dd className="mt-1 font-mono font-medium text-[var(--app-fg)] break-all">{data.forge_type}</dd>
                    </div>
                    <div className="rounded-xl border border-[var(--app-border)] bg-[var(--app-surface-muted)]/40 p-3.5 min-w-0">
                      <dt className="text-xs text-[var(--app-fg-muted)]">{t.settings.diagnostics.authMode}</dt>
                      <dd className="mt-1 font-medium text-[var(--app-fg)]">
                        {t.settings.diagnostics.authModes[data.auth_mode]}
                      </dd>
                    </div>
                    <div className="rounded-xl border border-[var(--app-border)] bg-[var(--app-surface-muted)]/40 p-3.5 min-w-0 sm:col-span-2">
                      <dt className="text-xs text-[var(--app-fg-muted)]">{t.settings.diagnostics.forgeUrl}</dt>
                      <dd className="mt-1 font-mono text-xs text-[var(--app-fg)] break-all">{data.forge_url}</dd>
                    </div>
                    <div className="rounded-xl border border-[var(--app-border)] bg-[var(--app-surface-muted)]/40 p-3.5 min-w-0 sm:col-span-2">
                      <dt className="text-xs text-[var(--app-fg-muted)]">{t.settings.diagnostics.sqlitePath}</dt>
                      <dd className="mt-1 font-mono text-xs text-[var(--app-fg)] break-all">{data.sqlite_path}</dd>
                    </div>
                    <div className="rounded-xl border border-[var(--app-border)] bg-[var(--app-surface-muted)]/40 p-3.5 min-w-0 sm:col-span-2">
                      <dt className="text-xs text-[var(--app-fg-muted)]">{t.settings.diagnostics.envPrStatusRepos}</dt>
                      <dd className="mt-1.5 flex flex-wrap gap-1.5">
                        {data.env_pr_status_repos.length === 0 ? (
                          <span className="text-xs text-[var(--app-fg-muted)]">
                            {t.settings.diagnostics.envPrStatusReposNone}
                          </span>
                        ) : (
                          data.env_pr_status_repos.map((r) => (
                            <Badge key={r} variant="neutral" className="font-mono">
                              {r}
                            </Badge>
                          ))
                        )}
                      </dd>
                    </div>
                  </dl>
                </DomainCard>

                <DomainCard
                  title={t.settings.diagnostics.probeTitle}
                  description={t.settings.diagnostics.probeDesc}
                  actions={
                    <Button
                      type="button"
                      size="sm"
                      variant="outline"
                      disabled={probeMut.isPending}
                      onClick={() => probeMut.mutate()}
                    >
                      <Activity className="h-3.5 w-3.5" />
                      <span>{probeMut.isPending ? t.settings.diagnostics.probing : t.settings.diagnostics.probeBtn}</span>
                    </Button>
                  }
                >
                  {probeResult && (
                    <div
                      data-testid="forge-probe-result"
                      className="rounded-xl border border-[var(--app-border)] bg-[var(--app-surface-muted)]/40 p-3.5 flex flex-wrap items-center gap-2.5 text-xs"
                    >
                      <Badge variant={probeResult.ok ? 'success' : 'danger'} dot>
                        {probeResult.ok ? t.settings.diagnostics.probeOk : t.settings.diagnostics.probeFail}
                      </Badge>
                      <Badge variant="neutral" className="font-mono">
                        {t.settings.diagnostics.probeLatency.replace('{ms}', String(probeResult.latency_ms))}
                      </Badge>
                      {probeResult.bot_login && (
                        <Badge variant="info" className="font-mono">
                          {t.settings.diagnostics.probeBot.replace('{login}', probeResult.bot_login)}
                        </Badge>
                      )}
                      {probeResult.message && !probeResult.ok && (
                        <span className="text-[var(--app-danger)] break-all">{probeResult.message}</span>
                      )}
                    </div>
                  )}
                </DomainCard>
              </>
            )}

            {activeSection === 'security' && (
              <DomainCard
                title={t.settings.sections.security}
                description={t.settings.sections.securityDesc}
                icon={Shield}
              >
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
                        onChange={(e) => setForm({ ...form, access_token_ttl_min: Number(e.target.value) })}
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
                        onChange={(e) => setForm({ ...form, refresh_token_ttl_days: Number(e.target.value) })}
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
                        onChange={(e) => setForm({ ...form, cli_refresh_token_ttl_days: Number(e.target.value) })}
                      />
                    </div>
                    <div className="space-y-1.5">
                      <Label>{t.settings.security.defaultOAuthRole}</Label>
                      <AppSelect
                        value={form.default_oauth_role}
                        ariaLabel={t.settings.security.defaultOAuthRole}
                        onValueChange={(v) => setForm({ ...form, default_oauth_role: v as UserRole })}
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
                      <div className="text-sm font-medium text-[var(--app-fg)]">
                        {t.settings.security.webauthnEnabled}
                      </div>
                      <p className="text-xs text-[var(--app-fg-muted)] leading-relaxed">
                        {t.settings.security.webauthnHint}
                      </p>
                    </div>
                    <Switch
                      checked={form.webauthn_enabled}
                      aria-label={t.settings.security.webauthnEnabled}
                      onCheckedChange={(v) => setForm({ ...form, webauthn_enabled: v })}
                    />
                  </div>
                </div>
              </DomainCard>
            )}

            {activeSection === 'maintenance' && (
              <>
                <DomainCard
                  title={t.settings.sections.maintenance}
                  description={t.settings.sections.maintenanceDesc}
                  icon={Wrench}
                >
                  <div className="grid grid-cols-1 sm:grid-cols-2 gap-4 min-w-0">
                    <div className="space-y-1.5 sm:col-span-2">
                      <Label>{t.settings.maintenance.logLevel}</Label>
                      <AppSelect
                        value={form.log_level}
                        ariaLabel={t.settings.maintenance.logLevel}
                        onValueChange={(v) => setForm({ ...form, log_level: v as SystemLogLevel })}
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
                        onChange={(e) => setForm({ ...form, webhook_retention_days: Number(e.target.value) })}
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
                        onChange={(e) => setForm({ ...form, audit_retention_days: Number(e.target.value) })}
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
                        onChange={(e) => setForm({ ...form, security_audit_retention_days: Number(e.target.value) })}
                      />
                    </div>
                  </div>
                </DomainCard>

                <DomainCard
                  title={t.settings.maintenance.backupTitle}
                  description={t.settings.maintenance.backupDesc}
                  icon={DatabaseBackup}
                  actions={
                    <Button
                      type="button"
                      size="sm"
                      variant="outline"
                      disabled={backupMut.isPending}
                      onClick={() => backupMut.mutate()}
                    >
                      <DatabaseBackup className="h-3.5 w-3.5" />
                      <span>
                        {backupMut.isPending ? t.settings.maintenance.backingUp : t.settings.maintenance.backupBtn}
                      </span>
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
                        {t.settings.maintenance.backupResultSize.replace(
                          '{size}',
                          formatBytes(backupResult.size_bytes, locale),
                        )}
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
            )}

            {activeSection === 'updates' && (
              <>
                <UpdatesSettingsCard
                  updateCheckEnabled={form.update_check_enabled}
                  updateCleanupOldArtifacts={form.update_cleanup_old_artifacts}
                  updateChannel={form.update_channel}
                  onChange={(patch) => setForm({ ...form, ...patch })}
                />

                <DomainCard
                  title={t.settings.updates.notifyTitle}
                  description={t.settings.updates.notifyDesc}
                  actions={
                    <Button
                      type="button"
                      size="sm"
                      variant="outline"
                      disabled={notifyTestMut.isPending}
                      onClick={() => notifyTestMut.mutate()}
                    >
                      <Send className="h-3.5 w-3.5" />
                      <span>{notifyTestMut.isPending ? t.settings.updates.testing : t.settings.updates.testBtn}</span>
                    </Button>
                  }
                >
                  <div className="space-y-4">
                    <div className="space-y-1.5">
                      <Label htmlFor="settings-notify-url">{t.settings.updates.notifyUrl}</Label>
                      <Input
                        id="settings-notify-url"
                        type="url"
                        value={form.notify_webhook_url}
                        placeholder={t.settings.updates.notifyUrlPlaceholder}
                        onChange={(e) => setForm({ ...form, notify_webhook_url: e.target.value })}
                      />
                    </div>

                    <div className="space-y-2">
                      <div className="flex flex-wrap items-center justify-between gap-2">
                        <Label htmlFor="settings-notify-secret">{t.settings.updates.notifySecret}</Label>
                        <Badge
                          variant={data.notify_webhook_secret_configured ? 'success' : 'neutral'}
                          data-testid="notify-secret-status"
                        >
                          {data.notify_webhook_secret_configured
                            ? t.settings.updates.notifySecretConfigured
                            : t.settings.updates.notifySecretNotConfigured}
                        </Badge>
                      </div>
                      <Input
                        id="settings-notify-secret"
                        type="password"
                        autoComplete="new-password"
                        disabled={clearSecret}
                        value={secretInput}
                        placeholder={t.settings.updates.notifySecretPlaceholder}
                        onChange={(e) => setSecretInput(e.target.value)}
                      />
                      <p className="text-xs text-[var(--app-fg-muted)]">{t.settings.updates.notifySecretHint}</p>
                      {data.notify_webhook_secret_configured && (
                        <label className="inline-flex items-center gap-2 text-xs text-[var(--app-fg-muted)] cursor-pointer select-none pt-1">
                          <AppCheckbox
                            checked={clearSecret}
                            ariaLabel={t.settings.updates.clearSecretLabel}
                            onCheckedChange={(next) => {
                              setClearSecret(next)
                              if (next) setSecretInput('')
                            }}
                          />
                          <span>{t.settings.updates.clearSecretLabel}</span>
                        </label>
                      )}
                    </div>

                    <div className="space-y-2">
                      <Label>{t.settings.updates.notifyEventsLabel}</Label>
                      <div className="grid grid-cols-1 sm:grid-cols-2 gap-2.5">
                        {ALL_NOTIFY_EVENTS.map((ev) => {
                          const checked = (form.notify_events ?? []).includes(ev)
                          return (
                            <label
                              key={ev}
                              className="flex items-center gap-2.5 rounded-xl border border-[var(--app-border)] bg-[var(--app-surface-muted)]/35 px-3 py-2.5 text-xs sm:text-sm text-[var(--app-fg)] cursor-pointer select-none"
                            >
                              <AppCheckbox
                                checked={checked}
                                ariaLabel={t.settings.updates.events[ev]}
                                onCheckedChange={() => toggleNotifyEvent(ev)}
                              />
                              <span className="min-w-0 truncate">{t.settings.updates.events[ev]}</span>
                            </label>
                          )
                        })}
                      </div>
                    </div>

                    <p className="text-xs text-[var(--app-fg-faint)]">{t.settings.updates.testSaveFirstHint}</p>

                    {notifyTestResult && (
                      <div
                        data-testid="notify-test-result"
                        className="rounded-xl border border-[var(--app-border)] bg-[var(--app-surface-muted)]/40 p-3.5 flex flex-wrap items-center gap-2.5 text-xs"
                      >
                        <Badge variant={notifyTestResult.ok ? 'success' : 'danger'} dot>
                          {(notifyTestResult.ok ? t.settings.updates.testOk : t.settings.updates.testFail)
                            .replace('{status}', String(notifyTestResult.status_code))
                            .replace('{ms}', String(notifyTestResult.latency_ms))}
                        </Badge>
                        {notifyTestResult.error && (
                          <span className="text-[var(--app-danger)] break-all">
                            {t.settings.updates.testErrorPrefix.replace('{error}', notifyTestResult.error)}
                          </span>
                        )}
                      </div>
                    )}
                  </div>
                </DomainCard>
              </>
            )}
          </div>
        </div>
      )}
    </div>
  )
}
