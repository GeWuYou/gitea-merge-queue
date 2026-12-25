import { useRef, useState } from 'react'
import { Check, ChevronDown, Copy, ExternalLink, Laptop, Terminal } from 'lucide-react'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { AppCollapsible } from '@/components/ui/collapsible'
import { AppScrollArea } from '@/components/ui/controls'
import { useCopyWithFeedback } from '@/lib/useCopyWithFeedback'
import { cn } from '@/lib/utils'
import { getMessages } from '@/locales'
import { useUIStore } from '@/stores/uiStore'
import {
  buildCursorMcpDeepLink,
  buildLocalCliInstallCmd,
  buildLocalCliLoginCmd,
  buildRemoteMcpSnippets,
  buildVscodeMcpDeepLink,
  detectDefaultInstallOS,
  LOCAL_MCP_SNIPPETS,
  readInitialQuickstartCollapsed,
  writeQuickstartCollapsed,
  type AuthEnv,
  type ClientSnippetTab,
  type InstallOS,
} from './cliMcpQuickstartBuilders'

type QuickstartMode = 'remote_mcp' | 'local_cli'

interface CopySnippetRowProps {
  text: string
  copied: boolean
  ariaLabel: string
  alignStart?: boolean
  onCopy: () => void
}

function CopySnippetRow({ text, copied, ariaLabel, alignStart = false, onCopy }: CopySnippetRowProps) {
  return (
    <div
      className={cn(
        'bg-[var(--app-bg)] border border-[var(--app-border)]/80 rounded-lg px-3 py-2 flex gap-2 min-w-0',
        alignStart ? 'items-start sm:items-center' : 'items-center',
      )}
    >
      <AppScrollArea orientation="horizontal" className="min-w-0 flex-1">
        <pre className="m-0 font-mono text-xs text-[var(--app-fg)] leading-5 select-all whitespace-pre">{text}</pre>
      </AppScrollArea>
      <Button
        type="button"
        size="iconSm"
        variant="ghost"
        className="h-7 w-7 shrink-0"
        aria-label={ariaLabel}
        onClick={onCopy}
      >
        {copied ? <Check className="h-3.5 w-3.5 text-[var(--app-success)]" /> : <Copy className="h-3.5 w-3.5" />}
      </Button>
    </div>
  )
}

interface CliMcpQuickstartCardProps {
  origin: string
  onOpenSessions: () => void
}

export function CliMcpQuickstartCard({ origin, onOpenSessions }: CliMcpQuickstartCardProps) {
  const locale = useUIStore((s) => s.locale)
  const t = getMessages(locale)

  const [collapsed, setCollapsed] = useState<boolean>(readInitialQuickstartCollapsed)
  const collapseTriggerRef = useRef<HTMLButtonElement | null>(null)
  const [mode, setMode] = useState<QuickstartMode>('remote_mcp')
  const [remoteClient, setRemoteClient] = useState<ClientSnippetTab>('claude')
  const [installOS, setInstallOS] = useState<InstallOS>(() => detectDefaultInstallOS())
  const [authEnv, setAuthEnv] = useState<AuthEnv>('browser')
  const [localClient, setLocalClient] = useState<ClientSnippetTab>('claude')
  const { copiedKey, handleCopy } = useCopyWithFeedback(t.status.copied, t.status.clipboardUnavailable)

  const mcpUrl = `${origin}/mcp`
  const remoteSnippets = buildRemoteMcpSnippets(mcpUrl)
  const installCmd = buildLocalCliInstallCmd(installOS)
  const loginCmd = buildLocalCliLoginCmd(origin, authEnv)
  const localSnippets = LOCAL_MCP_SNIPPETS

  function toggleCollapsed() {
    setCollapsed((prev) => {
      const next = !prev
      writeQuickstartCollapsed(next)
      return next
    })
  }

  const pillClass = (active: boolean) =>
    cn(
      'rounded-md px-2 sm:px-2.5 py-1 text-xs font-medium transition-all cursor-pointer whitespace-nowrap text-center truncate',
      active
        ? 'bg-[var(--app-surface)] text-[var(--app-primary-text)] shadow-2xs'
        : 'text-[var(--app-fg-muted)] hover:text-[var(--app-fg)]',
    )

  return (
    <section data-testid="cli-mcp-quickstart-card" className="app-surface-card overflow-hidden">
      <div
        className="h-0.5 w-full bg-linear-to-r from-[var(--app-primary)] via-[var(--app-accent-secondary)] to-transparent opacity-80"
        aria-hidden="true"
      />
      <div className="px-4 py-3.5 sm:px-5 sm:py-4">
        {/* Header */}
        <div className="flex flex-col sm:flex-row sm:items-start sm:justify-between gap-2.5">
          <div className="flex items-start gap-2.5 sm:gap-3 min-w-0 flex-1">
            <span
              className="inline-flex h-8 w-8 sm:h-9 sm:w-9 shrink-0 items-center justify-center rounded-lg bg-[var(--app-primary-soft)] text-[var(--app-primary-text)] border border-[var(--app-primary-border)]"
              aria-hidden="true"
            >
              <Terminal className="h-4 w-4" />
            </span>
            <div className="min-w-0 flex-1">
              <div className="flex flex-wrap items-center gap-2">
                <h2 className="text-[15px] sm:text-base font-semibold tracking-tight text-[var(--app-fg)] leading-snug">
                  {t.access.quickstartTitle}
                </h2>
                <Badge variant="primary" dot>
                  {t.access.quickstartBadge}
                </Badge>
              </div>
              <AppCollapsible open={collapsed} testId="quickstart-collapsed-hint">
                <p className="text-xs text-[var(--app-fg-muted)] mt-1 leading-relaxed">
                  {t.access.quickstartCollapsedHint}
                </p>
              </AppCollapsible>
            </div>
          </div>

          <div className="flex flex-wrap items-center gap-1.5">
            <Button type="button" size="sm" variant="ghost" onClick={onOpenSessions}>
              <Laptop className="h-3.5 w-3.5" />
              <span>{t.access.quickstartManageSessions}</span>
            </Button>
            <Button
              ref={collapseTriggerRef}
              type="button"
              size="sm"
              variant="ghost"
              aria-expanded={!collapsed}
              data-testid="quickstart-collapse-toggle"
              onClick={toggleCollapsed}
            >
              <ChevronDown
                className={cn(
                  'h-3.5 w-3.5 transition-transform duration-[var(--app-motion-ui)] ease-[var(--app-motion-easing)]',
                  !collapsed && 'rotate-180',
                )}
              />
              <span>{collapsed ? t.access.quickstartExpand : t.access.quickstartCollapse}</span>
            </Button>
          </div>
        </div>

        {/* Expanded body */}
        <AppCollapsible open={!collapsed} triggerRef={collapseTriggerRef} testId="quickstart-body-collapsible">
          <div className="mt-4 space-y-4">
            {/* Segmented Mode Switcher */}
            <div
              data-testid="quickstart-mode-switcher"
              className="grid grid-cols-2 sm:inline-flex items-center gap-1 w-full sm:w-auto max-w-full rounded-xl border border-[var(--app-border)] bg-[var(--app-surface-muted)] p-1"
            >
              <button
                type="button"
                aria-pressed={mode === 'remote_mcp'}
                onClick={() => setMode('remote_mcp')}
                className={cn(
                  'rounded-lg px-2.5 sm:px-3 py-1.5 text-xs font-medium transition-all cursor-pointer whitespace-nowrap text-center truncate',
                  mode === 'remote_mcp'
                    ? 'bg-[var(--app-surface)] text-[var(--app-primary-text)] shadow-xs'
                    : 'text-[var(--app-fg-muted)] hover:text-[var(--app-fg)]',
                )}
              >
                {t.access.quickstartModeRemoteMcp}
              </button>
              <button
                type="button"
                aria-pressed={mode === 'local_cli'}
                onClick={() => setMode('local_cli')}
                className={cn(
                  'rounded-lg px-2.5 sm:px-3 py-1.5 text-xs font-medium transition-all cursor-pointer whitespace-nowrap text-center truncate',
                  mode === 'local_cli'
                    ? 'bg-[var(--app-surface)] text-[var(--app-primary-text)] shadow-xs'
                    : 'text-[var(--app-fg-muted)] hover:text-[var(--app-fg)]',
                )}
              >
                {t.access.quickstartModeLocalCli}
              </button>
            </div>

            {mode === 'remote_mcp' ? (
              <div className="space-y-3.5">
                {/* Endpoint row */}
                <div className="flex flex-wrap items-center gap-2 min-w-0">
                  <span className="text-xs font-medium text-[var(--app-fg-muted)]">
                    {t.access.quickstartEndpointLabel}
                  </span>
                  <div className="flex items-center gap-1.5 rounded-lg bg-[var(--app-bg)] border border-[var(--app-border)]/80 px-2.5 py-1 min-w-0 max-w-full">
                    <AppScrollArea orientation="horizontal" className="min-w-0 flex-1">
                      <code className="block whitespace-nowrap font-mono text-xs text-[var(--app-fg)] select-all">
                        {mcpUrl}
                      </code>
                    </AppScrollArea>
                    <Button
                      type="button"
                      size="iconSm"
                      variant="ghost"
                      className="h-6 w-6 shrink-0"
                      aria-label={t.access.quickstartCopyEndpoint}
                      onClick={() => void handleCopy('remote-endpoint', mcpUrl)}
                    >
                      {copiedKey === 'remote-endpoint' ? (
                        <Check className="h-3.5 w-3.5 text-[var(--app-success)]" />
                      ) : (
                        <Copy className="h-3.5 w-3.5" />
                      )}
                    </Button>
                  </div>
                </div>

                {/* Primary One-Click IDE Deep Links */}
                <div className="flex flex-wrap items-center gap-2">
                  <Button asChild size="sm">
                    <a href={buildCursorMcpDeepLink({ url: mcpUrl })} data-testid="mcp-deeplink-cursor">
                      <ExternalLink className="h-3.5 w-3.5" />
                      <span>{t.access.quickstartAddCursor}</span>
                    </a>
                  </Button>
                  <Button asChild size="sm" variant="outline">
                    <a
                      href={buildVscodeMcpDeepLink({ name: 'mergerail', type: 'http', url: mcpUrl })}
                      data-testid="mcp-deeplink-vscode"
                    >
                      <ExternalLink className="h-3.5 w-3.5" />
                      <span>{t.access.quickstartAddVscode}</span>
                    </a>
                  </Button>
                </div>

                {/* CLI Agent & Manual JSON Switcher */}
                <div className="space-y-2">
                  <div className="grid grid-cols-3 sm:inline-flex items-center gap-1 w-full sm:w-auto rounded-lg bg-[var(--app-surface-muted)] p-0.5 border border-[var(--app-border)]/70 max-w-full">
                    <button
                      type="button"
                      aria-pressed={remoteClient === 'claude'}
                      onClick={() => setRemoteClient('claude')}
                      className={pillClass(remoteClient === 'claude')}
                    >
                      {t.access.quickstartClientClaudeCode}
                    </button>
                    <button
                      type="button"
                      aria-pressed={remoteClient === 'codex'}
                      onClick={() => setRemoteClient('codex')}
                      className={pillClass(remoteClient === 'codex')}
                    >
                      {t.access.quickstartClientCodex}
                    </button>
                    <button
                      type="button"
                      aria-pressed={remoteClient === 'json'}
                      onClick={() => setRemoteClient('json')}
                      className={pillClass(remoteClient === 'json')}
                    >
                      {t.access.quickstartClientJson}
                    </button>
                  </div>

                  <CopySnippetRow
                    text={remoteSnippets[remoteClient]}
                    copied={copiedKey === `remote-${remoteClient}`}
                    ariaLabel={remoteClient === 'json' ? t.access.quickstartCopyJson : t.access.quickstartCopyCommand}
                    alignStart
                    onCopy={() => void handleCopy(`remote-${remoteClient}`, remoteSnippets[remoteClient])}
                  />
                </div>
              </div>
            ) : (
              <ol className="space-y-4">
                {/* Step 1: Install CLI */}
                <li data-testid="cli-quickstart-step-install" className="flex items-start gap-3 min-w-0">
                  <span
                    className="inline-flex h-6 w-6 shrink-0 items-center justify-center rounded-full border border-[var(--app-primary-border)] bg-[var(--app-primary-soft)] text-xs font-semibold text-[var(--app-primary-text)] tabular-nums mt-0.5"
                    aria-hidden="true"
                  >
                    1
                  </span>
                  <div className="min-w-0 flex-1 space-y-2">
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <span className="text-xs font-semibold text-[var(--app-fg)]">
                        {t.access.quickstartStepInstall}
                      </span>
                      <div className="inline-flex flex-wrap items-center gap-1 rounded-lg bg-[var(--app-surface-muted)] p-0.5 border border-[var(--app-border)]/70">
                        <button
                          type="button"
                          aria-pressed={installOS === 'unix'}
                          onClick={() => setInstallOS('unix')}
                          className={pillClass(installOS === 'unix')}
                        >
                          {t.access.quickstartOsUnix}
                        </button>
                        <button
                          type="button"
                          aria-pressed={installOS === 'windows'}
                          onClick={() => setInstallOS('windows')}
                          className={pillClass(installOS === 'windows')}
                        >
                          {t.access.quickstartOsWindows}
                        </button>
                      </div>
                    </div>
                    <CopySnippetRow
                      text={installCmd}
                      copied={copiedKey === `install-${installOS}`}
                      ariaLabel={t.access.quickstartCopyCommand}
                      onCopy={() => void handleCopy(`install-${installOS}`, installCmd)}
                    />
                  </div>
                </li>

                {/* Step 2: Sign In */}
                <li data-testid="cli-quickstart-step-login" className="flex items-start gap-3 min-w-0">
                  <span
                    className="inline-flex h-6 w-6 shrink-0 items-center justify-center rounded-full border border-[var(--app-primary-border)] bg-[var(--app-primary-soft)] text-xs font-semibold text-[var(--app-primary-text)] tabular-nums mt-0.5"
                    aria-hidden="true"
                  >
                    2
                  </span>
                  <div className="min-w-0 flex-1 space-y-2">
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <span className="text-xs font-semibold text-[var(--app-fg)]">{t.access.quickstartStepLogin}</span>
                      <div className="inline-flex flex-wrap items-center gap-1 rounded-lg bg-[var(--app-surface-muted)] p-0.5 border border-[var(--app-border)]/70">
                        <button
                          type="button"
                          aria-pressed={authEnv === 'browser'}
                          onClick={() => setAuthEnv('browser')}
                          className={pillClass(authEnv === 'browser')}
                        >
                          {t.access.quickstartAuthBrowser}
                        </button>
                        <button
                          type="button"
                          aria-pressed={authEnv === 'device'}
                          onClick={() => setAuthEnv('device')}
                          className={pillClass(authEnv === 'device')}
                        >
                          {t.access.quickstartAuthDevice}
                        </button>
                      </div>
                    </div>
                    <CopySnippetRow
                      text={loginCmd}
                      copied={copiedKey === `login-${authEnv}`}
                      ariaLabel={t.access.quickstartCopyCommand}
                      onCopy={() => void handleCopy(`login-${authEnv}`, loginCmd)}
                    />
                  </div>
                </li>

                {/* Step 3: Local MCP (Optional) */}
                <li data-testid="cli-quickstart-step-local-mcp" className="flex items-start gap-3 min-w-0">
                  <span
                    className="inline-flex h-6 w-6 shrink-0 items-center justify-center rounded-full border border-[var(--app-primary-border)] bg-[var(--app-primary-soft)] text-xs font-semibold text-[var(--app-primary-text)] tabular-nums mt-0.5"
                    aria-hidden="true"
                  >
                    3
                  </span>
                  <div className="min-w-0 flex-1 space-y-2.5">
                    <span className="block text-xs font-semibold text-[var(--app-fg)]">
                      {t.access.quickstartStepLocalMcp}
                    </span>

                    <div className="flex flex-wrap items-center gap-2">
                      <Button asChild size="sm">
                        <a
                          href={buildCursorMcpDeepLink({ command: 'mergerail', args: ['mcp'] })}
                          data-testid="local-mcp-deeplink-cursor"
                        >
                          <ExternalLink className="h-3.5 w-3.5" />
                          <span>{t.access.quickstartAddCursor}</span>
                        </a>
                      </Button>
                      <Button asChild size="sm" variant="outline">
                        <a
                          href={buildVscodeMcpDeepLink({ name: 'mergerail', command: 'mergerail', args: ['mcp'] })}
                          data-testid="local-mcp-deeplink-vscode"
                        >
                          <ExternalLink className="h-3.5 w-3.5" />
                          <span>{t.access.quickstartAddVscode}</span>
                        </a>
                      </Button>
                    </div>

                    <div className="space-y-2">
                      <div className="grid grid-cols-3 sm:inline-flex items-center gap-1 w-full sm:w-auto rounded-lg bg-[var(--app-surface-muted)] p-0.5 border border-[var(--app-border)]/70 max-w-full">
                        <button
                          type="button"
                          aria-pressed={localClient === 'claude'}
                          onClick={() => setLocalClient('claude')}
                          className={pillClass(localClient === 'claude')}
                        >
                          {t.access.quickstartClientClaudeCode}
                        </button>
                        <button
                          type="button"
                          aria-pressed={localClient === 'codex'}
                          onClick={() => setLocalClient('codex')}
                          className={pillClass(localClient === 'codex')}
                        >
                          {t.access.quickstartClientCodex}
                        </button>
                        <button
                          type="button"
                          aria-pressed={localClient === 'json'}
                          onClick={() => setLocalClient('json')}
                          className={pillClass(localClient === 'json')}
                        >
                          {t.access.quickstartClientJson}
                        </button>
                      </div>

                      <CopySnippetRow
                        text={localSnippets[localClient]}
                        copied={copiedKey === `local-${localClient}`}
                        ariaLabel={
                          localClient === 'json' ? t.access.quickstartCopyJson : t.access.quickstartCopyCommand
                        }
                        alignStart
                        onCopy={() => void handleCopy(`local-${localClient}`, localSnippets[localClient])}
                      />
                    </div>
                  </div>
                </li>
              </ol>
            )}
          </div>
        </AppCollapsible>
      </div>
    </section>
  )
}
