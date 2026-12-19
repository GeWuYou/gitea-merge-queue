import { Badge } from '@/components/ui/badge'
import { Tooltip, TooltipProvider } from '@/components/ui/controls'
import { getMessages } from '@/locales'
import { useUIStore } from '@/stores/uiStore'

export function RealtimeStatusBadge() {
  const locale = useUIStore((s) => s.locale)
  const status = useUIStore((s) => s.realtimeStatus)
  const t = getMessages(locale)

  const isConnected = status === 'connected'
  const isReconnecting = status === 'reconnecting' || status === 'connecting'

  const variant = isConnected ? 'success' : isReconnecting ? 'warning' : 'neutral'
  const label = isConnected
    ? t.queues.realtimeConnected
    : isReconnecting
      ? t.queues.realtimeReconnecting
      : t.queues.realtimePolling
  const tooltip = isConnected ? t.queues.realtimeTooltipConnected : t.queues.realtimeTooltipPolling

  return (
    <TooltipProvider>
      <Tooltip content={tooltip}>
        <Badge
          variant={variant}
          dot
          pulse={isConnected || isReconnecting}
          data-testid="realtime-status-badge"
          data-status={status}
          className="py-1 px-2.5 hidden sm:inline-flex select-none"
        >
          {label}
        </Badge>
      </Tooltip>
    </TooltipProvider>
  )
}
