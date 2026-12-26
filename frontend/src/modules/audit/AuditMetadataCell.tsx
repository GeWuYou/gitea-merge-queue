import { useId, useRef, useState } from 'react'
import { ChevronDown, ChevronRight } from 'lucide-react'
import { AppCollapsible } from '@/components/ui/collapsible'
import { AppScrollArea } from '@/components/ui/controls'
import { getMessages } from '@/locales'
import { useUIStore } from '@/stores/uiStore'

interface AuditMetadataCellProps {
  id: string
  summary: string
  metadataJson?: string
}

function parseNonEmptyMetadata(raw?: string): string | null {
  if (!raw) return null
  const trimmed = raw.trim()
  if (!trimmed || trimmed === '{}') return null
  try {
    const parsed = JSON.parse(trimmed) as unknown
    if (parsed && typeof parsed === 'object' && !Array.isArray(parsed) && Object.keys(parsed).length === 0) {
      return null
    }
    return JSON.stringify(parsed, null, 2)
  } catch {
    return trimmed
  }
}

export function AuditMetadataCell({ id, summary, metadataJson }: AuditMetadataCellProps) {
  const locale = useUIStore((s) => s.locale)
  const t = getMessages(locale)
  const [open, setOpen] = useState(false)
  const triggerRef = useRef<HTMLButtonElement | null>(null)
  const panelId = `audit-meta-${id}-${useId()}`
  const formatted = parseNonEmptyMetadata(metadataJson)

  return (
    <div className="space-y-1.5 min-w-0">
      <p className="text-sm text-[var(--app-fg)] leading-relaxed break-words">{summary}</p>
      {formatted && (
        <div>
          <button
            ref={triggerRef}
            type="button"
            onClick={() => setOpen((prev) => !prev)}
            aria-expanded={open}
            aria-controls={panelId}
            className="inline-flex items-center gap-1 min-h-8 sm:min-h-6 text-xs font-medium text-[var(--app-primary-text)] hover:underline cursor-pointer focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--app-ring)] rounded"
          >
            {open ? <ChevronDown className="h-3.5 w-3.5" /> : <ChevronRight className="h-3.5 w-3.5" />}
            <span>{open ? t.audit.hideMetadata : t.audit.showMetadata}</span>
          </button>
          <AppCollapsible
            open={open}
            triggerRef={triggerRef}
            id={panelId}
            testId={`audit-meta-collapsible-${id}`}
            innerClassName="pt-1.5"
          >
            <AppScrollArea
              orientation="both"
              className="rounded-lg border border-[var(--app-border)] bg-[var(--app-surface-muted)]/60 max-w-full"
              viewportClassName="max-h-64"
            >
              <pre className="p-2.5 font-mono text-[11px] leading-relaxed text-[var(--app-fg-muted)] whitespace-pre-wrap break-all m-0">
                {formatted}
              </pre>
            </AppScrollArea>
          </AppCollapsible>
        </div>
      )}
    </div>
  )
}
