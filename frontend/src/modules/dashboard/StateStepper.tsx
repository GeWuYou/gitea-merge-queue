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
    <div className="flex items-center gap-1.5">
      {STEPS.map((step, idx) => {
        const done = activeIdx > idx
        const current = activeIdx === idx
        return (
          <div key={step.key} className="flex items-center gap-1.5">
            <div
              className={cn(
                'px-2 py-0.5 rounded text-[10px] font-medium border transition-colors',
                current && 'border-[var(--accent)] bg-[var(--accent)]/15 text-[var(--accent)]',
                done && 'border-[var(--success)]/40 bg-[var(--success)]/10 text-[var(--success)]',
                !current && !done && 'border-[var(--border)] text-[var(--fg-muted)]',
              )}
            >
              {step.label}
            </div>
            {idx < STEPS.length - 1 && <span className="text-[10px] text-[var(--fg-muted)]">→</span>}
          </div>
        )
      })}
    </div>
  )
}
