import { useState } from 'react'
import { GitMerge, Languages, Lock, Moon, Sun } from 'lucide-react'
import { api, ApiError } from '@/api/client'
import { Button } from '@/components/ui/button'
import { Card, CardContent } from '@/components/ui/card'
import { Input, Label } from '@/components/ui/controls'
import { getMessages } from '@/locales'
import { useUIStore } from '@/stores/uiStore'

interface AuthGateProps {
  onAuthenticated: () => void
}

export function AuthGate({ onAuthenticated }: AuthGateProps) {
  const { locale, toggleLocale, theme, toggleTheme } = useUIStore()
  const t = getMessages(locale)
  const [token, setToken] = useState('')
  const [error, setError] = useState('')
  const [loading, setLoading] = useState(false)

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

  return (
    <div className="min-h-dvh flex flex-col items-center justify-center p-5 app-canvas-bg relative">
      <div className="absolute top-5 right-5 flex items-center gap-1.5">
        <Button variant="ghost" size="sm" onClick={toggleLocale}>
          <Languages className="h-4 w-4" />
          <span className="text-xs">{locale === 'zh-CN' ? 'EN' : '中文'}</span>
        </Button>
        <Button variant="ghost" size="icon" onClick={toggleTheme} aria-label="Toggle theme">
          {theme === 'dark' ? <Sun className="h-4 w-4" /> : <Moon className="h-4 w-4" />}
        </Button>
      </div>

      <Card className="w-full max-w-md overflow-hidden">
        <div
          className="px-6 pt-6 pb-5 border-b border-[var(--app-border)]"
          style={{ backgroundImage: 'var(--app-hero-wash)' }}
        >
          <div className="flex items-center gap-3.5">
            <div className="h-11 w-11 rounded-xl bg-[var(--app-primary-soft)] border border-[var(--app-primary-border)] flex items-center justify-center text-[var(--app-primary-text)] shadow-xs">
              <GitMerge className="h-5 w-5" />
            </div>
            <div>
              <h1 className="text-lg font-semibold tracking-tight text-[var(--app-fg)]">{t.brand}</h1>
              <p className="text-xs text-[var(--app-fg-muted)] mt-0.5">{t.auth.title}</p>
            </div>
          </div>
        </div>
        <CardContent className="p-6 space-y-5">
          <p className="text-sm text-[var(--app-fg-muted)] leading-relaxed">{t.auth.desc}</p>
          <form onSubmit={handleSubmit} className="space-y-4">
            <div className="space-y-1.5">
              <Label htmlFor="admin-token-input">MQ_ADMIN_TOKEN</Label>
              <div className="relative">
                <Lock className="h-4 w-4 text-[var(--app-fg-faint)] absolute left-3 top-2.5" />
                <Input
                  id="admin-token-input"
                  type="password"
                  value={token}
                  onChange={(e) => setToken(e.target.value)}
                  placeholder={t.auth.placeholder}
                  className="pl-9"
                  autoFocus
                  required
                />
              </div>
            </div>
            {error && (
              <div className="rounded-lg border border-[var(--app-danger-border)] bg-[var(--app-danger-soft)] px-3 py-2 text-xs text-[var(--app-danger)]">
                {error}
              </div>
            )}
            <Button type="submit" size="lg" className="w-full" disabled={loading || !token.trim()}>
              {t.auth.submit}
            </Button>
          </form>
        </CardContent>
      </Card>
    </div>
  )
}
