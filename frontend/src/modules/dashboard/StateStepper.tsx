import { Check } from 'lucide-react'
import type { QueueState } from '@/api/client'
import { cn } from '@/lib/utils'

const STEPS: { key: QueueState; label: string }[] = [
  { key: 'CHECKING_HEAD', label: 'Check' },
  { key: 'UPDATING', label: 'Update' },
  { key: 'WAITING_CI', label: 'CI' },
  { key: 'MERGING', label: 'Merge' },
]

export function StateStepper({ state }: { state: QueueState }) {
  const activeIdx = STEPS.findIndex((s) => s.key === state)
  return (
    <div className="flex flex-wrap items-center gap-1.5" aria-label={`Pipeline state: ${state}`}>
      {STEPS.map((step, idx) => {
        const done = activeIdx > idx
        const current = activeIdx === idx
        return (
          <div key={step.key} className="flex items-center gap-1.5">
            <div
              className={cn(
                'inline-flex items-center gap-1.5 px-2.5 py-1 rounded-full text-xs font-medium border transition-colors',
                current &&
                  'border-[var(--app-primary-border)] bg-[var(--app-primary-soft)] text-[var(--app-primary-text)]',
                done &&
                  'border-[var(--app-success-border)] bg-[var(--app-success-soft)] text-[var(--app-success)]',
                !current &&
                  !done &&
                  'border-[var(--app-border)] bg-[var(--app-surface-muted)]/60 text-[var(--app-fg-faint)]',
              )}
            >
              {done ? (
                <Check className="h-3 w-3 shrink-0" />
              ) : current ? (
                <span className="h-1.5 w-1.5 rounded-full bg-current animate-pulse shrink-0" />
              ) : (
                <span className="h-1.5 w-1.5 rounded-full bg-current opacity-40 shrink-0" />
              )}
              <span>{step.label}</span>
            </div>
            {idx < STEPS.length - 1 && (
              <span className="h-px w-3 bg-[var(--app-border-strong)]" aria-hidden="true" />
            )}
          </div>
        )
      })}
    </div>
  )
}
