import { useMemo } from 'react'
import { AlertTriangle, Check, CheckCircle2, Loader2, RefreshCw, RotateCcw } from 'lucide-react'
import type { UpdateOperationState, UpdateOperationStatus } from '@/api/client'
import { Button } from '@/components/ui/button'
import { getMessages } from '@/locales'
import { useUIStore } from '@/stores/uiStore'

const STAGES: { key: UpdateOperationState; labelKey: 'backing_up' | 'pulling' | 'recreating' | 'verifying' }[] = [
  { key: 'backing_up', labelKey: 'backing_up' },
  { key: 'pulling', labelKey: 'pulling' },
  { key: 'recreating', labelKey: 'recreating' },
  { key: 'verifying', labelKey: 'verifying' },
]

interface UpdateProgressPanelProps {
  activeOp?: UpdateOperationStatus
  isSucceeded: boolean
  reconnecting: boolean
  upgradedReady: boolean
}

export function UpdateProgressPanel({ activeOp, isSucceeded, reconnecting, upgradedReady }: UpdateProgressPanelProps) {
  const { locale } = useUIStore()
  const t = getMessages(locale)
  const currentStageIdx = STAGES.findIndex((s) => s.key === activeOp?.state)
  const cleanupSummary = activeOp?.cleanup_summary

  const cleanupSummaryText = useMemo(() => {
    if (!cleanupSummary) return null
    if (cleanupSummary.skipped) return t.update.cleanupRetained
    if (cleanupSummary.removed_containers > 0 || cleanupSummary.removed_images > 0) {
      return t.update.cleanupResult
        .replace('{containers}', String(cleanupSummary.removed_containers))
        .replace('{images}', String(cleanupSummary.removed_images))
    }
    return t.update.cleanupResultNone
  }, [cleanupSummary, t.update.cleanupResult, t.update.cleanupResultNone, t.update.cleanupRetained])

  return (
    <div className="rounded-xl border border-[var(--app-primary-border)] bg-[var(--app-primary-soft)]/60 p-4 space-y-3">
      <div className="flex items-center justify-between gap-2">
        <span className="text-sm font-semibold text-[var(--app-fg)] flex items-center gap-2">
          {isSucceeded ? (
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
          {isSucceeded ? '100%' : `${activeOp?.progress ?? 0}%`}
        </span>
      </div>

      <div className="grid grid-cols-2 sm:grid-cols-4 gap-2">
        {STAGES.map((st, idx) => {
          const done = isSucceeded || (currentStageIdx >= 0 && idx < currentStageIdx)
          const active = !isSucceeded && currentStageIdx === idx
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
              {done ? (
                <Check className="h-3.5 w-3.5 shrink-0" />
              ) : (
                <span className="h-1.5 w-1.5 rounded-full bg-current shrink-0" />
              )}
              <span className="truncate">{t.update.stages[st.labelKey]}</span>
            </div>
          )
        })}
      </div>

      <p className="text-xs text-[var(--app-fg-muted)]">
        {isSucceeded
          ? t.update.succeeded
          : reconnecting
            ? t.update.reconnecting
            : activeOp?.state === 'rolled_back'
              ? `${t.update.rolledBack} ${activeOp.error ?? ''}`
              : activeOp?.error || activeOp?.message}
      </p>

      {isSucceeded && cleanupSummaryText && (
        <p data-testid="update-cleanup-summary" className="text-xs text-[var(--app-fg-muted)]">
          {cleanupSummaryText}
        </p>
      )}

      {upgradedReady && (
        <Button size="sm" onClick={() => window.location.reload()}>
          <RefreshCw className="h-3.5 w-3.5" />
          <span>{t.update.reloadNow}</span>
        </Button>
      )}
    </div>
  )
}
