import { useState } from 'react'
import { useMutation, useQuery } from '@tanstack/react-query'
import { DatabaseBackup, Download, FileJson, RefreshCw } from 'lucide-react'
import { api, type SystemBackupItem, type SystemBackupResponse } from '@/api/client'
import { resolveApiErrorMessage } from '@/api/clientError'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { DomainCard } from '@/components/ui/card'
import { AppSelect, EmptyState, Input, Label, Skeleton, Switch } from '@/components/ui/controls'
import { cn, formatBytes, formatDateTime, formatDuration } from '@/lib/utils'
import { getMessages, type Locale } from '@/locales'
import { useUIStore } from '@/stores/uiStore'

type BundleWindow = '24h' | '7d' | '30d' | 'all'

function triggerJsonDownload(filename: string, payload: unknown) {
  const blob = new Blob([JSON.stringify(payload, null, 2)], { type: 'application/json' })
  const url = URL.createObjectURL(blob)
  const link = document.createElement('a')
  link.href = url
  link.download = filename
  document.body.appendChild(link)
  link.click()
  link.remove()
  URL.revokeObjectURL(url)
}

export function BackupsAndBundleSection({
  locale,
  backupResult,
  backupPending,
  onCreateBackup,
}: {
  locale: Locale
  backupResult: SystemBackupResponse | null
  backupPending: boolean
  onCreateBackup: () => void
}) {
  const showToast = useUIStore((s) => s.showToast)
  const t = getMessages(locale)
  const [verifyIntegrity, setVerifyIntegrity] = useState(false)
  const [bundleWindow, setBundleWindow] = useState<BundleWindow>('7d')
  const [bundleRepo, setBundleRepo] = useState('')

  const {
    data: backupsData,
    isLoading: loadingBackups,
    isError: backupsError,
    isFetching: fetchingBackups,
    refetch,
  } = useQuery({
    queryKey: ['system-backups', verifyIntegrity],
    queryFn: () => api.listSystemBackups(verifyIntegrity),
    refetchOnWindowFocus: false,
  })

  const bundleMut = useMutation({
    mutationFn: () =>
      api.createDiagnosticsBundle({
        window: bundleWindow,
        repo: bundleRepo.trim() || undefined,
      }),
    onSuccess: (bundle) => {
      const stamp = new Date().toISOString().replace(/[:.]/g, '-').slice(0, 19)
      triggerJsonDownload(`mergerail-diagnostics-${stamp}.json`, bundle)
      showToast('success', t.settings.maintenance.bundleDownloadedToast)
    },
    onError: (err: Error) => showToast('error', resolveApiErrorMessage(err, t.apiErrors)),
  })

  const kindLabel = (kind: SystemBackupItem['kind']) => {
    if (kind === 'manual') return t.settings.maintenance.backupKindManual
    if (kind === 'pre_update') return t.settings.maintenance.backupKindPreUpdate
    if (kind === 'pre_restore') return t.settings.maintenance.backupKindPreRestore
    return t.settings.maintenance.backupKindOther
  }

  const quickCheckMeta = (
    status: SystemBackupItem['quick_check'],
  ): { label: string; variant: 'success' | 'danger' | 'neutral' } => {
    if (status === 'ok') return { label: t.settings.maintenance.quickCheckOk, variant: 'success' }
    if (status === 'failed') return { label: t.settings.maintenance.quickCheckFailed, variant: 'danger' }
    return { label: t.settings.maintenance.quickCheckSkipped, variant: 'neutral' }
  }

  const backups = backupsData?.backups ?? []

  return (
    <>
      <DomainCard
        title={t.settings.maintenance.backupTitle}
        description={t.settings.maintenance.backupDesc}
        icon={DatabaseBackup}
        actions={
          <div className="flex flex-wrap items-center gap-2">
            <label className="inline-flex items-center gap-2 text-xs text-[var(--app-fg-muted)] cursor-pointer">
              <Switch
                checked={verifyIntegrity}
                aria-label={t.settings.maintenance.verifyIntegrity}
                onCheckedChange={setVerifyIntegrity}
              />
              <span>{t.settings.maintenance.verifyIntegrity}</span>
            </label>
            <Button type="button" size="sm" variant="outline" onClick={() => void refetch()} disabled={fetchingBackups}>
              <RefreshCw className={cn('h-3.5 w-3.5', fetchingBackups && 'animate-spin')} />
              <span>{t.settings.maintenance.refreshBackups}</span>
            </Button>
            <Button type="button" size="sm" variant="outline" disabled={backupPending} onClick={onCreateBackup}>
              <DatabaseBackup className="h-3.5 w-3.5" />
              <span>{backupPending ? t.settings.maintenance.backingUp : t.settings.maintenance.backupBtn}</span>
            </Button>
          </div>
        }
      >
        <div className="space-y-4">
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

          {backupsError && !backupsData ? (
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
          ) : loadingBackups && !backupsData ? (
            <div className="space-y-2">
              <Skeleton className="h-12 w-full rounded-xl" />
              <Skeleton className="h-12 w-full rounded-xl" />
            </div>
          ) : backups.length === 0 ? (
            <EmptyState icon={DatabaseBackup} title={t.settings.maintenance.backupsEmpty} />
          ) : (
            <ul data-testid="system-backups-list" className="space-y-2">
              {backups.map((item) => {
                const check = quickCheckMeta(item.quick_check)
                return (
                  <li
                    key={item.name}
                    className="rounded-xl border border-[var(--app-border)] bg-[var(--app-surface-muted)]/35 px-3.5 py-2.5 flex flex-wrap items-center justify-between gap-2 text-xs"
                  >
                    <div className="min-w-0 space-y-1">
                      <div className="font-mono font-medium text-[var(--app-fg)] break-all">{item.name}</div>
                      <div className="flex flex-wrap items-center gap-2 text-[11px] text-[var(--app-fg-muted)]">
                        <Badge variant="neutral" className="text-[10px]">
                          {kindLabel(item.kind)}
                        </Badge>
                        <span className="tabular-nums">{formatBytes(item.size_bytes, locale)}</span>
                        <span className="tabular-nums">
                          {t.settings.maintenance.backupAge.replace('{age}', formatDuration(item.age_sec))}
                        </span>
                      </div>
                    </div>
                    <div className="flex flex-col items-end gap-1 shrink-0">
                      <Badge variant={check.variant} dot>
                        {check.label}
                      </Badge>
                      {item.check_detail && (
                        <span className="text-[11px] text-[var(--app-danger)] break-all">{item.check_detail}</span>
                      )}
                    </div>
                  </li>
                )
              })}
            </ul>
          )}
        </div>
      </DomainCard>

      <DomainCard
        title={t.settings.maintenance.bundleTitle}
        description={t.settings.maintenance.bundleDesc}
        icon={FileJson}
      >
        <div className="grid grid-cols-1 @xl/card:grid-cols-[10rem_1fr_auto] gap-3 items-end">
          <div className="space-y-1.5">
            <Label>{t.settings.maintenance.bundleWindowLabel}</Label>
            <AppSelect
              layout="field"
              value={bundleWindow}
              ariaLabel={t.settings.maintenance.bundleWindowLabel}
              onValueChange={(v) => setBundleWindow(v as BundleWindow)}
              options={[
                { value: '24h', label: t.dashboard.window24h },
                { value: '7d', label: t.dashboard.window7d },
                { value: '30d', label: t.dashboard.window30d },
                { value: 'all', label: t.dashboard.windowAll },
              ]}
            />
          </div>
          <div className="space-y-1.5 min-w-0">
            <Label htmlFor="settings-bundle-repo">{t.settings.maintenance.bundleRepoLabel}</Label>
            <Input
              id="settings-bundle-repo"
              value={bundleRepo}
              onChange={(e) => setBundleRepo(e.target.value)}
              placeholder={t.settings.maintenance.bundleRepoPlaceholder}
            />
          </div>
          <Button
            type="button"
            variant="outline"
            disabled={bundleMut.isPending}
            onClick={() => bundleMut.mutate()}
            data-testid="download-diagnostics-bundle-btn"
          >
            <Download className="h-4 w-4" />
            <span>
              {bundleMut.isPending
                ? t.settings.maintenance.bundleDownloading
                : t.settings.maintenance.bundleDownloadBtn}
            </span>
          </Button>
        </div>
      </DomainCard>
    </>
  )
}
