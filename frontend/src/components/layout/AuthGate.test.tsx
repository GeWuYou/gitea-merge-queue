import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { AuthGate, buildForgeOAuthStartURL } from './AuthGate'
import { useUIStore } from '@/stores/uiStore'

describe('AuthGate Forge OAuth2 return_to preservation & glass stage', () => {
  const originalPath = window.location.pathname + window.location.search

  beforeEach(() => {
    useUIStore.getState().setLocale('en')
    useUIStore.getState().setTheme('light')
    useUIStore.getState().setAccent('cobalt')
  })

  afterEach(() => {
    cleanup()
    window.history.replaceState({}, '', originalPath || '/')
    vi.restoreAllMocks()
  })

  it('builds Forge OAuth2 start URL with return_to only for non-root relative paths and strips auth_error', () => {
    expect(buildForgeOAuthStartURL('/', '')).toBe('/api/v1/auth/oauth/forge/start')
    expect(buildForgeOAuthStartURL('/', '?auth_error=invalid_state')).toBe('/api/v1/auth/oauth/forge/start')
    expect(buildForgeOAuthStartURL('/auth/cli', '?req=abc-123')).toBe(
      '/api/v1/auth/oauth/forge/start?return_to=%2Fauth%2Fcli%3Freq%3Dabc-123',
    )
    expect(buildForgeOAuthStartURL('/auth/cli', '?req=abc-123&auth_error=invalid_state')).toBe(
      '/api/v1/auth/oauth/forge/start?return_to=%2Fauth%2Fcli%3Freq%3Dabc-123',
    )
    expect(buildForgeOAuthStartURL('/cli/authorize/abc-123', '')).toBe(
      '/api/v1/auth/oauth/forge/start?return_to=%2Fcli%2Fauthorize%2Fabc-123',
    )
    expect(buildForgeOAuthStartURL('//evil.example.com', '')).toBe('/api/v1/auth/oauth/forge/start')
    expect(buildForgeOAuthStartURL('/\\evil.example.com', '')).toBe('/api/v1/auth/oauth/forge/start')
  })

  it('appends return_to when signing in via Forge OAuth from a CLI consent URL', () => {
    window.history.replaceState({}, '', '/auth/cli?req=req-777')
    const redirectSpy = vi.fn()

    render(
      <AuthGate
        oauthForgeEnabled
        forgeType="gitea"
        adminTokenEnabled={false}
        onAuthenticated={vi.fn()}
        onOAuthRedirect={redirectSpy}
      />,
    )

    fireEvent.click(screen.getByRole('button', { name: /Sign in with Gitea/i }))
    expect(redirectSpy).toHaveBeenCalledWith(
      '/api/v1/auth/oauth/forge/start?return_to=%2Fauth%2Fcli%3Freq%3Dreq-777',
    )
  })

  it('omits return_to when signing in via Forge OAuth from root path', () => {
    window.history.replaceState({}, '', '/')
    const redirectSpy = vi.fn()

    render(
      <AuthGate
        oauthForgeEnabled
        forgeType="forgejo"
        adminTokenEnabled={false}
        onAuthenticated={vi.fn()}
        onOAuthRedirect={redirectSpy}
      />,
    )

    fireEvent.click(screen.getByRole('button', { name: /Sign in with Forgejo/i }))
    expect(redirectSpy).toHaveBeenCalledWith('/api/v1/auth/oauth/forge/start')
  })

  it('renders AppearanceMenu and gracefully falls back when WebGL is unavailable in happy-dom', async () => {
    render(
      <AuthGate
        oauthForgeEnabled
        forgeType="gitea"
        adminTokenEnabled
        onAuthenticated={vi.fn()}
      />,
    )

    expect(screen.getByRole('button', { name: /Appearance & Theme/i })).toBeInTheDocument()
    await waitFor(() => {
      expect(screen.getByTestId('auth-stage-fallback')).toBeInTheDocument()
    })
  })

  it('toggles collapsible break-glass admin token form with aria-expanded and inert synchronization', () => {
    render(
      <AuthGate
        oauthForgeEnabled
        forgeType="gitea"
        adminTokenEnabled
        onAuthenticated={vi.fn()}
      />,
    )

    const toggleBtn = screen.getByRole('button', { name: /Emergency MERGERAIL_ADMIN_TOKEN login/i })
    const collapsible = screen.getByTestId('auth-token-collapsible')
    expect(toggleBtn).toHaveAttribute('aria-expanded', 'false')
    expect(collapsible).toHaveAttribute('data-open', 'false')
    expect(collapsible).toHaveAttribute('aria-hidden', 'true')
    expect(collapsible).toHaveAttribute('inert')

    fireEvent.click(toggleBtn)
    expect(toggleBtn).toHaveAttribute('aria-expanded', 'true')
    expect(collapsible).toHaveAttribute('data-open', 'true')
    expect(collapsible).not.toHaveAttribute('aria-hidden')
    expect(collapsible).not.toHaveAttribute('inert')
  })
})
