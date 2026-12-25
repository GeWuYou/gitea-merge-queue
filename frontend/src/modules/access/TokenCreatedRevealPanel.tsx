import { useState } from 'react'
import { Check, Copy } from 'lucide-react'
import { Button } from '@/components/ui/button'
import {
  AppScrollArea,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  Tabs,
  TabsContent,
  TabsList,
  TabsTrigger,
} from '@/components/ui/controls'
import { useCopyWithFeedback } from '@/lib/useCopyWithFeedback'
import { getMessages } from '@/locales'
import { useUIStore } from '@/stores/uiStore'

type RevealSnippetTab = 'bearer' | 'prometheus' | 'cli' | 'mcp_http'

interface TokenCreatedRevealPanelProps {
  plainToken: string
  origin: string
  onClose: () => void
  title?: string
  description?: string
}

export function TokenCreatedRevealPanel({
  plainToken,
  origin,
  onClose,
  title,
  description,
}: TokenCreatedRevealPanelProps) {
  const locale = useUIStore((s) => s.locale)
  const t = getMessages(locale)
  const [revealTab, setRevealTab] = useState<RevealSnippetTab>('bearer')
  const { copiedKey, handleCopy } = useCopyWithFeedback(t.status.copied, t.status.clipboardUnavailable)

  let promHost = 'mergerail.example.com'
  let promScheme = 'https'
  try {
    const parsed = new URL(origin)
    promHost = parsed.host
    promScheme = parsed.protocol.replace(':', '')
  } catch {
    // Keep fallback host/scheme when origin is not a full URL.
  }

  const snippets: Record<RevealSnippetTab, { text: string; ariaLabel: string; compact?: boolean }> = {
    bearer: {
      text: `Authorization: Bearer ${plainToken}`,
      ariaLabel: t.access.quickstartCopyCommand,
      compact: true,
    },
    prometheus: {
      text: [
        'scrape_configs:',
        '  - job_name: mergerail',
        `    scheme: ${promScheme}`,
        '    metrics_path: /metrics',
        '    authorization:',
        '      type: Bearer',
        `      credentials: "${plainToken}"`,
        '    static_configs:',
        `      - targets: ["${promHost}"]`,
      ].join('\n'),
      ariaLabel: t.access.quickstartCopyCommand,
    },
    cli: {
      text: `mergerail auth login --url "${origin}" --token "${plainToken}"\nmergerail diagnose`,
      ariaLabel: t.access.quickstartCopyCommand,
    },
    mcp_http: {
      text: JSON.stringify(
        {
          mcpServers: {
            mergerail: {
              url: `${origin}/mcp`,
              headers: {
                Authorization: `Bearer ${plainToken}`,
              },
            },
          },
        },
        null,
        2,
      ),
      ariaLabel: t.access.quickstartCopyJson,
    },
  }

  return (
    <div className="space-y-4">
      <DialogHeader>
        <DialogTitle>{title ?? t.access.tokenCreatedTitle}</DialogTitle>
        <DialogDescription>{description ?? t.access.tokenCreatedDesc}</DialogDescription>
      </DialogHeader>

      <div className="rounded-xl border border-[var(--app-primary-border)] bg-[var(--app-primary-soft)]/45 p-3 flex flex-col sm:flex-row items-stretch sm:items-center gap-2 min-w-0">
        <AppScrollArea orientation="horizontal" className="min-w-0 flex-1">
          <code
            data-testid="created-plain-token"
            className="block font-mono text-xs text-[var(--app-fg)] break-all select-all"
          >
            {plainToken}
          </code>
        </AppScrollArea>
        <Button
          type="button"
          size="sm"
          variant="outline"
          className="shrink-0"
          onClick={() => void handleCopy('plain', plainToken)}
        >
          {copiedKey === 'plain' ? (
            <Check className="h-3.5 w-3.5 text-[var(--app-success)]" />
          ) : (
            <Copy className="h-3.5 w-3.5" />
          )}
          <span>{copiedKey === 'plain' ? t.status.copied : t.status.copy}</span>
        </Button>
      </div>

      <Tabs value={revealTab} onValueChange={(v) => setRevealTab(v as RevealSnippetTab)} className="space-y-3">
        <TabsList className="grid grid-cols-2 sm:inline-flex w-full sm:w-auto">
          <TabsTrigger value="bearer">{t.access.tokenTabBearer}</TabsTrigger>
          <TabsTrigger value="prometheus">{t.access.tokenTabPrometheus}</TabsTrigger>
          <TabsTrigger value="cli">{t.access.tokenTabCli}</TabsTrigger>
          <TabsTrigger value="mcp_http">{t.access.tokenTabMcpHttp}</TabsTrigger>
        </TabsList>

        {(Object.keys(snippets) as RevealSnippetTab[]).map((tabKey) => {
          const item = snippets[tabKey]
          return (
            <TabsContent key={tabKey} value={tabKey} className="space-y-2">
              <div
                className={
                  item.compact
                    ? 'bg-[var(--app-bg)] border border-[var(--app-border)] rounded-lg px-3 py-2 flex items-center gap-2 min-w-0'
                    : 'bg-[var(--app-bg)] border border-[var(--app-border)] rounded-lg p-3 flex items-start gap-2 min-w-0'
                }
              >
                <AppScrollArea orientation="horizontal" className="min-w-0 flex-1">
                  <pre className="m-0 text-xs font-mono text-[var(--app-fg)] leading-5 select-all whitespace-pre">
                    {item.text}
                  </pre>
                </AppScrollArea>
                <Button
                  type="button"
                  size="iconSm"
                  variant="ghost"
                  className="h-7 w-7 shrink-0"
                  aria-label={item.ariaLabel}
                  onClick={() => void handleCopy(tabKey, item.text)}
                >
                  {copiedKey === tabKey ? (
                    <Check className="h-3.5 w-3.5 text-[var(--app-success)]" />
                  ) : (
                    <Copy className="h-3.5 w-3.5" />
                  )}
                </Button>
              </div>
            </TabsContent>
          )
        })}
      </Tabs>

      <DialogFooter>
        <Button type="button" onClick={onClose}>
          {t.status.close}
        </Button>
      </DialogFooter>
    </div>
  )
}
