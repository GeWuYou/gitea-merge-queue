import { useMemo, useRef, useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { ChevronDown, Tag } from 'lucide-react'
import { namingApi, type NamingSlot, type NamingTemplates } from '@/api/naming'
import { Button } from '@/components/ui/button'
import { AppCollapsible } from '@/components/ui/collapsible'
import { cn } from '@/lib/utils'
import type { getMessages, Locale } from '@/locales'
import { getNamingSlotValue, NamingSlotEditor, setNamingSlotValue } from './NamingSlotEditor'

interface RepoOverrideNamingFieldsProps {
  repo: string
  value: NamingTemplates | undefined
  canWrite: boolean
  t: ReturnType<typeof getMessages>
  locale: Locale
  onChange: (next: NamingTemplates | undefined) => void
}

export function RepoOverrideNamingFields({
  repo,
  value,
  canWrite,
  t,
  locale,
  onChange,
}: RepoOverrideNamingFieldsProps) {
  const [open, setOpen] = useState(false)
  const triggerRef = useRef<HTMLButtonElement | null>(null)
  const validRepo = /^[^/\s]+\/[^/\s]+$/.test(repo.trim()) ? repo.trim() : undefined

  const { data: catalog } = useQuery({
    queryKey: ['naming-catalog', validRepo ?? 'global'],
    queryFn: () => namingApi.getCatalog(validRepo),
  })

  const effectiveMap = useMemo(() => {
    const m = new Map<NamingSlot, NonNullable<typeof catalog>['effective'][number]>()
    for (const e of catalog?.effective ?? []) m.set(e.slot, e)
    return m
  }, [catalog])

  if (!catalog || !Array.isArray(catalog.slots)) {
    return null
  }

  return (
    <div className="sm:col-span-2 lg:col-span-6 rounded-xl border border-[var(--app-border)] bg-[var(--app-surface-muted)]/20 p-3.5 space-y-3 min-w-0">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex items-center gap-2 min-w-0">
          <Tag className="h-4 w-4 text-[var(--app-primary)] shrink-0" />
          <div className="min-w-0">
            <div className="text-sm font-medium text-[var(--app-fg)]">{t.policies.namingOverrideSection}</div>
            <p className="text-xs text-[var(--app-fg-muted)]">{t.policies.namingOverrideHint}</p>
          </div>
        </div>
        <Button
          ref={triggerRef}
          type="button"
          size="sm"
          variant="outline"
          data-testid="toggle-repo-override-naming"
          aria-expanded={open}
          onClick={() => setOpen((v) => !v)}
        >
          <ChevronDown
            className={cn(
              'h-3.5 w-3.5 transition-transform duration-[var(--app-motion-ui)] ease-[var(--app-motion-easing)]',
              open && 'rotate-180',
            )}
          />
          <span>{open ? t.policies.namingOverrideCollapse : t.policies.namingOverrideExpand}</span>
        </Button>
      </div>

      <AppCollapsible
        open={open}
        triggerRef={triggerRef}
        testId="repo-override-naming-fields"
        innerClassName="space-y-3"
      >
        {catalog.slots.map((spec) => {
          const rawVal = getNamingSlotValue(value, spec.slot)
          const eff = effectiveMap.get(spec.slot)
          const inherited = eff?.raw_toml ?? eff?.raw_global ?? spec.default_template
          const source = rawVal !== null && rawVal !== undefined ? 'override' : (eff?.source ?? 'default')
          return (
            <NamingSlotEditor
              key={spec.slot}
              spec={spec}
              value={rawVal}
              inheritedValue={inherited}
              source={source}
              variables={catalog.variables}
              canWrite={canWrite}
              isOverrideMode
              repo={validRepo}
              t={t}
              locale={locale}
              onChange={(nextVal) => onChange(setNamingSlotValue(value, spec.slot, nextVal))}
            />
          )
        })}
      </AppCollapsible>
    </div>
  )
}
