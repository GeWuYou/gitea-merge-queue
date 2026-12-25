import { Tooltip, TooltipProvider } from '@/components/ui/controls'
import { triggerRealtimeReconnect } from '@/lib/useRealtimeStream'
import { cn } from '@/lib/utils'
import { getMessages } from '@/locales'
import { useUIStore } from '@/stores/uiStore'

export function RealtimeStatusBadge() {
  const locale = useUIStore((s) => s.locale)
  const status = useUIStore((s) => s.realtimeStatus)
  const t = getMessages(locale)

  const isConnected = status === 'connected'
  const isReconnecting = status === 'reconnecting' || status === 'connecting'

  const label = isConnected
    ? t.queues.realtimeConnected
    : isReconnecting
      ? t.queues.realtimeReconnecting
      : t.queues.realtimePolling
  const tooltip = isConnected ? t.queues.realtimeTooltipConnected : t.queues.realtimeTooltipReconnect

  const toneClass = isConnected
    ? 'bg-[var(--app-success-soft)] text-[var(--app-success)] border-[var(--app-success-border)]'
    : isReconnecting
      ? 'bg-[var(--app-warning-soft)] text-[var(--app-warning)] border-[var(--app-warning-border)]'
      : 'bg-[var(--app-surface-muted)] text-[var(--app-fg-muted)] border-[var(--app-border)]'

  const dot = (
    <span className="relative flex h-2 w-2 shrink-0" aria-hidden="true">
      {(isConnected || isReconnecting) && (
        <span className="animate-ping absolute inline-flex h-full w-full rounded-full bg-current opacity-65" />
      )}
      <span className="relative inline-flex rounded-full h-2 w-2 bg-current" />
    </span>
  )

  const content = (
    <>
      {dot}
      <span className="hidden sm:inline">{label}</span>
    </>
  )

  const pillClass = cn(
    'inline-flex items-center justify-center gap-1.5 rounded-full border h-9 min-w-9 px-2.5 text-xs font-medium whitespace-nowrap select-none transition-colors',
    toneClass,
  )

  return (
    <TooltipProvider>
      <Tooltip content={tooltip} side="bottom">
        {isConnected ? (
          <span
            role="status"
            data-testid="realtime-status-badge"
            data-status={status}
            aria-label={label}
            className={pillClass}
          >
            {content}
          </span>
        ) : (
          <button
            type="button"
            data-testid="realtime-status-badge"
            data-status={status}
            aria-label={`${label} — ${t.queues.realtimeReconnectAria}`}
            onClick={() => triggerRealtimeReconnect()}
            className={cn(
              pillClass,
              'cursor-pointer hover:opacity-85 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--app-ring)]',
            )}
          >
            {content}
          </button>
        )}
      </Tooltip>
    </TooltipProvider>
  )
}
