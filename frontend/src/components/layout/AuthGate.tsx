import { useState } from 'react'
import { ChevronDown, ChevronUp, Fingerprint, GitBranch, Lock, Moon, Sun } from 'lucide-react'
import { api, ApiError } from '@/api/client'
import { BrandMark } from '@/components/branding/BrandMark'
import { Button } from '@/components/ui/button'
import { Card, CardContent } from '@/components/ui/card'
import { Input, Label, TooltipProvider } from '@/components/ui/controls'
import { LocaleMenu } from './LocaleMenu'
import { formatWebAuthnError, getPasskeyAssertion, isPasskeySupported } from '@/lib/webauthn'
import { getMessages } from '@/locales'
import { useUIStore } from '@/stores/uiStore'

interface AuthGateProps {
  oauthForgeEnabled?: boolean
  forgeType?: string
  adminTokenEnabled?: boolean
  passkeyEnabled?: boolean
  passkeyAvailable?: boolean
  onAuthenticated: () => void
  onOAuthRedirect?: (url: string) => void
}

export function buildForgeOAuthStartURL(pathname: string, search: string): string {
  const rawPath = pathname || '/'
  if (!rawPath.startsWith('/') || rawPath.startsWith('//') || rawPath.includes('\\')) {
    return '/api/v1/auth/oauth/forge/start'
  }
  const params = new URLSearchParams(search || '')
  params.delete('auth_error')
  const cleanSearch = params.toString()
  const target = cleanSearch ? `${rawPath}?${cleanSearch}` : rawPath
  if (target === '/') {
    return '/api/v1/auth/oauth/forge/start'
  }
  return `/api/v1/auth/oauth/forge/start?return_to=${encodeURIComponent(target)}`
}

export function AuthGate({
  oauthForgeEnabled = false,
  forgeType = 'gitea',
  adminTokenEnabled = true,
  passkeyEnabled = false,
  passkeyAvailable = false,
  onAuthenticated,
  onOAuthRedirect,
}: AuthGateProps) {
  const { locale, theme, toggleTheme } = useUIStore()
  const t = getMessages(locale)
  const forgeDisplayName = forgeType === 'forgejo' ? 'Forgejo' : 'Gitea'
  const showPasskeyButton = passkeyEnabled && passkeyAvailable && isPasskeySupported()
  const hasPrimaryAuth = showPasskeyButton || oauthForgeEnabled
  const [token, setToken] = useState('')
  const [error, setError] = useState(() => {
    if (typeof window === 'undefined') return ''
    const params = new URLSearchParams(window.location.search)
    const errCode = params.get('auth_error')
    return errCode ? `${t.auth.oauthError.replace('{forge}', forgeDisplayName)}: ${errCode}` : ''
  })
  const [loading, setLoading] = useState(false)
  const [passkeyLoading, setPasskeyLoading] = useState(false)
  const [showTokenForm, setShowTokenForm] = useState(!hasPrimaryAuth)

  async function handleSubmit(e: React.FormEvent) {
    e.preventDefault()
    setError('')
    setLoading(true)
    try {
      await api.login(token.trim())
      onAuthenticated()
    } catch (err) {
      setError(err instanceof ApiError ? t.auth.invalid : String(err))
    } finally {
      setLoading(false)
    }
  }

  async function handlePasskeyLogin() {
    setError('')
    setPasskeyLoading(true)
    try {
      const challenge = await api.beginPasskeyLogin()
      const assertion = await getPasskeyAssertion(challenge.public_key)
      await api.finishPasskeyLogin(challenge.challenge_id, assertion)
      onAuthenticated()
    } catch (err) {
      setError(formatWebAuthnError(err, t.auth))
    } finally {
      setPasskeyLoading(false)
    }
  }

  function handleForgeOAuth() {
    const startUrl =
      typeof window === 'undefined'
        ? '/api/v1/auth/oauth/forge/start'
        : buildForgeOAuthStartURL(window.location.pathname, window.location.search)
    if (onOAuthRedirect) {
      onOAuthRedirect(startUrl)
      return
    }
    window.location.href = startUrl
  }

  return (
    <TooltipProvider>
      <div className="min-h-dvh flex flex-col items-center justify-center p-5 app-canvas-bg relative">
        <div className="absolute top-5 right-5 flex items-center gap-1.5">
          <LocaleMenu />
          <Button variant="ghost" size="icon" onClick={toggleTheme} aria-label={t.appearance.toggleTheme}>
            {theme === 'dark' ? <Sun className="h-4 w-4" /> : <Moon className="h-4 w-4" />}
          </Button>
        </div>

        <Card className="w-full max-w-md overflow-hidden">
          <div
            className="px-6 pt-6 pb-5 border-b border-[var(--app-border)]"
            style={{ backgroundImage: 'var(--app-hero-wash)' }}
          >
            <div className="flex items-center gap-3.5">
              <BrandMark className="h-11 w-11 shrink-0 rounded-xl shadow-xs" />
            <div>
              <h1 className="text-lg font-semibold tracking-tight text-[var(--app-fg)]">{t.brand}</h1>
              <p className="text-xs text-[var(--app-fg-muted)] mt-0.5">{t.auth.title}</p>
            </div>
          </div>
        </div>
        <CardContent className="p-6 space-y-5">
          <p className="text-sm text-[var(--app-fg-muted)] leading-relaxed">{t.auth.desc}</p>

          {error && (
            <div
              role="alert"
              className="rounded-lg border border-[var(--app-danger-border)] bg-[var(--app-danger-soft)] px-3 py-2 text-xs text-[var(--app-danger)]"
            >
              {error}
            </div>
          )}

          {hasPrimaryAuth && (
            <div className="space-y-3">
              {showPasskeyButton && (
                <Button
                  type="button"
                  size="lg"
                  className="w-full"
                  onClick={() => void handlePasskeyLogin()}
                  disabled={passkeyLoading}
                >
                  <Fingerprint className="h-4 w-4" />
                  <span>{passkeyLoading ? t.auth.passkeySigningIn : t.auth.signInPasskey}</span>
                </Button>
              )}
              {oauthForgeEnabled && (
                <Button
                  type="button"
                  size="lg"
                  variant={showPasskeyButton ? 'outline' : 'default'}
                  className="w-full"
                  onClick={handleForgeOAuth}
                >
                  <GitBranch className="h-4 w-4" />
                  <span>{t.auth.signInForge.replace('{forge}', forgeDisplayName)}</span>
                </Button>
              )}
              {adminTokenEnabled && (
                <button
                  type="button"
                  onClick={() => setShowTokenForm((v) => !v)}
                  className="w-full flex items-center justify-center gap-1.5 text-xs text-[var(--app-fg-muted)] hover:text-[var(--app-fg)] py-1 cursor-pointer transition-colors"
                >
                  <span>{t.auth.tokenToggle}</span>
                  {showTokenForm ? <ChevronUp className="h-3.5 w-3.5" /> : <ChevronDown className="h-3.5 w-3.5" />}
                </button>
              )}
            </div>
          )}

          {adminTokenEnabled && showTokenForm && (
            <form onSubmit={handleSubmit} className="space-y-4">
              <div className="space-y-1.5">
                <Label htmlFor="admin-token-input">MERGERAIL_ADMIN_TOKEN</Label>
                <div className="relative">
                  <Lock className="h-4 w-4 text-[var(--app-fg-faint)] absolute left-3 top-2.5" />
                  <Input
                    id="admin-token-input"
                    type="password"
                    value={token}
                    onChange={(e) => setToken(e.target.value)}
                    placeholder={t.auth.placeholder}
                    className="pl-9"
                    autoFocus={!hasPrimaryAuth}
                    required
                  />
                </div>
              </div>
              <Button
                type="submit"
                size="lg"
                variant={hasPrimaryAuth ? 'outline' : 'default'}
                className="w-full"
                disabled={loading || !token.trim()}
              >
                {t.auth.submit}
              </Button>
            </form>
          )}
        </CardContent>
        </Card>
      </div>
    </TooltipProvider>
  )
}
