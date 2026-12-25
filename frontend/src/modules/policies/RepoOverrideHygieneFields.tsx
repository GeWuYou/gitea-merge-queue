import { AppSelect, Input, Label } from '@/components/ui/controls'
import type { getMessages } from '@/locales'

type TriSelectValue = 'inherit' | 'true' | 'false'

interface RepoOverrideHygieneFieldsProps {
  autoReadySkipFailedCI: TriSelectValue
  prCommandsEnabled: TriSelectValue
  botAuthors: string
  authorPriorityWeights: string
  t: ReturnType<typeof getMessages>
  onChangeAutoReadySkipFailedCI: (v: TriSelectValue) => void
  onChangePRCommandsEnabled: (v: TriSelectValue) => void
  onChangeBotAuthors: (v: string) => void
  onChangeAuthorPriorityWeights: (v: string) => void
}

export function RepoOverrideHygieneFields({
  autoReadySkipFailedCI,
  prCommandsEnabled,
  botAuthors,
  authorPriorityWeights,
  t,
  onChangeAutoReadySkipFailedCI,
  onChangePRCommandsEnabled,
  onChangeBotAuthors,
  onChangeAuthorPriorityWeights,
}: RepoOverrideHygieneFieldsProps) {
  const triOptions = [
    { value: 'inherit', label: t.policies.inheritGlobal },
    { value: 'true', label: t.policies.optionTrue },
    { value: 'false', label: t.policies.optionFalse },
  ]
  return (
    <>
      <div className="space-y-1.5">
        <Label>{t.policies.overrideAutoReadySkipFailedCI}</Label>
        <AppSelect
          layout="field"
          value={autoReadySkipFailedCI}
          ariaLabel={t.policies.overrideAutoReadySkipFailedCI}
          onValueChange={(v) => onChangeAutoReadySkipFailedCI(v as TriSelectValue)}
          options={triOptions}
        />
      </div>
      <div className="space-y-1.5">
        <Label>{t.policies.overridePRCommandsEnabled}</Label>
        <AppSelect
          layout="field"
          value={prCommandsEnabled}
          ariaLabel={t.policies.overridePRCommandsEnabled}
          onValueChange={(v) => onChangePRCommandsEnabled(v as TriSelectValue)}
          options={triOptions}
        />
      </div>
      <div className="space-y-1.5 @md/card:col-span-2">
        <Label htmlFor="ov-bot-authors">{t.policies.overrideBotAuthors}</Label>
        <Input
          id="ov-bot-authors"
          value={botAuthors}
          placeholder={t.policies.inheritGlobalPlaceholder}
          onChange={(e) => onChangeBotAuthors(e.target.value)}
        />
      </div>
      <div className="space-y-1.5 @md/card:col-span-2">
        <Label htmlFor="ov-author-priority-weights">{t.policies.overrideAuthorPriorityWeights}</Label>
        <textarea
          id="ov-author-priority-weights"
          rows={2}
          value={authorPriorityWeights}
          placeholder={t.policies.inheritGlobalPlaceholder}
          onChange={(e) => onChangeAuthorPriorityWeights(e.target.value)}
          className="flex w-full rounded-lg border border-[var(--app-border-control)] bg-[var(--app-surface)] px-3 py-1.5 font-mono text-xs text-[var(--app-fg)] placeholder:text-[var(--app-fg-faint)] shadow-2xs transition-colors focus-visible:outline-none focus-visible:border-[var(--app-primary)] focus-visible:ring-2 focus-visible:ring-[var(--app-ring)]"
        />
      </div>
    </>
  )
}
