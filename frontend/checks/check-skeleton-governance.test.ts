import path from 'node:path'
import { fileURLToPath } from 'node:url'
import { describe, expect, it } from 'vitest'
import { checkSkeletonFile, checkSkeletonGovernance } from './check-skeleton-governance'

const frontendRoot = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..')

describe('check-skeleton-governance', () => {
  it('passes with zero violations on the real MergeRail frontend workspace', () => {
    expect(checkSkeletonGovernance(frontendRoot)).toEqual([])
  })

  it('rejects ad-hoc animate-pulse placeholders outside src/components/ui/', () => {
    const bad = `
      export function LoadingCard() {
        return <div className="h-10 rounded bg-[var(--app-surface-muted)] animate-pulse" />
      }
    `
    const violations = checkSkeletonFile('src/modules/queues/LoadingCard.tsx', bad)
    expect(violations).toHaveLength(1)
    expect(violations[0].rule).toBe('no-adhoc-animate-pulse')
  })

  it('allows shared Skeleton usage in modules and requires data-slot="skeleton" in controls.tsx', () => {
    const good = `
      import { Skeleton } from '@/components/ui/controls'
      export function LoadingCard() {
        return <Skeleton className="h-10 w-full" />
      }
    `
    expect(checkSkeletonFile('src/modules/queues/LoadingCard.tsx', good)).toEqual([])

    const brokenControls = `
      export function Skeleton({ className }: { className?: string }) {
        return <div className="animate-pulse" />
      }
    `
    const slotViolations = checkSkeletonFile('src/components/ui/controls.tsx', brokenControls)
    expect(slotViolations).toHaveLength(1)
    expect(slotViolations[0].rule).toBe('skeleton-slot-contract')
  })
})
