import { useCallback, useEffect, useMemo, useState } from 'react'
import { useSearchParams } from 'react-router-dom'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Activity, AlertTriangle, Bell, RefreshCw, RotateCcw, Save, Shield, ShieldAlert, Wrench } from 'lucide-react'
import {
  api,
  ApiError,
  type ForgeProbeResponse,
  type NotifyEventType,
  type NotifyTestResponse,
  type SystemBackupResponse,
  type SystemSettings,
  type SystemSettingsResponse,
} from '@/api/client'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { AppScrollArea, EmptyState, PageHeader } from '@/components/ui/controls'
import { StickyFormSaveBar } from '@/components/ui/StickyFormSaveBar'
import { useAuthCapabilities } from '@/lib/useAuthCapabilities'
import { cn } from '@/lib/utils'
import { resolveApiErrorMessage } from '@/api/clientError'
import { getMessages } from '@/locales'
import { useUIStore } from '@/stores/uiStore'
import { SettingsDiagnosticsSection } from './SettingsDiagnosticsSection'
import { NotificationChannelsSection } from './NotificationChannelsSection'
import { ALL_NOTIFY_EVENTS, SettingsNotifySection } from './SettingsNotifySection'
import { SettingsMaintenanceSection, SettingsSecuritySection } from './SettingsSecurityMaintenanceSections'
import { UpdatesSettingsCard } from './UpdatesSettingsCard'

type SettingsSection = 'diagnostics' | 'security' | 'maintenance' | 'updates'

const VALID_SECTIONS: readonly SettingsSection[] = ['diagnostics', 'security', 'maintenance', 'updates']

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
      showToast('error', resolveApiErrorMessage(err, t.apiErrors))
    },
  })

  const probeMut = useMutation({
    mutationFn: api.probeForgeConnection,
    onSuccess: setProbeResult,
    onError: (err: Error) => showToast('error', resolveApiErrorMessage(err, t.apiErrors)),
  })

  const backupMut = useMutation({
    mutationFn: api.createSystemBackup,
    onSuccess: (res) => {
      setBackupResult(res)
      void qc.invalidateQueries({ queryKey: ['system-backups'] })
      showToast('success', t.settings.maintenance.backupCreatedToast)
    },
    onError: (err: Error) => showToast('error', resolveApiErrorMessage(err, t.apiErrors)),
  })

  const notifyTestMut = useMutation({
    mutationFn: api.sendTestNotification,
    onSuccess: setNotifyTestResult,
    onError: (err: Error) => showToast('error', resolveApiErrorMessage(err, t.apiErrors)),
  })

  function handleReset() {
    if (data) applyServerSnapshot(data)
  }

  function toggleNotifyEvent(ev: NotifyEventType) {
    if (!form) return
    const current = new Set(form.notify_events ?? [])
    if (current.has(ev)) current.delete(ev)
    else current.add(ev)
    setForm({ ...form, notify_events: normalizeEvents([...current]) })
  }

  if (!authResolved) {
    return (
      <div className="min-w-0 space-y-4 sm:space-y-6">
        <PageHeader title={t.settings.title} description={t.settings.subtitle} />
        <div className="py-12 text-center text-sm text-[var(--app-fg-muted)]">{t.settings.loading}</div>
      </div>
    )
  }

  if (!isAdmin) {
    return (
      <div className="min-w-0 space-y-4 sm:space-y-6" data-testid="settings-access-denied">
        <PageHeader title={t.settings.title} description={t.settings.subtitle} />
        <EmptyState icon={ShieldAlert} title={t.settings.accessDeniedTitle} description={t.settings.accessDeniedDesc} />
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
    <div className="min-w-0 space-y-4 sm:space-y-6">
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
              {!isDirty && (
                <>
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
              )}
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
        <>
          <div className="flex flex-col lg:flex-row gap-4 sm:gap-6 min-w-0 items-start">
            <nav
              aria-label={t.settings.navLabel}
              className="relative w-full lg:w-60 shrink-0 lg:sticky lg:top-4 rounded-xl border border-[var(--app-border)] bg-[var(--app-surface)] p-2 overflow-hidden lg:overflow-visible"
            >
              <AppScrollArea
                orientation="horizontal"
                hideScrollbar
                className="w-full lg:overflow-visible"
                viewportClassName="lg:overflow-visible"
              >
                <div className="flex flex-nowrap lg:flex-col gap-1.5 lg:gap-1 pr-6 lg:pr-0">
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
                </div>
              </AppScrollArea>
              <div
                aria-hidden="true"
                className="pointer-events-none absolute inset-y-1.5 right-1.5 w-8 bg-linear-to-l from-[var(--app-surface)] to-transparent lg:hidden"
              />
            </nav>

            <div className="flex-1 min-w-0 w-full space-y-4 sm:space-y-6">
              {activeSection === 'diagnostics' && (
                <SettingsDiagnosticsSection
                  data={data}
                  locale={locale}
                  copiedKey={copiedKey}
                  probeResult={probeResult}
                  probePending={probeMut.isPending}
                  onCopy={(key, val) => void copyText(key, val)}
                  onProbe={() => probeMut.mutate()}
                />
              )}

              {activeSection === 'security' && (
                <SettingsSecuritySection form={form} locale={locale} onChange={setForm} />
              )}

              {activeSection === 'maintenance' && (
                <SettingsMaintenanceSection
                  form={form}
                  locale={locale}
                  backupResult={backupResult}
                  backupPending={backupMut.isPending}
                  onChange={setForm}
                  onCreateBackup={() => backupMut.mutate()}
                />
              )}

              {activeSection === 'updates' && (
                <>
                  <UpdatesSettingsCard
                    updateCheckEnabled={form.update_check_enabled}
                    updateCleanupOldArtifacts={form.update_cleanup_old_artifacts}
                    updateChannel={form.update_channel}
                    onChange={(patch) => setForm({ ...form, ...patch })}
                  />
                  <SettingsNotifySection
                    form={form}
                    locale={locale}
                    secretConfigured={data.notify_webhook_secret_configured}
                    secretInput={secretInput}
                    clearSecret={clearSecret}
                    notifyTestResult={notifyTestResult}
                    notifyTestPending={notifyTestMut.isPending}
                    onChangeUrl={(url) => setForm({ ...form, notify_webhook_url: url })}
                    onChangeSecretInput={setSecretInput}
                    onChangeClearSecret={setClearSecret}
                    onToggleEvent={toggleNotifyEvent}
                    onTestNotify={() => notifyTestMut.mutate()}
                  />
                  <NotificationChannelsSection locale={locale} />
                </>
              )}
            </div>
          </div>

          <StickyFormSaveBar
            visible={isDirty}
            versionLabel={t.settings.versionBadge.replace('{version}', String(data.version))}
            statusLabel={t.settings.unsavedBadge}
            statusTone="warning"
            saveLabel={saveMut.isPending ? t.settings.saving : t.settings.save}
            resetLabel={t.settings.reset}
            saving={saveMut.isPending}
            saveDisabled={!isDirty}
            resetDisabled={!isDirty || saveMut.isPending}
            onSave={() => saveMut.mutate()}
            onReset={handleReset}
          />
        </>
      )}
    </div>
  )
}
