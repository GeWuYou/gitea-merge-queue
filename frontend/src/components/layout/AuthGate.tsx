import { useState } from 'react'
import { Lock, GitMerge } from 'lucide-react'
import { api, ApiError } from '@/api/client'
import { Button } from '@/components/ui/button'
import { Card, CardContent } from '@/components/ui/card'
import { Input } from '@/components/ui/controls'
import { getMessages } from '@/locales'
import { useUIStore } from '@/stores/uiStore'

interface AuthGateProps {
  onAuthenticated: () => void
}

export function AuthGate({ onAuthenticated }: AuthGateProps) {
  const locale = useUIStore((s) => s.locale)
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
    <div className="min-h-screen flex items-center justify-center p-4 bg-[var(--bg)]">
      <Card className="w-full max-w-sm">
        <CardContent className="p-6 space-y-5">
          <div className="flex items-center gap-3">
            <div className="h-10 w-10 rounded-lg bg-[var(--accent)]/15 border border-[var(--accent)]/30 flex items-center justify-center text-[var(--accent)]">
              <GitMerge className="h-5 w-5" />
            </div>
            <div>
              <h1 className="text-sm font-semibold">{t.brand}</h1>
              <p className="text-xs text-[var(--fg-muted)]">{t.auth.title}</p>
            </div>
          </div>
          <p className="text-xs text-[var(--fg-muted)] leading-relaxed">{t.auth.desc}</p>
          <form onSubmit={handleSubmit} className="space-y-3">
            <div className="relative">
              <Lock className="h-3.5 w-3.5 text-[var(--fg-muted)] absolute left-2.5 top-2.5" />
              <Input
                type="password"
                value={token}
                onChange={(e) => setToken(e.target.value)}
                placeholder={t.auth.placeholder}
                className="pl-8"
                autoFocus
                required
              />
            </div>
            {error && <p className="text-xs text-[var(--danger)]">{error}</p>}
            <Button type="submit" className="w-full" disabled={loading || !token.trim()}>
              {t.auth.submit}
            </Button>
          </form>
        </CardContent>
      </Card>
    </div>
  )
}
