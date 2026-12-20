import { describe, expect, it } from 'vitest'
import { auditIndexCssRootLock, auditScrollbarSource } from './check-scrollbar-governance'

describe('check-scrollbar-governance', () => {
  it('enforces root viewport lock and rejects legacy scrollbar rules in index.css', () => {
    expect(auditIndexCssRootLock('html, body, #root { block-size: 100%; overflow: hidden; }')).toEqual([])
    expect(auditIndexCssRootLock('html, body, #root { height: 100%; }')).toHaveLength(1)
    expect(
      auditIndexCssRootLock(
        'html, body, #root { overflow: hidden; }\n.app-scroll { scrollbar-width: thin; }',
      ).length,
    ).toBeGreaterThanOrEqual(2)
  })

  it('catches raw overflow-y-auto, window.scrollTo, and skips scroll-area.tsx', () => {
    expect(auditScrollbarSource('<div className="overflow-y-auto" />', 'src/modules/foo/Bar.tsx')).toHaveLength(1)
    expect(auditScrollbarSource('window.scrollTo({ top: 0 })', 'src/modules/foo/Bar.tsx')).toHaveLength(1)
    expect(auditScrollbarSource('<div className="overflow-x-auto" />', 'src/components/ui/scroll-area.tsx')).toEqual([])
    expect(auditScrollbarSource('<div className="overflow-hidden" />', 'src/modules/foo/Bar.tsx')).toEqual([])
  })
})
