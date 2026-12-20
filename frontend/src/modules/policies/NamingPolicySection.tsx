import { useMemo, useRef, useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { ChevronDown, Tag } from 'lucide-react'
import type { GlobalPolicy } from '@/api/client'
import { namingApi, type NamingSlot, type NamingTemplates } from '@/api/naming'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { DomainCard } from '@/components/ui/card'
import { AppCollapsible } from '@/components/ui/collapsible'
import { AppSelect, Label } from '@/components/ui/controls'
import { cn } from '@/lib/utils'
import type { getMessages } from '@/locales'
import { getNamingSlotValue, NamingSlotEditor, setNamingSlotValue } from './NamingSlotEditor'

interface NamingPolicySectionProps {
  form: GlobalPolicy
  canWritePolicies: boolean
  t: ReturnType<typeof getMessages>
  onChange: (next: GlobalPolicy) => void
}

const SLOT_GROUPS: { key: 'pr' | 'merge' | 'squash'; slots: NamingSlot[] }[] = [
  { key: 'pr', slots: ['candidate_pr_title'] },
  { key: 'merge', slots: ['merge_commit_title', 'merge_commit_body'] },
  { key: 'squash', slots: ['squash_commit_title', 'squash_commit_body'] },
]

export function NamingPolicySection({ form, canWritePolicies, t, onChange }: NamingPolicySectionProps) {
  const { data: catalog } = useQuery({
    queryKey: ['naming-catalog'],
    queryFn: () => namingApi.getCatalog(),
  })
  const [registryOpen, setRegistryOpen] = useState(false)
  const registryTriggerRef = useRef<HTMLButtonElement | null>(null)

  const slotSpecMap = useMemo(() => {
    const m = new Map<NamingSlot, NonNullable<typeof catalog>['slots'][number]>()
    for (const s of catalog?.slots ?? []) m.set(s.slot, s)
    return m
  }, [catalog])

  const effectiveMap = useMemo(() => {
    const m = new Map<NamingSlot, NonNullable<typeof catalog>['effective'][number]>()
    for (const e of catalog?.effective ?? []) m.set(e.slot, e)
    return m
  }, [catalog])

  const matchedPresetId = useMemo(() => {
    if (!catalog || !Array.isArray(catalog.presets) || !Array.isArray(catalog.slots)) return 'custom'
    for (const preset of catalog.presets) {
      const matchesAll = catalog.slots.every((spec) => {
        const cur = getNamingSlotValue(form.naming, spec.slot) ?? spec.default_template
        const target = getNamingSlotValue(preset.templates, spec.slot) ?? spec.default_template
        return cur === target
      })
      if (matchesAll) return preset.id
    }
    return 'custom'
  }, [catalog, form.naming])

  function handlePresetChange(presetId: string) {
    if (!catalog || presetId === 'custom') return
    const preset = catalog.presets.find((p) => p.id === presetId)
    if (!preset) return
    const nextNaming: NamingTemplates = {}
    for (const spec of catalog.slots) {
      const v = getNamingSlotValue(preset.templates, spec.slot)
      if (v !== null && v !== undefined && v !== spec.default_template) {
        nextNaming[spec.slot] = v
      }
    }
    onChange({
      ...form,
      naming: Object.keys(nextNaming).length > 0 ? nextNaming : undefined,
    })
  }

  function groupTitle(key: 'pr' | 'merge' | 'squash'): string {
    switch (key) {
      case 'pr':
        return t.policies.namingGroupCandidatePR
      case 'merge':
        return t.policies.namingGroupMergeCommit
      case 'squash':
        return t.policies.namingGroupSquashCommit
    }
  }

  if (!catalog || !Array.isArray(catalog.slots) || !Array.isArray(catalog.presets)) {
    return null
  }

  return (
    <DomainCard
      title={t.policies.sectionNaming}
      description={t.policies.sectionNamingDesc}
      icon={Tag}
      actions={
        <Button
          ref={registryTriggerRef}
          type="button"
          size="sm"
          variant="outline"
          data-testid="toggle-naming-registry"
          aria-expanded={registryOpen}
          onClick={() => setRegistryOpen((v) => !v)}
        >
          <ChevronDown
            className={cn(
              'h-3.5 w-3.5 transition-transform duration-[var(--app-motion-ui)] ease-[var(--app-motion-easing)]',
              registryOpen && 'rotate-180',
            )}
          />
          <span>{registryOpen ? t.policies.namingRegistryCollapse : t.policies.namingRegistryExpand}</span>
        </Button>
      }
    >
      <div className="space-y-5 min-w-0">
        <div className="grid grid-cols-1 md:grid-cols-2 gap-4 items-end min-w-0">
          <div className="space-y-1.5 min-w-0">
            <Label>{t.policies.namingPreset}</Label>
            <AppSelect
              value={matchedPresetId}
              ariaLabel={t.policies.namingPreset}
              onValueChange={handlePresetChange}
              options={[
                ...catalog.presets.map((p) => ({ value: p.id, label: p.name })),
                ...(matchedPresetId === 'custom' ? [{ value: 'custom', label: t.policies.namingPresetCustom }] : []),
              ]}
            />
          </div>
          {matchedPresetId !== 'custom' && (
            <p className="text-xs text-[var(--app-fg-muted)] leading-relaxed">
              {catalog.presets.find((p) => p.id === matchedPresetId)?.description}
            </p>
          )}
        </div>

        <div className="space-y-5 min-w-0">
          {SLOT_GROUPS.map((group) => (
            <div key={group.key} className="space-y-2.5 min-w-0">
              <div className="text-xs font-semibold uppercase tracking-wide text-[var(--app-fg-muted)]">
                {groupTitle(group.key)}
              </div>
              <div className="grid grid-cols-1 gap-3 min-w-0">
                {group.slots.map((slot) => {
                  const spec = slotSpecMap.get(slot)
                  if (!spec) return null
                  const rawVal = getNamingSlotValue(form.naming, slot)
                  const eff = effectiveMap.get(slot)
                  const resolvedSource = rawVal !== null && rawVal !== undefined ? 'global' : (eff?.source ?? 'default')
                  return (
                    <NamingSlotEditor
                      key={slot}
                      spec={spec}
                      value={rawVal}
                      source={resolvedSource}
                      variables={catalog.variables}
                      canWrite={canWritePolicies}
                      t={t}
                      onChange={(nextVal) =>
                        onChange({
                          ...form,
                          naming: setNamingSlotValue(form.naming, slot, nextVal),
                        })
                      }
                    />
                  )
                })}
              </div>
            </div>
          ))}
        </div>

        <AppCollapsible
          open={registryOpen}
          triggerRef={registryTriggerRef}
          testId="naming-registry-panel"
          innerClassName="space-y-4 pt-3 border-t border-[var(--app-border)]"
        >
          <div className="space-y-2">
            <div className="text-xs font-semibold text-[var(--app-fg)]">{t.policies.namingRegistryPrefixes}</div>
            <div className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-3 gap-2.5">
              {catalog.refs.map((r) => (
                <div
                  key={r.prefix}
                  className="rounded-lg border border-[var(--app-border)] bg-[var(--app-surface-muted)]/30 p-2.5 space-y-1 min-w-0"
                >
                  <div className="flex items-center justify-between gap-2">
                    <span className="font-mono text-xs font-semibold text-[var(--app-fg)]">
                      {r.prefix}- ({r.example})
                    </span>
                    <Badge variant={r.status === 'active' ? 'success' : 'neutral'}>{r.status}</Badge>
                  </div>
                  <div className="text-[11px] text-[var(--app-fg-muted)] leading-snug">{r.description}</div>
                </div>
              ))}
            </div>
          </div>

          <div className="grid grid-cols-1 md:grid-cols-2 gap-4">
            <div className="space-y-2">
              <div className="text-xs font-semibold text-[var(--app-fg)]">{t.policies.namingRegistryKinds}</div>
              <div className="flex flex-wrap gap-1.5">
                {catalog.candidate_kinds.map((k) => (
                  <Badge key={k.kind} variant={k.status === 'active' ? 'primary' : 'neutral'} className="font-mono">
                    {k.kind} · {k.status}
                  </Badge>
                ))}
              </div>
            </div>
            <div className="space-y-2">
              <div className="text-xs font-semibold text-[var(--app-fg)]">{t.policies.namingRegistryFrozen}</div>
              <div className="flex flex-wrap gap-1.5">
                {catalog.frozen_identifiers.map((f) => (
                  <Badge key={f.identifier} variant="warning" className="font-mono" title={f.description}>
                    {f.identifier} ({f.kind})
                  </Badge>
                ))}
              </div>
            </div>
          </div>
        </AppCollapsible>
      </div>
    </DomainCard>
  )
}
