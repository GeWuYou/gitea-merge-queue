import { useEffect, useMemo, useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import {
  AlertTriangle,
  ArrowUpCircle,
  Check,
  CheckCircle2,
  Copy,
  ExternalLink,
  Loader2,
  RefreshCw,
  RotateCcw,
  ShieldAlert,
  ShieldCheck,
  Sparkles,
} from 'lucide-react'
import { api, type UpdateOperationState } from '@/api/client'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/controls'
import { formatRelativeTime, shortSha } from '@/lib/utils'
import { useAuthCapabilities } from '@/lib/useAuthCapabilities'
import { getMessages } from '@/locales'
import { useUIStore } from '@/stores/uiStore'

function normalizeVer(v?: string): string {
  return (v ?? '').trim().replace(/^v/, '')
}

function isRunningState(state?: UpdateOperationState): boolean {
  return state === 'backing_up' || state === 'pulling' || state === 'recreating' || state === 'verifying'
}

const STAGES: { key: UpdateOperationState; labelKey: 'backing_up' | 'pulling' | 'recreating' | 'verifying' }[] = [
  { key: 'backing_up', labelKey: 'backing_up' },
  { key: 'pulling', labelKey: 'pulling' },
  { key: 'recreating', labelKey: 'recreating' },
  { key: 'verifying', labelKey: 'verifying' },
]

export function UpdateDialog() {
  const { locale, updateModalOpen, setUpdateModalOpen, showToast } = useUIStore()
  const t = getMessages(locale)
  const qc = useQueryClient()
  const { can } = useAuthCapabilities()
  const canUpdateSystem = can('system.update')

  const [forceWhenBusy, setForceWhenBusy] = useState(false)
  const [copied, setCopied] = useState(false)
  const [watchingTarget, setWatchingTarget] = useState<string | null>(null)
  const [reconnecting, setReconnecting] = useState(false)
  const [upgradedReady, setUpgradedReady] = useState(false)

  const { data: info, isLoading } = useQuery({
    queryKey: ['system-update'],
    queryFn: api.getSystemUpdate,
    enabled: updateModalOpen,
    refetchInterval: updateModalOpen && !watchingTarget ? 30000 : false,
  })

  const checkMut = useMutation({
    mutationFn: api.checkSystemUpdate,
    onSuccess: (next) => {
      qc.setQueryData(['system-update'], next)
      showToast('info', next.update_available ? `${t.update.updateAvailable}: ${next.latest_tag}` : t.update.upToDate)
    },
    onError: (e: Error) => showToast('error', e.message),
  })

  const applyMut = useMutation({
    mutationFn: () =>
      api.applySystemUpdate({
        target_version: info?.latest_version,
        force_when_busy: forceWhenBusy,
      }),
    onSuccess: (op) => {
      setWatchingTarget(op.target_version)
      setUpgradedReady(false)
      setReconnecting(false)
      void qc.invalidateQueries({ queryKey: ['system-update'] })
    },
    onError: (e: Error) => showToast('error', e.message),
  })

  const activeOp = info?.operation
  const operationRunning = Boolean(watchingTarget) || isRunningState(activeOp?.state)

  // Poll status & probe /api/v1/health while container restarts gracefully.
  useEffect(() => {
    if (!updateModalOpen || !operationRunning) return
    let cancelled = false
    const targetNorm = normalizeVer(watchingTarget ?? activeOp?.target_version ?? info?.latest_version)

    const tick = async () => {
      try {
        const st = await api.getSystemUpdateStatus()
        if (cancelled) return
        setReconnecting(false)
        qc.setQueryData(['system-update'], (prev: typeof info) => (prev ? { ...prev, operation: st } : prev))
        if (st.state === 'succeeded') {
          setUpgradedReady(true)
          setWatchingTarget(null)
          return
        }
        if (st.state === 'rolled_back' || st.state === 'failed') {
          setWatchingTarget(null)
          return
        }
      } catch {
        if (!cancelled) setReconnecting(true)
      }

      // Also probe lightweight /api/v1/health directly to detect instant arrival of the new version.
      if (targetNorm) {
        try {
          const health = await api.getHealth()
          if (!cancelled && health.status === 'ok' && normalizeVer(health.version) === targetNorm) {
            setReconnecting(false)
            setUpgradedReady(true)
            setWatchingTarget(null)
            void qc.invalidateQueries({ queryKey: ['system-update'] })
            void qc.invalidateQueries({ queryKey: ['overview'] })
          }
        } catch {
          if (!cancelled) setReconnecting(true)
        }
      }
    }

    const id = window.setInterval(() => {
      void tick()
    }, 1500)
    return () => {
      cancelled = true
      window.clearInterval(id)
    }
  }, [updateModalOpen, operationRunning, watchingTarget, activeOp?.target_version, info?.latest_version, qc])

  const manualCommand = useMemo(() => {
    const tag = info?.latest_tag || 'latest'
    return `docker compose pull && docker compose up -d  # target ${tag}`
  }, [info?.latest_tag])

  const noteLines = useMemo(() => {
    return (info?.release_notes ?? '')
      .split('\n')
      .map((line) => line.trim())
      .filter(Boolean)
      .slice(0, 30)
  }, [info?.release_notes])

  async function handleCopy() {
    try {
      await navigator.clipboard.writeText(manualCommand)
      setCopied(true)
      showToast('success', t.status.copied)
      window.setTimeout(() => setCopied(false), 2000)
    } catch {
      showToast('error', t.status.clipboardUnavailable)
    }
  }

  const currentStageIdx = STAGES.findIndex((s) => s.key === activeOp?.state)

  return (
    <Dialog open={updateModalOpen} onOpenChange={setUpdateModalOpen}>
      <DialogContent className="w-[min(94vw,40rem)]">
        <DialogHeader>
          <div className="flex items-center gap-2.5">
            <span className="inline-flex h-9 w-9 items-center justify-center rounded-xl bg-[var(--app-primary-soft)] text-[var(--app-primary-text)] border border-[var(--app-primary-border)]">
              <Sparkles className="h-4 w-4" />
            </span>
            <div>
              <DialogTitle>{t.update.title}</DialogTitle>
              <DialogDescription className="text-xs mt-0.5">{t.update.subtitle}</DialogDescription>
            </div>
          </div>
        </DialogHeader>

        <div className="mt-5 space-y-4">
          {/* Version summary grid */}
          <div className="grid grid-cols-2 sm:grid-cols-4 gap-3">
            <div className="rounded-xl border border-[var(--app-border)] bg-[var(--app-surface-muted)]/60 p-3">
              <div className="text-xs text-[var(--app-fg-muted)]">{t.update.currentVersion}</div>
              <div className="text-sm font-semibold font-mono mt-1 text-[var(--app-fg)]">
                {info?.current_version || '—'}
              </div>
            </div>
            <div className="rounded-xl border border-[var(--app-border)] bg-[var(--app-surface-muted)]/60 p-3">
              <div className="text-xs text-[var(--app-fg-muted)]">{t.update.latestVersion}</div>
              <div className="text-sm font-semibold font-mono mt-1 flex items-center gap-1.5">
                <span>{info?.latest_tag || '—'}</span>
                {info?.update_available && <Badge variant="primary">{t.update.newBadge}</Badge>}
              </div>
            </div>
            <div className="rounded-xl border border-[var(--app-border)] bg-[var(--app-surface-muted)]/60 p-3">
              <div className="text-xs text-[var(--app-fg-muted)]">{t.update.commit}</div>
              <div className="text-sm font-mono mt-1 text-[var(--app-fg)]">
                {info?.git_commit && info.git_commit !== 'unknown' ? shortSha(info.git_commit) : '—'}
              </div>
            </div>
            <div className="rounded-xl border border-[var(--app-border)] bg-[var(--app-surface-muted)]/60 p-3">
              <div className="text-xs text-[var(--app-fg-muted)]">{t.update.channel}</div>
              <div className="text-sm font-medium mt-1 text-[var(--app-fg)]">
                {info?.channel === 'beta'
                  ? t.update.channelBeta
                  : info?.channel && info.channel !== 'stable'
                    ? info.channel
                    : t.update.channelStable}
              </div>
            </div>
          </div>

          {/* Status strip */}
          <div className="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-[var(--app-border)] bg-[var(--app-surface)] px-4 py-3">
            <div className="flex flex-wrap items-center gap-2">
              {isLoading ? (
                <Badge variant="neutral">{t.update.checking}</Badge>
              ) : info?.update_available ? (
                <Badge variant="primary" dot pulse>
                  {t.update.updateAvailable}: {info.latest_tag}
                </Badge>
              ) : (
                <Badge variant="success" dot>
                  {t.update.upToDate}
                </Badge>
              )}
              {info?.latest_tag && (
                <Badge variant={info.manifest_verified ? 'success' : 'warning'}>
                  {info.manifest_verified ? (
                    <>
                      <ShieldCheck className="h-3.5 w-3.5" />
                      {t.update.verifiedManifest}
                    </>
                  ) : (
                    <>
                      <ShieldAlert className="h-3.5 w-3.5" />
                      {t.update.unverifiedManifest}
                    </>
                  )}
                </Badge>
              )}
            </div>
            <div className="flex items-center gap-2">
              {info?.last_checked_at && (
                <span className="text-xs text-[var(--app-fg-faint)]">
                  {t.update.checkedAt} {formatRelativeTime(info.last_checked_at, locale)}
                </span>
              )}
              {canUpdateSystem && (
                <Button
                  size="sm"
                  variant="outline"
                  onClick={() => checkMut.mutate()}
                  disabled={checkMut.isPending || operationRunning}
                >
                  <RefreshCw className={`h-3.5 w-3.5 ${checkMut.isPending ? 'animate-spin' : ''}`} />
                  <span>{t.update.checkNow}</span>
                </Button>
              )}
            </div>
          </div>

          {info?.check_error && (
            <div className="rounded-xl border border-[var(--app-warning-border)] bg-[var(--app-warning-soft)] px-4 py-3 text-xs text-[var(--app-warning)]">
              {info.check_error}
            </div>
          )}

          {/* Live progress when self-update is active */}
          {(operationRunning || upgradedReady || activeOp?.state === 'rolled_back' || activeOp?.state === 'failed') && (
            <div className="rounded-xl border border-[var(--app-primary-border)] bg-[var(--app-primary-soft)]/60 p-4 space-y-3">
              <div className="flex items-center justify-between gap-2">
                <span className="text-sm font-semibold text-[var(--app-fg)] flex items-center gap-2">
                  {upgradedReady ? (
                    <CheckCircle2 className="h-4 w-4 text-[var(--app-success)]" />
                  ) : activeOp?.state === 'rolled_back' ? (
                    <RotateCcw className="h-4 w-4 text-[var(--app-warning)]" />
                  ) : activeOp?.state === 'failed' ? (
                    <AlertTriangle className="h-4 w-4 text-[var(--app-danger)]" />
                  ) : (
                    <Loader2 className="h-4 w-4 animate-spin text-[var(--app-primary)]" />
                  )}
                  <span>{t.update.progressTitle}</span>
                </span>
                <span className="text-xs font-mono text-[var(--app-fg-muted)] tabular-nums">
                  {upgradedReady ? '100%' : `${activeOp?.progress ?? 0}%`}
                </span>
              </div>

              <div className="grid grid-cols-2 sm:grid-cols-4 gap-2">
                {STAGES.map((st, idx) => {
                  const done = upgradedReady || (currentStageIdx >= 0 && idx < currentStageIdx)
                  const active = !upgradedReady && currentStageIdx === idx
                  return (
                    <div
                      key={st.key}
                      className={`rounded-lg border px-2.5 py-2 text-xs font-medium flex items-center gap-1.5 ${
                        done
                          ? 'border-[var(--app-success-border)] bg-[var(--app-success-soft)] text-[var(--app-success)]'
                          : active
                            ? 'border-[var(--app-primary-border)] bg-[var(--app-surface)] text-[var(--app-primary-text)]'
                            : 'border-[var(--app-border)] bg-[var(--app-surface)]/50 text-[var(--app-fg-faint)]'
                      }`}
                    >
                      {done ? <Check className="h-3.5 w-3.5 shrink-0" /> : <span className="h-1.5 w-1.5 rounded-full bg-current shrink-0" />}
                      <span className="truncate">{t.update.stages[st.labelKey]}</span>
                    </div>
                  )
                })}
              </div>

              <p className="text-xs text-[var(--app-fg-muted)]">
                {upgradedReady
                  ? t.update.succeeded
                  : reconnecting
                    ? t.update.reconnecting
                    : activeOp?.state === 'rolled_back'
                      ? `${t.update.rolledBack} ${activeOp.error ?? ''}`
                      : activeOp?.error || activeOp?.message}
              </p>

              {upgradedReady && (
                <Button size="sm" onClick={() => window.location.reload()}>
                  <RefreshCw className="h-3.5 w-3.5" />
                  <span>{t.update.reloadNow}</span>
                </Button>
              )}
            </div>
          )}

          {/* Release notes */}
          {noteLines.length > 0 && (
            <div className="space-y-1.5">
              <div className="flex items-center justify-between">
                <span className="text-xs font-semibold text-[var(--app-fg-muted)]">{t.update.releaseNotes}</span>
                {info?.release_url && (
                  <a
                    href={info.release_url}
                    target="_blank"
                    rel="noreferrer"
                    className="inline-flex items-center gap-1 text-xs text-[var(--app-primary-text)] hover:underline"
                  >
                    {t.update.viewOnGitHub}
                    <ExternalLink className="h-3 w-3" />
                  </a>
                )}
              </div>
              <div className="max-h-48 overflow-y-auto app-scroll rounded-xl border border-[var(--app-border)] bg-[var(--app-surface-muted)]/55 p-3.5 space-y-1.5 text-xs text-[var(--app-fg)] leading-relaxed">
                {noteLines.map((line, i) => {
                  const isHeading = line.startsWith('#')
                  const clean = line.replace(/^#+\s*/, '').replace(/\*\*(.*?)\*\*/g, '$1')
                  const mdLink = clean.match(/^(.*?)\[([^\]]+)\]\((https:\/\/[^\s)]+)\)(.*)$/)
                  if (mdLink) {
                    return (
                      <div key={i} className="text-[var(--app-fg-muted)] break-words">
                        {mdLink[1]}
                        <a
                          href={mdLink[3]}
                          target="_blank"
                          rel="noreferrer"
                          className="text-[var(--app-primary-text)] hover:underline"
                        >
                          {mdLink[2]}
                        </a>
                        {mdLink[4]}
                      </div>
                    )
                  }
                  const bareUrl = clean.match(/^(.*?)(https:\/\/\S+)(.*)$/)
                  if (bareUrl) {
                    return (
                      <div key={i} className="text-[var(--app-fg-muted)] break-words">
                        {bareUrl[1]}
                        <a
                          href={bareUrl[2]}
                          target="_blank"
                          rel="noreferrer"
                          className="text-[var(--app-primary-text)] hover:underline"
                        >
                          {bareUrl[2]}
                        </a>
                        {bareUrl[3]}
                      </div>
                    )
                  }
                  return (
                    <div
                      key={i}
                      className={
                        isHeading
                          ? 'font-semibold text-[var(--app-fg)] pt-1'
                          : 'text-[var(--app-fg-muted)] break-words'
                      }
                    >
                      {clean}
                    </div>
                  )
                })}
              </div>
            </div>
          )}

          {/* Busy queue warning before one-click update */}
          {info?.can_apply && info.active_heads > 0 && !operationRunning && (
            <div className="rounded-xl border border-[var(--app-warning-border)] bg-[var(--app-warning-soft)] p-3.5 space-y-2.5">
              <div className="flex items-start gap-2.5">
                <AlertTriangle className="h-4 w-4 text-[var(--app-warning)] shrink-0 mt-0.5" />
                <div className="text-xs space-y-1">
                  <div className="font-semibold text-[var(--app-warning)]">
                    {t.update.busyWarningTitle} ({info.active_heads})
                  </div>
                  <p className="text-[var(--app-fg-muted)]">{t.update.busyWarningDesc}</p>
                </div>
              </div>
              <label className="flex items-center gap-2 text-xs font-medium text-[var(--app-fg)] cursor-pointer select-none">
                <input
                  type="checkbox"
                  checked={forceWhenBusy}
                  onChange={(e) => setForceWhenBusy(e.target.checked)}
                  className="rounded border-[var(--app-border-control)] accent-[var(--app-primary)]"
                />
                <span>{t.update.forceCheckbox}</span>
              </label>
            </div>
          )}

          {/* Manual command fallback when executor sidecar is not enabled */}
          {info?.update_available && !info.can_apply && !operationRunning && (
            <div className="rounded-xl border border-[var(--app-border)] bg-[var(--app-surface-muted)]/50 p-3.5 space-y-2">
              <div className="text-xs font-semibold text-[var(--app-fg)]">{t.update.manualTitle}</div>
              <p className="text-xs text-[var(--app-fg-muted)]">{t.update.manualDesc}</p>
              <div className="flex flex-col sm:flex-row sm:items-center gap-2">
                <code className="w-full sm:flex-1 min-w-0 rounded-lg border border-[var(--app-border)] bg-[var(--app-surface)] px-3 py-2 text-xs font-mono text-[var(--app-fg)] overflow-x-auto">
                  {manualCommand}
                </code>
                <Button size="sm" variant="outline" className="w-full sm:w-auto shrink-0" onClick={handleCopy}>
                  {copied ? <Check className="h-3.5 w-3.5 text-[var(--app-success)]" /> : <Copy className="h-3.5 w-3.5" />}
                  <span>{copied ? t.status.copied : t.status.copy}</span>
                </Button>
              </div>
            </div>
          )}
        </div>

        <DialogFooter>
          <Button variant="outline" onClick={() => setUpdateModalOpen(false)}>
            {t.status.close}
          </Button>
          {canUpdateSystem && info?.can_apply && !operationRunning && !upgradedReady && (
            <Button
              onClick={() => applyMut.mutate()}
              disabled={applyMut.isPending || (info.active_heads > 0 && !forceWhenBusy)}
            >
              {applyMut.isPending ? <Loader2 className="h-4 w-4 animate-spin" /> : <ArrowUpCircle className="h-4 w-4" />}
              <span>
                {t.update.applyButton} {info.latest_tag}
              </span>
            </Button>
          )}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
