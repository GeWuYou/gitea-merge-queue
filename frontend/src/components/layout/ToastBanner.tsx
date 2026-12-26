import { useEffect, useState } from 'react'
import { cn } from '@/lib/utils'

export interface ToastMessage {
  id: number
  kind: 'success' | 'error' | 'info'
  text: string
}

interface ToastBannerProps {
  toast: ToastMessage | null
  onDismiss: () => void
}

const EXIT_FALLBACK_MS = 220

export function ToastBanner({ toast, onDismiss }: ToastBannerProps) {
  const [displayed, setDisplayed] = useState<ToastMessage | null>(toast)
  const [exiting, setExiting] = useState(false)

  useEffect(() => {
    if (toast) {
      setDisplayed(toast)
      setExiting(false)
      return
    }
    if (!displayed) return
    setExiting(true)
    const timer = window.setTimeout(() => {
      setDisplayed(null)
      setExiting(false)
    }, EXIT_FALLBACK_MS)
    return () => window.clearTimeout(timer)
  }, [toast, displayed])

  if (!displayed) return null

  return (
    <div
      key={displayed.id}
      role="status"
      aria-live="polite"
      tabIndex={0}
      onClick={onDismiss}
      onKeyDown={(e) => {
        if (e.key === 'Enter' || e.key === ' ' || e.key === 'Escape') {
          e.preventDefault()
          onDismiss()
        }
      }}
      onAnimationEnd={() => {
        if (exiting) {
          setDisplayed(null)
          setExiting(false)
        }
      }}
      className={cn(
        'fixed bottom-[calc(var(--app-mobile-nav-h)+env(safe-area-inset-bottom)+0.75rem)] md:bottom-5 left-3 right-3 sm:left-auto sm:right-5 z-50 rounded-xl border px-4 py-3 text-sm font-medium shadow-[var(--app-shadow-floating)] cursor-pointer flex items-center gap-2.5 bg-[var(--app-surface-raised)]',
        exiting ? 'app-toast-exit pointer-events-none' : 'app-toast-enter',
        displayed.kind === 'success' && 'border-[var(--app-success-border)] text-[var(--app-success)]',
        displayed.kind === 'error' && 'border-[var(--app-danger-border)] text-[var(--app-danger)]',
        displayed.kind === 'info' && 'border-[var(--app-primary-border)] text-[var(--app-primary-text)]',
      )}
    >
      <span className="h-2 w-2 rounded-full bg-current shrink-0" />
      <span>{displayed.text}</span>
    </div>
  )
}
