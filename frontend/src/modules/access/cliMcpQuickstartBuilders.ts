export type ClientSnippetTab = 'claude' | 'codex' | 'json'
export type InstallOS = 'unix' | 'windows'
export type AuthEnv = 'browser' | 'device'

const COLLAPSE_STORAGE_KEY = 'mergerail.access.quickstartCollapsed'

export function detectDefaultInstallOS(userAgent?: string, platform?: string): InstallOS {
  const hasExplicitArg = userAgent !== undefined || platform !== undefined
  const ua = (
    userAgent ?? (hasExplicitArg ? '' : typeof navigator !== 'undefined' ? navigator.userAgent : '')
  ).toLowerCase()
  const plat = (
    platform ?? (hasExplicitArg ? '' : typeof navigator !== 'undefined' ? navigator.platform : '')
  ).toLowerCase()
  if (ua.includes('windows') || ua.includes('win64') || ua.includes('win32') || plat.includes('win')) {
    return 'windows'
  }
  return 'unix'
}

export function buildCursorMcpDeepLink(config: { url: string } | { command: string; args: string[] }): string {
  return `cursor://anysphere.cursor-deeplink/mcp/install?name=mergerail&config=${encodeURIComponent(btoa(JSON.stringify(config)))}`
}

export function buildVscodeMcpDeepLink(config: {
  name: string
  type?: 'http'
  url?: string
  command?: string
  args?: string[]
}): string {
  return `vscode:mcp/install?${encodeURIComponent(JSON.stringify(config))}`
}

export function readInitialQuickstartCollapsed(): boolean {
  if (typeof window === 'undefined') return false
  try {
    return window.localStorage.getItem(COLLAPSE_STORAGE_KEY) === 'true'
  } catch {
    return false
  }
}

export function writeQuickstartCollapsed(collapsed: boolean): void {
  try {
    window.localStorage.setItem(COLLAPSE_STORAGE_KEY, String(collapsed))
  } catch {
    // Ignore storage write errors in restricted browser contexts.
  }
}

export function buildRemoteMcpSnippets(mcpUrl: string): Record<ClientSnippetTab, string> {
  return {
    claude: `claude mcp add --transport http --scope user mergerail "${mcpUrl}"`,
    codex: `codex mcp add mergerail --url "${mcpUrl}"`,
    json: JSON.stringify({ mcpServers: { mergerail: { url: mcpUrl } } }, null, 2),
  }
}

export function buildLocalCliInstallCmd(installOS: InstallOS): string {
  return installOS === 'windows'
    ? 'irm https://raw.githubusercontent.com/GeWuYou/mergerail/main/scripts/install-cli.ps1 | iex'
    : 'curl -fsSL https://raw.githubusercontent.com/GeWuYou/mergerail/main/scripts/install-cli.sh | sh'
}

export function buildLocalCliLoginCmd(origin: string, authEnv: AuthEnv): string {
  return authEnv === 'device'
    ? `mergerail auth login --url "${origin}" --device`
    : `mergerail auth login --url "${origin}"`
}

export const LOCAL_MCP_SNIPPETS: Record<ClientSnippetTab, string> = {
  claude: 'claude mcp add --scope user mergerail -- mergerail mcp',
  codex: 'codex mcp add mergerail -- mergerail mcp',
  json: JSON.stringify({ mcpServers: { mergerail: { command: 'mergerail', args: ['mcp'] } } }, null, 2),
}
