import { useMemo, useRef, useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { ChevronDown, HelpCircle, Tag } from 'lucide-react'
import type { GlobalPolicy } from '@/api/client'
import { namingApi, type NamingSlot, type NamingTemplates } from '@/api/naming'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { DomainCard } from '@/components/ui/card'
import { AppCollapsible } from '@/components/ui/collapsible'
import { AppHoverPopover, AppSelect, Label, Skeleton, Tooltip } from '@/components/ui/controls'
import { cn } from '@/lib/utils'
import type { getMessages, Locale } from '@/locales'
import {
  getCandidateKindLabel,
  getFrozenIdentifierDesc,
  getFrozenIdentifierKindLabel,
  getNamingPresetCopy,
  getRefPrefixDesc,
  getRegistryStatusLabel,
} from '@/locales/namingPresentation'
import { getNamingSlotValue, NamingSlotEditor, setNamingSlotValue } from './NamingSlotEditor'

interface NamingPolicySectionProps {
  form: GlobalPolicy
  canWritePolicies: boolean
  t: ReturnType<typeof getMessages>
  locale: Locale
  onChange: (next: GlobalPolicy) => void
}

const SLOT_GROUPS: { key: 'pr' | 'merge' | 'squash'; slots: NamingSlot[] }[] = [
  { key: 'pr', slots: ['candidate_pr_title'] },
  { key: 'merge', slots: ['merge_commit_title', 'merge_commit_body'] },
  { key: 'squash', slots: ['squash_commit_title', 'squash_commit_body'] },
]

export function NamingPolicySection({ form, canWritePolicies, t, locale, onChange }: NamingPolicySectionProps) {
  const { data: catalog, isLoading } = useQuery({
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

  if (isLoading && !catalog) {
    return (
      <DomainCard title={t.policies.sectionNaming} description={t.policies.sectionNamingDesc} icon={Tag}>
        <Skeleton className="h-28 w-full rounded-xl" />
      </DomainCard>
    )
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
        <div className="space-y-1.5 min-w-0">
          <div className="flex items-center gap-1.5">
            <Label>{t.policies.namingPreset}</Label>
            <AppHoverPopover
              side="right"
              align="start"
              testId="naming-preset-compare-popover"
              contentClassName="w-80 max-w-[min(24rem,calc(100vw-2rem))]"
              trigger={
                <button
                  type="button"
                  aria-label={t.policies.namingPresetCompareAria}
                  data-testid="naming-preset-help"
                  className="inline-flex h-8 w-8 -my-1.5 items-center justify-center rounded-full text-[var(--app-fg-faint)] hover:text-[var(--app-primary-text)] hover:bg-[var(--app-surface-muted)] cursor-pointer transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--app-ring)]"
                >
                  <HelpCircle className="h-4 w-4" aria-hidden="true" />
                </button>
              }
              content={
                <div className="space-y-2.5">
                  <div className="text-xs font-semibold text-[var(--app-fg)]">
                    {t.policies.namingPresetCompareTitle}
                  </div>
                  <ul className="m-0 p-0 list-none space-y-2">
                    {catalog.presets.map((p) => {
                      const copy = getNamingPresetCopy(p.id, locale, p.name, p.description)
                      const active = matchedPresetId === p.id
                      return (
                        <li
                          key={p.id}
                          className={cn(
                            'rounded-lg border p-2 space-y-0.5',
                            active
                              ? 'border-[var(--app-primary-border)] bg-[var(--app-primary-soft)]/50'
                              : 'border-[var(--app-border)] bg-[var(--app-surface-muted)]/35',
                          )}
                        >
                          <div className="flex items-center justify-between gap-2">
                            <span className="font-semibold text-[11px] text-[var(--app-fg)]">{copy.label}</span>
                            {active && (
                              <Badge variant="primary" className="text-[10px] py-0 px-1.5">
                                {t.policies.namingPresetActiveBadge}
                              </Badge>
                            )}
                          </div>
                          <p className="text-[11px] text-[var(--app-fg-muted)] leading-snug m-0">{copy.summary}</p>
                        </li>
                      )
                    })}
                  </ul>
                </div>
              }
            />
          </div>
          <AppSelect
            layout="field"
            disabled={!canWritePolicies}
            value={matchedPresetId}
            ariaLabel={t.policies.namingPreset}
            onValueChange={handlePresetChange}
            options={[
              ...catalog.presets.map((p) => ({
                value: p.id,
                label: getNamingPresetCopy(p.id, locale, p.name, p.description).label,
              })),
              ...(matchedPresetId === 'custom' ? [{ value: 'custom', label: t.policies.namingPresetCustom }] : []),
            ]}
          />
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
                      locale={locale}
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
            <div className="grid grid-cols-1 @md/card:grid-cols-2 @3xl/card:grid-cols-3 gap-2.5">
              {catalog.refs.map((r) => (
                <div
                  key={r.prefix}
                  className="rounded-lg border border-[var(--app-border)] bg-[var(--app-surface-muted)]/30 p-2.5 space-y-1 min-w-0"
                >
                  <div className="flex items-center justify-between gap-2">
                    <span className="font-mono text-xs font-semibold text-[var(--app-fg)]">
                      {r.prefix}- ({r.example})
                    </span>
                    <Badge variant={r.status === 'active' ? 'success' : 'neutral'}>
                      {getRegistryStatusLabel(r.status, locale)}
                    </Badge>
                  </div>
                  <div className="text-[11px] text-[var(--app-fg-muted)] leading-snug">
                    {getRefPrefixDesc(r.prefix, locale, r.description)}
                  </div>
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
                    {getCandidateKindLabel(k.kind, locale)} · {getRegistryStatusLabel(k.status, locale)}
                  </Badge>
                ))}
              </div>
            </div>
            <div className="space-y-2">
              <div className="text-xs font-semibold text-[var(--app-fg)]">{t.policies.namingRegistryFrozen}</div>
              <div className="flex flex-wrap gap-1.5">
                {catalog.frozen_identifiers.map((f) => (
                  <Tooltip key={f.identifier} content={getFrozenIdentifierDesc(f.identifier, locale, f.description)}>
                    <span className="inline-flex">
                      <Badge variant="warning" className="font-mono">
                        {f.identifier} ({getFrozenIdentifierKindLabel(f.kind, locale)})
                      </Badge>
                    </span>
                  </Tooltip>
                ))}
              </div>
            </div>
          </div>
        </AppCollapsible>
      </div>
    </DomainCard>
  )
}
