import { Activity, Check, Copy } from 'lucide-react'
import type { ForgeProbeResponse, SystemSettingsResponse } from '@/api/client'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { DomainCard } from '@/components/ui/card'
import { Input, Label } from '@/components/ui/controls'
import { getMessages, type Locale } from '@/locales'
import { WebhookDeliveriesSection } from './WebhookDeliveriesSection'

export function SettingsDiagnosticsSection({
  data,
  locale,
  copiedKey,
  probeResult,
  probePending,
  onCopy,
  onProbe,
}: {
  data: SystemSettingsResponse
  locale: Locale
  copiedKey: string | null
  probeResult: ForgeProbeResponse | null
  probePending: boolean
  onCopy: (key: string, value: string) => void
  onProbe: () => void
}) {
  const t = getMessages(locale)
  return (
    <>
      <DomainCard
        title={t.settings.diagnostics.endpointsTitle}
        description={t.settings.sections.diagnosticsDesc}
        icon={Activity}
      >
        <div className="space-y-4">
          <div className="space-y-1.5">
            <Label htmlFor="settings-webhook-url">{t.settings.diagnostics.webhookUrl}</Label>
            <div className="flex items-center gap-2 min-w-0">
              <Input id="settings-webhook-url" readOnly value={data.webhook_url} className="font-mono text-xs" />
              <Button
                type="button"
                variant="outline"
                size="icon"
                aria-label={`${t.settings.copyValue}: ${t.settings.diagnostics.webhookUrl}`}
                onClick={() => onCopy('webhook', data.webhook_url)}
              >
                {copiedKey === 'webhook' ? <Check className="h-4 w-4" /> : <Copy className="h-4 w-4" />}
              </Button>
            </div>
          </div>
          <div className="space-y-1.5">
            <Label htmlFor="settings-oauth-callback-url">{t.settings.diagnostics.oauthCallbackUrl}</Label>
            <div className="flex items-center gap-2 min-w-0">
              <Input
                id="settings-oauth-callback-url"
                readOnly
                value={data.oauth_callback_url}
                className="font-mono text-xs"
              />
              <Button
                type="button"
                variant="outline"
                size="icon"
                aria-label={`${t.settings.copyValue}: ${t.settings.diagnostics.oauthCallbackUrl}`}
                onClick={() => onCopy('oauth', data.oauth_callback_url)}
              >
                {copiedKey === 'oauth' ? <Check className="h-4 w-4" /> : <Copy className="h-4 w-4" />}
              </Button>
            </div>
          </div>
        </div>
      </DomainCard>

      <DomainCard title={t.settings.diagnostics.runtimeTitle}>
        <dl className="grid grid-cols-1 sm:grid-cols-2 gap-4 text-sm min-w-0">
          <div className="rounded-xl border border-[var(--app-border)] bg-[var(--app-surface-muted)]/40 p-3.5 min-w-0">
            <dt className="text-xs text-[var(--app-fg-muted)]">{t.settings.diagnostics.forgeType}</dt>
            <dd className="mt-1 font-mono font-medium text-[var(--app-fg)] break-all">{data.forge_type}</dd>
          </div>
          <div className="rounded-xl border border-[var(--app-border)] bg-[var(--app-surface-muted)]/40 p-3.5 min-w-0">
            <dt className="text-xs text-[var(--app-fg-muted)]">{t.settings.diagnostics.authMode}</dt>
            <dd className="mt-1 font-medium text-[var(--app-fg)]">
              {t.settings.diagnostics.authModes[data.auth_mode]}
            </dd>
          </div>
          <div className="rounded-xl border border-[var(--app-border)] bg-[var(--app-surface-muted)]/40 p-3.5 min-w-0 sm:col-span-2">
            <dt className="text-xs text-[var(--app-fg-muted)]">{t.settings.diagnostics.forgeUrl}</dt>
            <dd className="mt-1 font-mono text-xs text-[var(--app-fg)] break-all">{data.forge_url}</dd>
          </div>
          <div className="rounded-xl border border-[var(--app-border)] bg-[var(--app-surface-muted)]/40 p-3.5 min-w-0 sm:col-span-2">
            <dt className="text-xs text-[var(--app-fg-muted)]">{t.settings.diagnostics.sqlitePath}</dt>
            <dd className="mt-1 font-mono text-xs text-[var(--app-fg)] break-all">{data.sqlite_path}</dd>
          </div>
          <div className="rounded-xl border border-[var(--app-border)] bg-[var(--app-surface-muted)]/40 p-3.5 min-w-0 sm:col-span-2">
            <dt className="text-xs text-[var(--app-fg-muted)]">{t.settings.diagnostics.envPrStatusRepos}</dt>
            <dd className="mt-1.5 flex flex-wrap gap-1.5">
              {data.env_pr_status_repos.length === 0 ? (
                <span className="text-xs text-[var(--app-fg-muted)]">
                  {t.settings.diagnostics.envPrStatusReposNone}
                </span>
              ) : (
                data.env_pr_status_repos.map((r) => (
                  <Badge key={r} variant="neutral" className="font-mono">
                    {r}
                  </Badge>
                ))
              )}
            </dd>
          </div>
        </dl>
      </DomainCard>

      <DomainCard
        title={t.settings.diagnostics.probeTitle}
        description={t.settings.diagnostics.probeDesc}
        contentClassName={probeResult ? undefined : 'hidden'}
        actions={
          <Button type="button" size="sm" variant="outline" disabled={probePending} onClick={onProbe}>
            <Activity className="h-3.5 w-3.5" />
            <span>{probePending ? t.settings.diagnostics.probing : t.settings.diagnostics.probeBtn}</span>
          </Button>
        }
      >
        {probeResult && (
          <div
            data-testid="forge-probe-result"
            className="rounded-xl border border-[var(--app-border)] bg-[var(--app-surface-muted)]/40 p-3.5 flex flex-wrap items-center gap-2.5 text-xs"
          >
            <Badge variant={probeResult.ok ? 'success' : 'danger'} dot>
              {probeResult.ok ? t.settings.diagnostics.probeOk : t.settings.diagnostics.probeFail}
            </Badge>
            <Badge variant="neutral" className="font-mono">
              {t.settings.diagnostics.probeLatency.replace('{ms}', String(probeResult.latency_ms))}
            </Badge>
            {probeResult.bot_login && (
              <Badge variant="info" className="font-mono">
                {t.settings.diagnostics.probeBot.replace('{login}', probeResult.bot_login)}
              </Badge>
            )}
            {probeResult.message && !probeResult.ok && (
              <span className="text-[var(--app-danger)] break-all">{probeResult.message}</span>
            )}
          </div>
        )}
      </DomainCard>

      <WebhookDeliveriesSection locale={locale} />
    </>
  )
}
