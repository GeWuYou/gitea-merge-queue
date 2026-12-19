import { useState } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { Bot, Check, Copy, Eye, EyeOff, KeyRound, Plus, Terminal, Trash2 } from 'lucide-react'
import { api, type APITokenView, type UserRole } from '@/api/client'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { DomainCard } from '@/components/ui/card'
import {
  AppSelect,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  EmptyState,
  Input,
  Label,
  Tabs,
  TabsContent,
  TabsList,
  TabsTrigger,
} from '@/components/ui/controls'
import { formatRelativeTime } from '@/lib/utils'
import { getMessages } from '@/locales'
import { useUIStore } from '@/stores/uiStore'

type ScopePreset = 'all' | 'metrics' | 'readonly' | 'ai_operator' | 'ai_tuner'

const SCOPE_PRESET_MAP: Record<ScopePreset, string[]> = {
  all: [],
  metrics: ['metrics.read'],
  readonly: ['dashboard.read', 'queues.read', 'repos.read', 'policies.read', 'events.read'],
  ai_operator: [
    'dashboard.read',
    'queues.read',
    'queues.operate',
    'repos.read',
    'repos.write',
    'policies.read',
    'events.read',
  ],
  ai_tuner: [
    'dashboard.read',
    'queues.read',
    'queues.operate',
    'repos.read',
    'repos.write',
    'policies.read',
    'policies.write',
    'events.read',
  ],
}

export interface AccessTokensTabProps {
  tokens: readonly APITokenView[]
  isAdmin: boolean
  isOperatorOrAbove: boolean
  roleLabel: (role: UserRole) => string
}

export function AccessTokensTab({
  tokens,
  isAdmin,
  isOperatorOrAbove,
  roleLabel,
}: AccessTokensTabProps) {
  const { locale, showToast } = useUIStore()
  const t = getMessages(locale)
  const qc = useQueryClient()

  const [tokenName, setTokenName] = useState('')
  const [tokenRole, setTokenRole] = useState<UserRole>('viewer')
  const [scopePreset, setScopePreset] = useState<ScopePreset>('all')
  const [expiresDays, setExpiresDays] = useState(90)
  const [createdPlain, setCreatedPlain] = useState<string | null>(null)
  const [createdTab, setCreatedTab] = useState<'raw' | 'cli' | 'mcp'>('raw')
  const [copiedKey, setCopiedKey] = useState<string | null>(null)
  const [hideRevokedTokens, setHideRevokedTokens] = useState(true)

  const createTokenMut = useMutation({
    mutationFn: () => {
      const scopes = SCOPE_PRESET_MAP[scopePreset] ?? []
      return api.createAPIToken({
        name: tokenName.trim(),
        role: tokenRole,
        scopes,
        expires_in_days: Math.max(0, Number(expiresDays) || 0),
      })
    },
    onSuccess: (res) => {
      setTokenName('')
      setCreatedPlain(res.plain_token)
      setCreatedTab('raw')
      void qc.invalidateQueries({ queryKey: ['access-tokens'] })
    },
    onError: (e: Error) => showToast('error', e.message),
  })

  const revokeTokenMut = useMutation({
    mutationFn: (id: number) => api.revokeAPIToken(id),
    onSuccess: () => {
      showToast('success', t.access.tokenRevoked)
      void qc.invalidateQueries({ queryKey: ['access-tokens'] })
    },
    onError: (e: Error) => showToast('error', e.message),
  })

  const revokedTokenCount = tokens.filter((tok) => Boolean(tok.revoked_at)).length
  const visibleTokens =
    hideRevokedTokens && revokedTokenCount > 0 ? tokens.filter((tok) => !tok.revoked_at) : tokens

  const roleOptions = [
    { value: 'viewer', label: t.access.roleViewer },
    ...(isOperatorOrAbove ? [{ value: 'operator', label: t.access.roleOperator }] : []),
    ...(isAdmin ? [{ value: 'admin', label: t.access.roleAdmin }] : []),
  ]

  const origin = typeof window !== 'undefined' ? window.location.origin : 'https://mergerail.example.com'
  const browserCliLoginCmd = `mergerail auth login --url "${origin}"`
  const zeroSecretMcpSnippet = '{\n  "command": "mergerail",\n  "args": ["mcp"]\n}'
  const cliSnippet = createdPlain
    ? `mergerail auth login --url "${origin}" --token "${createdPlain}"\nmergerail diagnose`
    : ''
  const mcpSnippet = createdPlain
    ? JSON.stringify(
        {
          mcpServers: {
            mergerail: {
              command: 'mergerail',
              args: ['mcp'],
              env: {
                MERGERAIL_URL: origin,
                MERGERAIL_TOKEN: createdPlain,
              },
            },
          },
        },
        null,
        2,
      )
    : ''

  function applyAIPreset(preset: 'analyst' | 'operator' | 'tuner') {
    if (preset === 'analyst') {
      setTokenName((cur) => cur.trim() || 'ai-analyst-readonly')
      setTokenRole('viewer')
      setScopePreset('readonly')
    } else if (preset === 'operator') {
      setTokenName((cur) => cur.trim() || 'ai-queue-operator')
      setTokenRole('operator')
      setScopePreset('ai_operator')
    } else {
      setTokenName((cur) => cur.trim() || 'ai-policy-tuner')
      setTokenRole('admin')
      setScopePreset('ai_tuner')
    }
  }

  async function handleCopyText(key: string, text: string) {
    if (!text) return
    try {
      await navigator.clipboard.writeText(text)
      setCopiedKey(key)
      showToast('success', t.status.copied)
      window.setTimeout(() => setCopiedKey(null), 2000)
    } catch {
      showToast('error', t.status.clipboardUnavailable)
    }
  }

  return (
    <div className="space-y-5">
      <section data-testid="cli-browser-oauth-banner" className="app-surface-card relative overflow-hidden">
        <div
          className="h-0.5 w-full bg-linear-to-r from-[var(--app-primary)] via-[var(--app-accent-secondary)] to-transparent opacity-80"
          aria-hidden="true"
        />
        <div className="p-4 sm:p-5 space-y-4">
          <div className="flex items-start gap-3">
            <span
              className="inline-flex h-8 w-8 sm:h-9 sm:w-9 shrink-0 items-center justify-center rounded-lg bg-[var(--app-primary-soft)] text-[var(--app-primary-text)] border border-[var(--app-primary-border)]"
              aria-hidden="true"
            >
              <Terminal className="h-4 w-4" />
            </span>
            <div className="min-w-0 flex-1 space-y-1">
              <div className="flex flex-wrap items-center gap-2">
                <h2 className="text-[15px] sm:text-base font-semibold tracking-tight text-[var(--app-fg)] leading-snug">
                  {t.access.cliAuthBannerTitle}
                </h2>
                <Badge variant="primary" dot>
                  {t.access.cliAuthBannerBadge}
                </Badge>
              </div>
              <p className="text-xs text-[var(--app-fg-muted)] leading-relaxed">{t.access.cliAuthBannerDesc}</p>
            </div>
          </div>

          <div className="grid grid-cols-1 lg:grid-cols-2 gap-3.5 items-stretch">
            <div
              data-testid="cli-oauth-step-cmd"
              className="flex flex-col rounded-xl border border-[var(--app-border)] bg-[var(--app-surface-muted)]/35 overflow-hidden min-w-0"
            >
              <div className="flex flex-wrap items-center justify-between gap-2 px-3.5 py-2 border-b border-[var(--app-border)]/70 bg-[var(--app-surface-muted)]/55">
                <div className="flex items-center gap-2 min-w-0">
                  <span
                    className="inline-flex h-5 w-5 shrink-0 items-center justify-center rounded-full border border-[var(--app-primary-border)] bg-[var(--app-primary-soft)] text-[11px] font-semibold text-[var(--app-primary-text)] tabular-nums"
                    aria-hidden="true"
                  >
                    1
                  </span>
                  <span className="text-xs font-medium text-[var(--app-fg)] truncate">
                    {t.access.cliAuthBannerCmdLabel}
                  </span>
                </div>
                <Button
                  type="button"
                  size="sm"
                  variant="outline"
                  className="h-7 px-2.5 text-xs shrink-0"
                  onClick={() => void handleCopyText('browser-cli-cmd', browserCliLoginCmd)}
                >
                  {copiedKey === 'browser-cli-cmd' ? (
                    <Check className="h-3.5 w-3.5 text-[var(--app-success)]" />
                  ) : (
                    <Copy className="h-3.5 w-3.5" />
                  )}
                  <span>{copiedKey === 'browser-cli-cmd' ? t.status.copied : t.access.cliAuthBannerCopyCmd}</span>
                </Button>
              </div>
              <div className="flex-1 flex items-center bg-[var(--app-bg)] px-3.5 py-3 min-w-0">
                <pre className="m-0 w-full text-xs font-mono text-[var(--app-fg)] overflow-x-auto select-all leading-5">
                  {browserCliLoginCmd}
                </pre>
              </div>
              <div className="px-3.5 py-2 border-t border-[var(--app-border)]/60 text-[11px] text-[var(--app-fg-muted)] leading-snug">
                {t.access.cliAuthBannerCmdHint}
              </div>
            </div>

            <div
              data-testid="cli-oauth-step-mcp"
              className="flex flex-col rounded-xl border border-[var(--app-border)] bg-[var(--app-surface-muted)]/35 overflow-hidden min-w-0"
            >
              <div className="flex flex-wrap items-center justify-between gap-2 px-3.5 py-2 border-b border-[var(--app-border)]/70 bg-[var(--app-surface-muted)]/55">
                <div className="flex items-center gap-2 min-w-0">
                  <span
                    className="inline-flex h-5 w-5 shrink-0 items-center justify-center rounded-full border border-[var(--app-primary-border)] bg-[var(--app-primary-soft)] text-[11px] font-semibold text-[var(--app-primary-text)] tabular-nums"
                    aria-hidden="true"
                  >
                    2
                  </span>
                  <span className="text-xs font-medium text-[var(--app-fg)] truncate">
                    {t.access.cliAuthBannerMcpLabel}
                  </span>
                </div>
                <Button
                  type="button"
                  size="sm"
                  variant="outline"
                  className="h-7 px-2.5 text-xs shrink-0"
                  onClick={() => void handleCopyText('browser-mcp-json', zeroSecretMcpSnippet)}
                >
                  {copiedKey === 'browser-mcp-json' ? (
                    <Check className="h-3.5 w-3.5 text-[var(--app-success)]" />
                  ) : (
                    <Copy className="h-3.5 w-3.5" />
                  )}
                  <span>{copiedKey === 'browser-mcp-json' ? t.status.copied : t.access.cliAuthBannerCopyMcp}</span>
                </Button>
              </div>
              <div className="flex-1 flex items-center bg-[var(--app-bg)] px-3.5 py-3 min-w-0">
                <pre className="m-0 w-full text-xs font-mono text-[var(--app-fg)] overflow-x-auto select-all leading-5">
                  {zeroSecretMcpSnippet}
                </pre>
              </div>
              <div className="px-3.5 py-2 border-t border-[var(--app-border)]/60 text-[11px] text-[var(--app-fg-muted)] leading-snug">
                {t.access.cliAuthBannerMcpHint}
              </div>
            </div>
          </div>
        </div>
      </section>

      <DomainCard title={t.access.createToken} icon={KeyRound}>
        <div className="mb-4 rounded-xl border border-[var(--app-border)] bg-[var(--app-surface-muted)]/35 p-3.5 space-y-2.5">
          <div className="flex items-center gap-2 text-xs font-semibold text-[var(--app-fg)]">
            <Bot className="h-4 w-4 text-[var(--app-primary-text)]" />
            <span>{t.access.aiPresetsTitle}</span>
          </div>
          <p className="text-xs text-[var(--app-fg-muted)]">{t.access.aiPresetsHint}</p>
          <div className="flex flex-wrap gap-2">
            <Button type="button" size="sm" variant="outline" onClick={() => applyAIPreset('analyst')}>
              <span>{t.access.aiPresetAnalyst}</span>
            </Button>
            {isOperatorOrAbove && (
              <Button type="button" size="sm" variant="outline" onClick={() => applyAIPreset('operator')}>
                <span>{t.access.aiPresetOperator}</span>
              </Button>
            )}
            {isAdmin && (
              <Button type="button" size="sm" variant="outline" onClick={() => applyAIPreset('tuner')}>
                <span>{t.access.aiPresetTuner}</span>
              </Button>
            )}
          </div>
        </div>

        <form
          onSubmit={(e) => {
            e.preventDefault()
            if (!tokenName.trim()) return
            createTokenMut.mutate()
          }}
          className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-12 gap-4 items-end"
        >
          <div className="space-y-1.5 lg:col-span-3">
            <Label>{t.access.tokenName}</Label>
            <Input
              value={tokenName}
              onChange={(e) => setTokenName(e.target.value)}
              placeholder={t.access.tokenNamePlaceholder}
              required
            />
          </div>
          <div className="space-y-1.5 lg:col-span-2">
            <Label>{t.access.tokenRole}</Label>
            <AppSelect
              value={tokenRole}
              onValueChange={(v) => setTokenRole(v as UserRole)}
              options={roleOptions}
            />
          </div>
          <div className="space-y-1.5 lg:col-span-3">
            <Label>{t.access.tokenScopePreset}</Label>
            <AppSelect
              value={scopePreset}
              onValueChange={(v) => setScopePreset(v as ScopePreset)}
              options={[
                { value: 'all', label: t.access.scopeAllRole },
                { value: 'readonly', label: t.access.scopeReadOnly },
                { value: 'ai_operator', label: t.access.scopeAiOperator },
                { value: 'ai_tuner', label: t.access.scopeAiTuner },
                { value: 'metrics', label: t.access.scopeMetricsOnly },
              ]}
            />
          </div>
          <div className="space-y-1.5 lg:col-span-2">
            <Label>{t.access.tokenExpiresDays}</Label>
            <Input
              type="number"
              min={0}
              max={365}
              value={expiresDays}
              onChange={(e) => setExpiresDays(Number(e.target.value))}
            />
          </div>
          <div className="lg:col-span-2">
            <Button type="submit" className="w-full" disabled={createTokenMut.isPending || !tokenName.trim()}>
              <Plus className="h-4 w-4" />
              <span>{t.access.createToken}</span>
            </Button>
          </div>
        </form>
      </DomainCard>

      <DomainCard
        title={t.access.tabTokens}
        icon={KeyRound}
        actions={
          revokedTokenCount > 0 ? (
            <Button
              type="button"
              size="sm"
              variant={hideRevokedTokens ? 'secondary' : 'outline'}
              aria-pressed={hideRevokedTokens}
              onClick={() => setHideRevokedTokens((v) => !v)}
            >
              {hideRevokedTokens ? <Eye className="h-3.5 w-3.5" /> : <EyeOff className="h-3.5 w-3.5" />}
              <span>
                {(hideRevokedTokens ? t.access.showRevokedTokens : t.access.hideRevokedTokens).replace(
                  '{count}',
                  String(revokedTokenCount),
                )}
              </span>
            </Button>
          ) : undefined
        }
      >
        {tokens.length === 0 ? (
          <EmptyState icon={KeyRound} title={t.access.noTokens} />
        ) : visibleTokens.length === 0 ? (
          <EmptyState
            icon={KeyRound}
            title={t.access.allTokensRevokedHidden}
            action={
              <Button type="button" size="sm" variant="outline" onClick={() => setHideRevokedTokens(false)}>
                <Eye className="h-3.5 w-3.5" />
                <span>{t.access.showRevokedTokens.replace('{count}', String(revokedTokenCount))}</span>
              </Button>
            }
          />
        ) : (
          <div className="space-y-2.5">
            {visibleTokens.map((tok) => {
              const revoked = Boolean(tok.revoked_at)
              return (
                <div
                  key={tok.id}
                  className="rounded-xl border border-[var(--app-border)] bg-[var(--app-surface-muted)]/35 px-4 py-3 flex flex-col sm:flex-row sm:items-center justify-between gap-2.5"
                >
                  <div className="min-w-0 space-y-1">
                    <div className="flex items-center flex-wrap gap-2">
                      <span className="text-sm font-semibold text-[var(--app-fg)]">{tok.name}</span>
                      <Badge variant="neutral" className="font-mono text-[11px]">
                        {tok.token_prefix}…
                      </Badge>
                      <Badge variant="info">{roleLabel(tok.role)}</Badge>
                      {revoked && <Badge variant="danger">{t.access.tokenRevoked}</Badge>}
                    </div>
                    <div className="text-xs text-[var(--app-fg-muted)] flex flex-wrap gap-2">
                      <span>{tok.username}</span>
                      <span>·</span>
                      <span>{tok.scopes.length > 0 ? tok.scopes.join(', ') : t.access.scopeAllRole}</span>
                      {tok.last_used_at && (
                        <>
                          <span>·</span>
                          <span>
                            {t.access.tokenLastUsed} {formatRelativeTime(tok.last_used_at, locale)}
                          </span>
                        </>
                      )}
                    </div>
                  </div>
                  {!revoked && (
                    <Button
                      size="sm"
                      variant="danger"
                      className="w-full sm:w-auto shrink-0"
                      onClick={() => revokeTokenMut.mutate(tok.id)}
                      disabled={revokeTokenMut.isPending}
                    >
                      <Trash2 className="h-3.5 w-3.5" />
                      <span>{t.access.tokenRevoke}</span>
                    </Button>
                  )}
                </div>
              )
            })}
          </div>
        )}
      </DomainCard>

      <Dialog open={Boolean(createdPlain)} onOpenChange={(open) => !open && setCreatedPlain(null)}>
        <DialogContent className="w-[min(94vw,38rem)]">
          <DialogHeader>
            <DialogTitle>{t.access.tokenCreatedTitle}</DialogTitle>
            <DialogDescription>{t.access.tokenCreatedDesc}</DialogDescription>
          </DialogHeader>

          <Tabs
            value={createdTab}
            onValueChange={(v) => setCreatedTab(v as 'raw' | 'cli' | 'mcp')}
            className="mt-4 space-y-3"
          >
            <TabsList className="w-full justify-start">
              <TabsTrigger value="raw">
                <KeyRound className="h-3.5 w-3.5" />
                <span>{t.access.tokenTabRaw}</span>
              </TabsTrigger>
              <TabsTrigger value="cli">
                <Terminal className="h-3.5 w-3.5" />
                <span>{t.access.tokenTabCli}</span>
              </TabsTrigger>
              <TabsTrigger value="mcp">
                <Bot className="h-3.5 w-3.5" />
                <span>{t.access.tokenTabMcp}</span>
              </TabsTrigger>
            </TabsList>

            <TabsContent value="raw" className="space-y-2">
              <div className="flex flex-col sm:flex-row items-stretch sm:items-center gap-2">
                <code className="flex-1 min-w-0 rounded-lg border border-[var(--app-border)] bg-[var(--app-surface-muted)] px-3 py-2 text-xs font-mono break-all select-all">
                  {createdPlain}
                </code>
                <Button
                  size="sm"
                  variant="outline"
                  onClick={() => createdPlain && void handleCopyText('raw', createdPlain)}
                  className="shrink-0"
                >
                  {copiedKey === 'raw' ? (
                    <Check className="h-3.5 w-3.5 text-[var(--app-success)]" />
                  ) : (
                    <Copy className="h-3.5 w-3.5" />
                  )}
                  <span>{copiedKey === 'raw' ? t.status.copied : t.status.copy}</span>
                </Button>
              </div>
            </TabsContent>

            <TabsContent value="cli" className="space-y-2">
              <pre className="rounded-lg border border-[var(--app-border)] bg-[var(--app-surface-muted)] p-3 text-xs font-mono overflow-x-auto select-all">
                {cliSnippet}
              </pre>
              <div className="flex justify-end">
                <Button size="sm" variant="outline" onClick={() => void handleCopyText('cli', cliSnippet)}>
                  {copiedKey === 'cli' ? (
                    <Check className="h-3.5 w-3.5 text-[var(--app-success)]" />
                  ) : (
                    <Copy className="h-3.5 w-3.5" />
                  )}
                  <span>{copiedKey === 'cli' ? t.status.copied : t.status.copy}</span>
                </Button>
              </div>
            </TabsContent>

            <TabsContent value="mcp" className="space-y-2">
              <pre className="rounded-lg border border-[var(--app-border)] bg-[var(--app-surface-muted)] p-3 text-xs font-mono overflow-x-auto select-all">
                {mcpSnippet}
              </pre>
              <div className="flex justify-end">
                <Button size="sm" variant="outline" onClick={() => void handleCopyText('mcp', mcpSnippet)}>
                  {copiedKey === 'mcp' ? (
                    <Check className="h-3.5 w-3.5 text-[var(--app-success)]" />
                  ) : (
                    <Copy className="h-3.5 w-3.5" />
                  )}
                  <span>{copiedKey === 'mcp' ? t.status.copied : t.status.copy}</span>
                </Button>
              </div>
            </TabsContent>
          </Tabs>

          <DialogFooter className="mt-4">
            <Button onClick={() => setCreatedPlain(null)}>{t.status.close}</Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  )
}
