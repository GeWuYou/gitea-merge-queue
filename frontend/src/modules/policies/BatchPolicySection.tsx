import { Layers } from 'lucide-react'
import type { GlobalPolicy } from '@/api/client'
import { DomainCard } from '@/components/ui/card'
import { AppSelect, Input, Label } from '@/components/ui/controls'
import { SettingSwitchList } from '@/components/ui/SettingSwitchList'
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
        <SettingSwitchList
          items={[
            {
              id: 'policy-batch-enabled',
              label: t.policies.batchEnabled,
              description: t.policies.batchEnabledHint,
              checked: Boolean(form.batch_enabled),
              disabled: !canWritePolicies,
              onCheckedChange: (v) => onChange({ ...form, batch_enabled: v }),
            },
          ]}
        />
        <div className="grid grid-cols-1 @md/card:grid-cols-2 @3xl/card:grid-cols-3 @5xl/card:grid-cols-5 gap-4 items-end min-w-0">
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
              disabled={!canWritePolicies}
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
              disabled={!canWritePolicies}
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
