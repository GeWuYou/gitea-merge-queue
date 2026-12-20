import { Layers } from 'lucide-react'
import type { GlobalPolicy } from '@/api/client'
import { DomainCard } from '@/components/ui/card'
import { AppSelect, Input, Label, Switch } from '@/components/ui/controls'
import type { getMessages } from '@/locales'

interface BatchPolicySectionProps {
  form: GlobalPolicy
  canWritePolicies: boolean
  t: ReturnType<typeof getMessages>
  onChange: (next: GlobalPolicy) => void
}

export function BatchPolicySection({ form, canWritePolicies, t, onChange }: BatchPolicySectionProps) {
  return (
    <DomainCard title={t.policies.sectionBatch} icon={Layers}>
      <div className="space-y-4">
        <div className="flex items-start justify-between gap-3 rounded-xl border border-[var(--app-border)] bg-[var(--app-surface-muted)]/40 p-3.5 sm:p-4 min-w-0">
          <div className="min-w-0 space-y-1">
            <div className="text-sm font-medium text-[var(--app-fg)]">{t.policies.batchEnabled}</div>
            <p className="text-xs text-[var(--app-fg-muted)] leading-relaxed">{t.policies.batchEnabledHint}</p>
          </div>
          <Switch
            checked={Boolean(form.batch_enabled)}
            disabled={!canWritePolicies}
            aria-label={t.policies.batchEnabled}
            onCheckedChange={(v) => onChange({ ...form, batch_enabled: v })}
          />
        </div>
        <div className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-5 gap-4 min-w-0">
          <div className="space-y-1.5">
            <Label htmlFor="policy-batch-max-size">{t.policies.batchMaxSize}</Label>
            <Input
              id="policy-batch-max-size"
              type="number"
              min={2}
              max={10}
              disabled={!canWritePolicies}
              value={form.batch_max_size ?? 3}
              onChange={(e) => onChange({ ...form, batch_max_size: Number(e.target.value) })}
            />
          </div>
          <div className="space-y-1.5">
            <Label htmlFor="policy-batch-min-wait">{t.policies.batchMinWaitSec}</Label>
            <Input
              id="policy-batch-min-wait"
              type="number"
              min={0}
              max={300}
              disabled={!canWritePolicies}
              value={form.batch_min_wait_sec ?? 15}
              onChange={(e) => onChange({ ...form, batch_min_wait_sec: Number(e.target.value) })}
            />
          </div>
          <div className="space-y-1.5">
            <Label htmlFor="policy-speculative-depth">{t.policies.speculativeDepth}</Label>
            <Input
              id="policy-speculative-depth"
              type="number"
              min={1}
              max={4}
              disabled={!canWritePolicies}
              value={form.speculative_depth ?? 1}
              onChange={(e) => onChange({ ...form, speculative_depth: Number(e.target.value) })}
            />
          </div>
          <div className="space-y-1.5">
            <Label>{t.policies.batchFallbackStrategy}</Label>
            <AppSelect
              layout="field"
              value={form.batch_fallback_strategy ?? 'bisect'}
              ariaLabel={t.policies.batchFallbackStrategy}
              onValueChange={(v) =>
                onChange({
                  ...form,
                  batch_fallback_strategy: v as GlobalPolicy['batch_fallback_strategy'],
                })
              }
              options={[
                { value: 'bisect', label: t.policies.batchFallbackBisect },
                { value: 'serial', label: t.policies.batchFallbackSerial },
              ]}
            />
          </div>
          <div className="space-y-1.5">
            <Label>{t.policies.batchCommitStyle}</Label>
            <AppSelect
              layout="field"
              value={form.batch_commit_style ?? 'merge'}
              ariaLabel={t.policies.batchCommitStyle}
              onValueChange={(v) =>
                onChange({
                  ...form,
                  batch_commit_style: v as GlobalPolicy['batch_commit_style'],
                })
              }
              options={[
                { value: 'merge', label: t.policies.batchCommitMerge },
                { value: 'squash', label: t.policies.batchCommitSquash },
              ]}
            />
          </div>
        </div>
      </div>
    </DomainCard>
  )
}
