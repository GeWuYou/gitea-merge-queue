import { AppSelect, Input, Label } from '@/components/ui/controls'
import type { getMessages } from '@/locales'

type TriSelectValue = 'inherit' | 'true' | 'false'

interface RepoOverrideCIResilienceFieldsProps {
  ciQueueWaitTimeoutMin: string
  ciEarlyFailFast: TriSelectValue
  ciFlakyRetryMax: string
  ciFlakyRetryMaxFailedJobs: string
  ciFlakyRetryJobPatterns: string
  runnerBackpressureEnabled: TriSelectValue
  runnerBackpressureThreshold: string
  t: ReturnType<typeof getMessages>
  onChangeQueueWaitTimeoutMin: (v: string) => void
  onChangeEarlyFailFast: (v: TriSelectValue) => void
  onChangeFlakyRetryMax: (v: string) => void
  onChangeFlakyRetryMaxFailedJobs: (v: string) => void
  onChangeFlakyRetryJobPatterns: (v: string) => void
  onChangeRunnerBackpressureEnabled: (v: TriSelectValue) => void
  onChangeRunnerBackpressureThreshold: (v: string) => void
}

export function RepoOverrideCIResilienceFields({
  ciQueueWaitTimeoutMin,
  ciEarlyFailFast,
  ciFlakyRetryMax,
  ciFlakyRetryMaxFailedJobs,
  ciFlakyRetryJobPatterns,
  runnerBackpressureEnabled,
  runnerBackpressureThreshold,
  t,
  onChangeQueueWaitTimeoutMin,
  onChangeEarlyFailFast,
  onChangeFlakyRetryMax,
  onChangeFlakyRetryMaxFailedJobs,
  onChangeFlakyRetryJobPatterns,
  onChangeRunnerBackpressureEnabled,
  onChangeRunnerBackpressureThreshold,
}: RepoOverrideCIResilienceFieldsProps) {
  return (
    <>
      <div className="space-y-1.5">
        <Label>{t.policies.overrideCIEarlyFailFast}</Label>
        <AppSelect
          layout="field"
          value={ciEarlyFailFast}
          ariaLabel={t.policies.overrideCIEarlyFailFast}
          onValueChange={(v) => onChangeEarlyFailFast(v as TriSelectValue)}
          options={[
            { value: 'inherit', label: t.policies.inheritGlobal },
            { value: 'true', label: t.policies.optionTrue },
            { value: 'false', label: t.policies.optionFalse },
          ]}
        />
      </div>
      <div className="space-y-1.5">
        <Label htmlFor="ov-ci-queue-wait">{t.policies.overrideCIQueueWaitTimeoutMin}</Label>
        <Input
          id="ov-ci-queue-wait"
          type="number"
          min={0}
          max={1440}
          value={ciQueueWaitTimeoutMin}
          placeholder={t.policies.inheritGlobalPlaceholder}
          onChange={(e) => onChangeQueueWaitTimeoutMin(e.target.value)}
        />
      </div>
      <div className="space-y-1.5">
        <Label htmlFor="ov-ci-flaky-max">{t.policies.overrideCIFlakyRetryMax}</Label>
        <Input
          id="ov-ci-flaky-max"
          type="number"
          min={0}
          max={3}
          value={ciFlakyRetryMax}
          placeholder={t.policies.inheritGlobalPlaceholder}
          onChange={(e) => onChangeFlakyRetryMax(e.target.value)}
        />
      </div>
      <div className="space-y-1.5">
        <Label htmlFor="ov-ci-flaky-max-jobs">{t.policies.overrideCIFlakyRetryMaxFailedJobs}</Label>
        <Input
          id="ov-ci-flaky-max-jobs"
          type="number"
          min={1}
          max={5}
          value={ciFlakyRetryMaxFailedJobs}
          placeholder={t.policies.inheritGlobalPlaceholder}
          onChange={(e) => onChangeFlakyRetryMaxFailedJobs(e.target.value)}
        />
      </div>
      <div className="space-y-1.5 @md/card:col-span-2">
        <Label htmlFor="ov-ci-flaky-patterns">{t.policies.overrideCIFlakyRetryJobPatterns}</Label>
        <Input
          id="ov-ci-flaky-patterns"
          value={ciFlakyRetryJobPatterns}
          placeholder={t.policies.inheritGlobalPlaceholder}
          onChange={(e) => onChangeFlakyRetryJobPatterns(e.target.value)}
        />
      </div>
      <div className="space-y-1.5">
        <Label>{t.policies.overrideRunnerBackpressureEnabled}</Label>
        <AppSelect
          layout="field"
          value={runnerBackpressureEnabled}
          ariaLabel={t.policies.overrideRunnerBackpressureEnabled}
          onValueChange={(v) => onChangeRunnerBackpressureEnabled(v as TriSelectValue)}
          options={[
            { value: 'inherit', label: t.policies.inheritGlobal },
            { value: 'true', label: t.policies.optionTrue },
            { value: 'false', label: t.policies.optionFalse },
          ]}
        />
      </div>
      <div className="space-y-1.5">
        <Label htmlFor="ov-runner-bp-threshold">{t.policies.overrideRunnerBackpressureThreshold}</Label>
        <Input
          id="ov-runner-bp-threshold"
          type="number"
          min={1}
          max={200}
          value={runnerBackpressureThreshold}
          placeholder={t.policies.inheritGlobalPlaceholder}
          onChange={(e) => onChangeRunnerBackpressureThreshold(e.target.value)}
        />
      </div>
    </>
  )
}
