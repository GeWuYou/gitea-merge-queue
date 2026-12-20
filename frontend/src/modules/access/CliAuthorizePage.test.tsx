import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { MemoryRouter, Route, Routes } from 'react-router-dom'
import { api, ApiError, type CLIAuthRequestView, type UserRole } from '@/api/client'
import { CliAuthorizePage } from './CliAuthorizePage'
import { isSafeLoopbackCallbackURL, isSafeOAuthCallbackURL } from './cliAuthorizeHelpers'
import { useUIStore } from '@/stores/uiStore'

function mockAuthUser(role: UserRole, caps: string[]) {
  vi.spyOn(api, 'getAuthStatus').mockResolvedValue({
    auth_required: true,
    authenticated: true,
    user: {
      id: '0195b4e2-3d9a-7000-8000-000000000001',
      username: role === 'admin' ? 'alice' : 'bob',
      display_name: role === 'admin' ? 'Alice' : 'Bob',
      role,
      source: 'gitea_oauth',
      disabled: false,
      created_at: '2026-01-01T00:00:00Z',
    },
    capabilities: caps,
  })
}

function renderConsent(initialEntry: string, onLoopbackRedirect?: (url: string) => void) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return render(
    <MemoryRouter initialEntries={[initialEntry]}>
      <QueryClientProvider client={client}>
        <Routes>
          <Route path="/auth/cli" element={<CliAuthorizePage onLoopbackRedirect={onLoopbackRedirect} />} />
          <Route
            path="/cli/authorize/:requestId"
            element={<CliAuthorizePage onLoopbackRedirect={onLoopbackRedirect} />}
          />
          <Route path="/access" element={<div data-testid="access-page">Access</div>} />
        </Routes>
      </QueryClientProvider>
    </MemoryRouter>,
  )
}

describe('isSafeLoopbackCallbackURL', () => {
  it('accepts only strict http loopback /callback URLs with unprivileged ports', () => {
    expect(isSafeLoopbackCallbackURL('http://127.0.0.1:45678/callback?code=abc&state=xyz')).toBe(true)
    expect(isSafeLoopbackCallbackURL('http://127.0.0.1:1024/callback?code=abc')).toBe(true)
    expect(isSafeLoopbackCallbackURL('http://127.0.0.1:65535/callback?code=abc')).toBe(true)
    expect(isSafeLoopbackCallbackURL('http://localhost:45678/callback?code=abc')).toBe(true)
    expect(isSafeLoopbackCallbackURL('http://[::1]:45678/callback?code=abc')).toBe(true)

    expect(isSafeLoopbackCallbackURL('https://127.0.0.1:45678/callback?code=abc')).toBe(false)
    expect(isSafeLoopbackCallbackURL('https://evil.example.com/callback?code=abc')).toBe(false)
    expect(isSafeLoopbackCallbackURL('http://127.0.0.1.evil.com:45678/callback')).toBe(false)
    const withUserInfo = new URL('http://127.0.0.1:45678/callback?code=abc')
    withUserInfo.username = 'alice'
    withUserInfo.password = 'pw'
    expect(isSafeLoopbackCallbackURL(withUserInfo.toString())).toBe(false)
    expect(isSafeLoopbackCallbackURL('http://127.0.0.1:45678/other?code=abc')).toBe(false)
    expect(isSafeLoopbackCallbackURL('http://127.0.0.1:45678/callback/#frag')).toBe(false)
    expect(isSafeLoopbackCallbackURL('http://127.0.0.1:45678/callback?code=abc#frag')).toBe(false)
    expect(isSafeLoopbackCallbackURL('http://127.0.0.1:45678/callback#')).toBe(false)
    expect(isSafeLoopbackCallbackURL('http://127.0.0.1:80/callback?code=abc')).toBe(false)
    expect(isSafeLoopbackCallbackURL('http://127.0.0.1:1023/callback?code=abc')).toBe(false)
    expect(isSafeLoopbackCallbackURL('http://127.0.0.1/callback?code=abc')).toBe(false)
    expect(isSafeLoopbackCallbackURL('javascript:alert(1)')).toBe(false)
    expect(isSafeLoopbackCallbackURL('')).toBe(false)
    expect(isSafeLoopbackCallbackURL(undefined)).toBe(false)
  })
})

describe('isSafeOAuthCallbackURL', () => {
  it('accepts validated loopback http with port, https, and allowlisted IDE schemes while rejecting unsafe URLs', () => {
    expect(isSafeOAuthCallbackURL('http://127.0.0.1:45678/oauth/callback?code=abc&state=xyz')).toBe(true)
    expect(isSafeOAuthCallbackURL('http://localhost:3334/cb?code=abc')).toBe(true)
    expect(isSafeOAuthCallbackURL('http://[::1]:54321/callback?code=abc')).toBe(true)
    expect(isSafeOAuthCallbackURL('https://claude.ai/api/mcp/auth_callback?code=abc')).toBe(true)
    expect(isSafeOAuthCallbackURL('cursor://anysphere.cursor-retrieval/oauth/callback?code=abc')).toBe(true)
    expect(isSafeOAuthCallbackURL('vscode://mcp/callback?code=abc')).toBe(true)
    expect(isSafeOAuthCallbackURL('vscode-insiders://mcp/callback?code=abc')).toBe(true)
    expect(isSafeOAuthCallbackURL('windsurf://mcp/callback?code=abc')).toBe(true)
    expect(isSafeOAuthCallbackURL('antigravity://oauth/callback?code=abc')).toBe(true)
    expect(isSafeOAuthCallbackURL('claude://oauth/callback?code=abc')).toBe(true)

    expect(isSafeOAuthCallbackURL('javascript:alert(1)')).toBe(false)
    expect(isSafeOAuthCallbackURL('data:text/html,<script>alert(1)</script>')).toBe(false)
    expect(isSafeOAuthCallbackURL('http://evil.example.com:8080/callback?code=abc')).toBe(false)
    expect(isSafeOAuthCallbackURL('http://127.0.0.1/callback?code=abc')).toBe(false)
    const oauthWithUserInfo = new URL('https://claude.ai/callback?code=abc')
    oauthWithUserInfo.username = 'alice'
    oauthWithUserInfo.password = 'pw'
    expect(isSafeOAuthCallbackURL(oauthWithUserInfo.toString())).toBe(false)
    expect(isSafeOAuthCallbackURL('https://claude.ai/callback?code=abc#frag')).toBe(false)
    expect(isSafeOAuthCallbackURL('cursor://host/callback#frag')).toBe(false)
    expect(isSafeOAuthCallbackURL('evilscheme://steal?code=abc')).toBe(false)
    expect(isSafeOAuthCallbackURL('')).toBe(false)
    expect(isSafeOAuthCallbackURL(undefined)).toBe(false)
  })
})

describe('CliAuthorizePage', () => {
  beforeEach(() => {
    useUIStore.getState().setLocale('en')
    mockAuthUser('admin', [
      'dashboard.read',
      'queues.read',
      'queues.operate',
      'repos.read',
      'repos.write',
      'policies.read',
      'policies.write',
      'events.read',
      'metrics.read',
      'system.update',
      'users.manage',
    ])
  })

  afterEach(() => {
    cleanup()
    vi.restoreAllMocks()
  })

  it('renders pending loopback request from ?req=, applies requested_preset, approves and redirects safely', async () => {
    const reqView: CLIAuthRequestView = {
      request_id: 'req-loop-1',
      user_code: 'ABCD-2345',
      client_name: 'mergerail CLI (macbook)',
      requested_ip: '127.0.0.1',
      requested_preset: 'operator',
      mode: 'loopback',
      status: 'pending',
      expires_at: '2026-12-19T16:00:00Z',
    }
    vi.spyOn(api, 'getCLIAuthRequest').mockResolvedValue(reqView)
    const approveSpy = vi.spyOn(api, 'approveCLIAuthRequest').mockResolvedValue({
      ok: true,
      mode: 'loopback',
      callback_url: 'http://127.0.0.1:49152/callback?code=one-time&state=req-loop-1',
    })
    const redirectSpy = vi.fn()

    renderConsent('/auth/cli?req=req-loop-1', redirectSpy)

    expect(await screen.findByTestId('cli-auth-user-code')).toHaveTextContent('ABCD-2345')
    expect(screen.getByText('mergerail CLI (macbook)')).toBeInTheDocument()
    expect(screen.getByText('Loopback PKCE')).toBeInTheDocument()

    // Approve button submits operator preset scopes and triggers safe loopback redirect
    fireEvent.click(screen.getByRole('button', { name: /Approve Access/i }))

    await waitFor(() => {
      expect(approveSpy).toHaveBeenCalledWith('req-loop-1', {
        role: 'operator',
        scopes: [
          'dashboard.read',
          'queues.read',
          'queues.operate',
          'repos.read',
          'repos.write',
          'policies.read',
          'events.read',
        ],
        expires_in_days: 30,
      })
      expect(redirectSpy).toHaveBeenCalledWith('http://127.0.0.1:49152/callback?code=one-time&state=req-loop-1')
    })

    expect(screen.getByText(/Authorized — redirecting back to local CLI/i)).toBeInTheDocument()
    expect(screen.getByRole('link', { name: /Complete local callback/i })).toHaveAttribute(
      'href',
      'http://127.0.0.1:49152/callback?code=one-time&state=req-loop-1',
    )
  })

  it('blocks unsafe non-loopback callback URLs returned on approve', async () => {
    vi.spyOn(api, 'getCLIAuthRequest').mockResolvedValue({
      request_id: 'req-bad-cb',
      user_code: 'EFGH-6789',
      client_name: 'cli-client',
      requested_ip: '127.0.0.1',
      mode: 'loopback',
      status: 'pending',
      expires_at: '2026-12-19T16:00:00Z',
    })
    vi.spyOn(api, 'approveCLIAuthRequest').mockResolvedValue({
      ok: true,
      mode: 'loopback',
      callback_url: 'https://evil.example.com/steal?code=leak',
    })
    const redirectSpy = vi.fn()

    renderConsent('/cli/authorize/req-bad-cb', redirectSpy)

    expect(await screen.findByTestId('cli-auth-user-code')).toHaveTextContent('EFGH-6789')
    fireEvent.click(screen.getByRole('button', { name: /Approve Access/i }))

    expect(await screen.findByText(/Blocked unsafe callback URL/i)).toBeInTheDocument()
    expect(redirectSpy).not.toHaveBeenCalled()
  })

  it('renders device completion card on device-mode approve without redirecting', async () => {
    vi.spyOn(api, 'getCLIAuthRequest').mockResolvedValue({
      request_id: 'req-dev-1',
      user_code: 'WXYZ-9876',
      client_name: 'ssh-devbox',
      requested_ip: '10.0.0.8',
      requested_preset: 'analyst',
      mode: 'device',
      status: 'pending',
      expires_at: '2026-12-19T16:00:00Z',
    })
    vi.spyOn(api, 'approveCLIAuthRequest').mockResolvedValue({
      ok: true,
      mode: 'device',
    })
    const redirectSpy = vi.fn()

    renderConsent('/cli/authorize/req-dev-1', redirectSpy)

    expect(await screen.findByTestId('cli-auth-user-code')).toHaveTextContent('WXYZ-9876')
    expect(screen.getByText('Device Polling')).toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: /Approve Access/i }))

    expect(await screen.findByText('Authorization completed')).toBeInTheDocument()
    expect(redirectSpy).not.toHaveBeenCalled()
  })

  it('handles deny flow cleanly', async () => {
    vi.spyOn(api, 'getCLIAuthRequest').mockResolvedValue({
      request_id: 'req-deny-1',
      user_code: 'DENY-2345',
      client_name: 'unknown-host',
      requested_ip: '198.51.100.7',
      mode: 'device',
      status: 'pending',
      expires_at: '2026-12-19T16:00:00Z',
    })
    const denySpy = vi.spyOn(api, 'denyCLIAuthRequest').mockResolvedValue({ ok: true, message: 'denied' })

    renderConsent('/auth/cli?req=req-deny-1')

    expect(await screen.findByTestId('cli-auth-user-code')).toHaveTextContent('DENY-2345')
    fireEvent.click(screen.getByRole('button', { name: /^Deny$/i }))

    await waitFor(() => {
      expect(denySpy).toHaveBeenCalledWith('req-deny-1')
      expect(screen.getByText('Authorization request denied')).toBeInTheDocument()
    })
  })

  it('clamps preset and role cap to signed-in viewer role', async () => {
    vi.restoreAllMocks()
    mockAuthUser('viewer', ['dashboard.read', 'queues.read', 'repos.read', 'policies.read', 'events.read'])
    vi.spyOn(api, 'getCLIAuthRequest').mockResolvedValue({
      request_id: 'req-clamp-1',
      user_code: 'CLMP-4567',
      client_name: 'viewer-cli',
      requested_ip: '127.0.0.1',
      requested_preset: 'tuner',
      mode: 'device',
      status: 'pending',
      expires_at: '2026-12-19T16:00:00Z',
    })
    const approveSpy = vi.spyOn(api, 'approveCLIAuthRequest').mockResolvedValue({ ok: true, mode: 'device' })

    renderConsent('/auth/cli?req=req-clamp-1')

    expect(await screen.findByTestId('cli-auth-user-code')).toHaveTextContent('CLMP-4567')
    expect(screen.queryByRole('button', { name: /Queue Ops/i })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /Auto-Tuning/i })).not.toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: /Approve Access/i }))
    await waitFor(() => {
      expect(approveSpy).toHaveBeenCalledWith(
        'req-clamp-1',
        expect.objectContaining({
          role: 'viewer',
        }),
      )
    })
  })

  it('renders expired, missing req, and 404 states clearly', async () => {
    renderConsent('/auth/cli')
    expect(screen.getByText('Missing authorization request ID')).toBeInTheDocument()
    cleanup()

    vi.spyOn(api, 'getCLIAuthRequest').mockResolvedValue({
      request_id: 'req-exp-1',
      user_code: 'EXPD-2345',
      client_name: 'old-cli',
      requested_ip: '127.0.0.1',
      mode: 'device',
      status: 'expired',
      expires_at: '2026-12-19T12:00:00Z',
    })
    renderConsent('/auth/cli?req=req-exp-1')
    expect(await screen.findByText('Authorization request expired')).toBeInTheDocument()
    cleanup()

    vi.spyOn(api, 'getCLIAuthRequest').mockRejectedValue(new ApiError(404, 'not_found', 'not found'))
    renderConsent('/auth/cli?req=missing-id')
    expect(await screen.findByText('Authorization request not found')).toBeInTheDocument()
  })

  it('renders oauth_redirect request without user code, shows resource/redirect URI, and approves to IDE scheme', async () => {
    vi.spyOn(api, 'getCLIAuthRequest').mockResolvedValue({
      request_id: 'req-oauth-1',
      user_code: '',
      client_name: 'Cursor MCP Client',
      requested_ip: '127.0.0.1',
      requested_preset: 'analyst',
      mode: 'oauth_redirect',
      status: 'pending',
      oauth_resource: 'https://mergerail.example.com/mcp',
      redirect_uri: 'cursor://anysphere.cursor-retrieval/oauth/callback',
      expires_at: '2026-12-19T16:00:00Z',
    })
    const approveSpy = vi.spyOn(api, 'approveCLIAuthRequest').mockResolvedValue({
      ok: true,
      mode: 'oauth_redirect',
      callback_url: 'cursor://anysphere.cursor-retrieval/oauth/callback?code=oauth-code&state=s1',
    })
    const redirectSpy = vi.fn()

    renderConsent('/auth/cli?req=req-oauth-1', redirectSpy)

    expect(await screen.findByText('Cursor MCP Client')).toBeInTheDocument()
    expect(screen.queryByTestId('cli-auth-user-code')).not.toBeInTheDocument()
    expect(
      screen.getByText(
        /Review the client and requested capabilities before issuing a revocable OAuth 2.1 MCP session/i,
      ),
    ).toBeInTheDocument()
    expect(screen.getByText('MCP OAuth 2.1 (PKCE)')).toBeInTheDocument()
    expect(screen.getByText('https://mergerail.example.com/mcp')).toBeInTheDocument()
    expect(screen.getByText('cursor://anysphere.cursor-retrieval/oauth/callback')).toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: /Approve Access/i }))

    await waitFor(() => {
      expect(approveSpy).toHaveBeenCalledWith('req-oauth-1', expect.objectContaining({ role: 'viewer' }))
      expect(redirectSpy).toHaveBeenCalledWith(
        'cursor://anysphere.cursor-retrieval/oauth/callback?code=oauth-code&state=s1',
      )
    })

    expect(screen.getByText(/Authorized — returning to MCP client/i)).toBeInTheDocument()
    expect(screen.getByRole('link', { name: /Return to MCP Client/i })).toHaveAttribute(
      'href',
      'cursor://anysphere.cursor-retrieval/oauth/callback?code=oauth-code&state=s1',
    )
  })

  it('blocks unsafe callback URL on oauth_redirect approve and redirects safely on oauth_redirect deny', async () => {
    vi.spyOn(api, 'getCLIAuthRequest').mockResolvedValue({
      request_id: 'req-oauth-bad',
      user_code: '',
      client_name: 'Suspicious MCP Client',
      requested_ip: '127.0.0.1',
      mode: 'oauth_redirect',
      status: 'pending',
      oauth_resource: 'https://mergerail.example.com/mcp',
      redirect_uri: 'http://evil.example.com/cb',
      expires_at: '2026-12-19T16:00:00Z',
    })
    vi.spyOn(api, 'approveCLIAuthRequest').mockResolvedValue({
      ok: true,
      mode: 'oauth_redirect',
      callback_url: 'javascript:alert(1)',
    })
    const redirectSpy = vi.fn()

    renderConsent('/auth/cli?req=req-oauth-bad', redirectSpy)
    expect(await screen.findByText('Suspicious MCP Client')).toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: /Approve Access/i }))
    expect(await screen.findByText(/Blocked unsafe callback URL/i)).toBeInTheDocument()
    expect(redirectSpy).not.toHaveBeenCalled()
    cleanup()

    vi.spyOn(api, 'getCLIAuthRequest').mockResolvedValue({
      request_id: 'req-oauth-deny',
      user_code: '',
      client_name: 'Claude Desktop',
      requested_ip: '127.0.0.1',
      mode: 'oauth_redirect',
      status: 'pending',
      oauth_resource: 'https://mergerail.example.com/mcp',
      redirect_uri: 'https://claude.ai/api/mcp/auth_callback',
      expires_at: '2026-12-19T16:00:00Z',
    })
    vi.spyOn(api, 'denyCLIAuthRequest').mockResolvedValue({
      ok: true,
      message: 'denied',
      callback_url: 'https://claude.ai/api/mcp/auth_callback?error=access_denied&state=s2',
    })
    const denyRedirectSpy = vi.fn()

    renderConsent('/auth/cli?req=req-oauth-deny', denyRedirectSpy)
    expect(await screen.findByText('Claude Desktop')).toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: /^Deny$/i }))
    await waitFor(() => {
      expect(denyRedirectSpy).toHaveBeenCalledWith(
        'https://claude.ai/api/mcp/auth_callback?error=access_denied&state=s2',
      )
    })
    expect(screen.getByText(/Authorization denied — returning to your MCP client/i)).toBeInTheDocument()
    expect(screen.getByRole('link', { name: /Return to MCP Client/i })).toHaveAttribute(
      'href',
      'https://claude.ai/api/mcp/auth_callback?error=access_denied&state=s2',
    )
  })
})
