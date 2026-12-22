import type { GlobalPolicy } from '@/api/client'
import { Input, Label, Switch } from '@/components/ui/controls'
import type { getMessages } from '@/locales'

interface GlobalPolicyHygieneFieldsProps {
  form: GlobalPolicy
  canWritePolicies: boolean
  botAuthorsText: string
  authorPriorityWeightsText: string
  t: ReturnType<typeof getMessages>
  onChangeForm: (next: GlobalPolicy) => void
  onChangeBotAuthors: (value: string) => void
  onChangeAuthorPriorityWeights: (value: string) => void
}

export function GlobalPolicyHygieneFields({
  form,
  canWritePolicies,
  botAuthorsText,
  authorPriorityWeightsText,
  t,
  onChangeForm,
  onChangeBotAuthors,
  onChangeAuthorPriorityWeights,
}: GlobalPolicyHygieneFieldsProps) {
  return (
    <div className="space-y-4">
      <div className="grid grid-cols-1 md:grid-cols-2 gap-3 min-w-0">
        <div className="flex items-start justify-between gap-3 rounded-xl border border-[var(--app-border)] bg-[var(--app-surface-muted)]/40 p-3.5 sm:p-4 min-w-0">
          <div className="min-w-0 space-y-1">
            <div className="text-sm font-medium text-[var(--app-fg)]">{t.policies.autoReadySkipFailedCI}</div>
            <p className="text-xs text-[var(--app-fg-muted)] leading-relaxed">{t.policies.autoReadySkipFailedCIHint}</p>
          </div>
          <Switch
            checked={Boolean(form.auto_ready_skip_failed_ci)}
            disabled={!canWritePolicies}
            aria-label={t.policies.autoReadySkipFailedCI}
            onCheckedChange={(v) => onChangeForm({ ...form, auto_ready_skip_failed_ci: v })}
          />
        </div>
        <div className="flex items-start justify-between gap-3 rounded-xl border border-[var(--app-border)] bg-[var(--app-surface-muted)]/40 p-3.5 sm:p-4 min-w-0">
          <div className="min-w-0 space-y-1">
            <div className="text-sm font-medium text-[var(--app-fg)]">{t.policies.prCommandsEnabled}</div>
            <p className="text-xs text-[var(--app-fg-muted)] leading-relaxed">{t.policies.prCommandsEnabledHint}</p>
          </div>
          <Switch
            checked={form.pr_commands_enabled ?? true}
            disabled={!canWritePolicies}
            aria-label={t.policies.prCommandsEnabled}
            onCheckedChange={(v) => onChangeForm({ ...form, pr_commands_enabled: v })}
          />
        </div>
      </div>

      <div className="grid grid-cols-1 md:grid-cols-2 gap-4 min-w-0">
        <div className="space-y-1.5">
          <Label htmlFor="policy-bot-authors">{t.policies.botAuthors}</Label>
          <Input
            id="policy-bot-authors"
            disabled={!canWritePolicies}
            value={botAuthorsText}
            onChange={(e) => onChangeBotAuthors(e.target.value)}
            placeholder="renovate[bot], dependabot[bot]"
          />
          <p className="text-xs text-[var(--app-fg-muted)]">{t.policies.botAuthorsHint}</p>
        </div>
        <div className="space-y-1.5">
          <Label htmlFor="policy-author-priority-weights">{t.policies.authorPriorityWeights}</Label>
          <textarea
            id="policy-author-priority-weights"
            rows={3}
            disabled={!canWritePolicies}
            value={authorPriorityWeightsText}
            onChange={(e) => onChangeAuthorPriorityWeights(e.target.value)}
            placeholder={'renovate[bot]=95\ndependabot[bot]=90\nrelease-bot=10'}
            className="flex w-full rounded-lg border border-[var(--app-border-control)] bg-[var(--app-surface)] px-3 py-2 font-mono text-xs text-[var(--app-fg)] placeholder:text-[var(--app-fg-faint)] shadow-2xs transition-colors focus-visible:outline-none focus-visible:border-[var(--app-primary)] focus-visible:ring-2 focus-visible:ring-[var(--app-ring)] disabled:opacity-50"
          />
          <p className="text-xs text-[var(--app-fg-muted)]">{t.policies.authorPriorityWeightsHint}</p>
        </div>
      </div>
    </div>
  )
}
