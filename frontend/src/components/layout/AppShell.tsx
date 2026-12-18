import { NavLink, Outlet } from 'react-router-dom'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import {
  Activity,
  FolderGit2,
  GitMerge,
  Languages,
  LogOut,
  Moon,
  ScrollText,
  Sliders,
  Sun,
} from 'lucide-react'
import { api } from '@/api/client'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { cn } from '@/lib/utils'
import { getMessages } from '@/locales'
import { useUIStore } from '@/stores/uiStore'

interface AppShellProps {
  authRequired: boolean
}

export function AppShell({ authRequired }: AppShellProps) {
  const { theme, toggleTheme, locale, toggleLocale, toast, clearToast } = useUIStore()
  const t = getMessages(locale)
  const qc = useQueryClient()

  const { data: overview } = useQuery({
    queryKey: ['overview'],
    queryFn: api.getOverview,
    refetchInterval: 5000,
  })

  async function handleLogout() {
    await api.logout()
    await qc.invalidateQueries({ queryKey: ['auth'] })
  }

  const navItems = [
    { to: '/', label: t.nav.dashboard, icon: Activity, end: true },
    { to: '/policies', label: t.nav.policies, icon: Sliders, end: false },
    { to: '/repos', label: t.nav.repos, icon: FolderGit2, end: false },
    { to: '/events', label: t.nav.events, icon: ScrollText, end: false },
  ]

  return (
    <div className="min-h-screen flex bg-[var(--bg)] text-[var(--fg)]">
      {/* Sidebar */}
      <aside className="w-56 shrink-0 border-r border-[var(--border)] bg-[var(--surface)] hidden md:flex flex-col">
        <div className="h-14 px-4 border-b border-[var(--border)] flex items-center gap-2.5">
          <div className="h-7 w-7 rounded-md bg-[var(--accent)]/15 border border-[var(--accent)]/30 flex items-center justify-center text-[var(--accent)]">
            <GitMerge className="h-4 w-4" />
          </div>
          <div className="min-w-0">
            <div className="text-xs font-semibold truncate">{t.brand}</div>
            <div className="text-[10px] text-[var(--fg-muted)] truncate">{overview?.version ?? 'v0.1'}</div>
          </div>
        </div>

        <nav className="flex-1 p-2 space-y-0.5">
          {navItems.map((item) => {
            const Icon = item.icon
            return (
              <NavLink
                key={item.to}
                to={item.to}
                end={item.end}
                className={({ isActive }) =>
                  cn(
                    'flex items-center gap-2.5 px-3 py-2 rounded-md text-xs font-medium transition-colors',
                    isActive
                      ? 'bg-[var(--bg-subtle)] text-[var(--fg)] border border-[var(--border)]'
                      : 'text-[var(--fg-muted)] hover:text-[var(--fg)] hover:bg-[var(--bg-subtle)]/60',
                  )
                }
              >
                <Icon className="h-3.5 w-3.5" />
                <span>{item.label}</span>
              </NavLink>
            )
          })}
        </nav>

        <div className="p-3 border-t border-[var(--border)] space-y-2 text-[11px] text-[var(--fg-muted)]">
          <div className="flex items-center justify-between">
            <span>{t.status.bot}</span>
            <span className="font-mono text-[var(--fg)] truncate max-w-[115px]">
              {overview?.bot_login || '—'}
            </span>
          </div>
          <div className="flex items-center justify-between">
            <span>Mode</span>
            {overview?.global_dry_run ? (
              <Badge variant="warning">{t.status.dryRun}</Badge>
            ) : (
              <Badge variant="success">{t.status.live}</Badge>
            )}
          </div>
        </div>
      </aside>

      {/* Main Content */}
      <div className="flex-1 flex flex-col min-w-0">
        <header className="h-14 border-b border-[var(--border)] bg-[var(--surface)]/80 backdrop-blur-sm px-4 md:px-6 flex items-center justify-between gap-3 sticky top-0 z-20">
          <div className="flex items-center gap-2 md:hidden">
            <GitMerge className="h-4 w-4 text-[var(--accent)]" />
            <span className="text-xs font-semibold">{t.brand}</span>
          </div>
          <div className="hidden md:flex items-center gap-2 text-xs text-[var(--fg-muted)]">
            <span>{t.subtitle}</span>
            {overview?.global_dry_run && (
              <Badge variant="warning">{t.status.dryRun}</Badge>
            )}
          </div>

          <div className="flex items-center gap-1.5">
            <Button variant="ghost" size="sm" onClick={toggleLocale} title="Switch language">
              <Languages className="h-3.5 w-3.5" />
              <span>{locale === 'zh-CN' ? 'EN' : '中文'}</span>
            </Button>
            <Button variant="ghost" size="icon" onClick={toggleTheme} title="Toggle theme">
              {theme === 'dark' ? <Sun className="h-3.5 w-3.5" /> : <Moon className="h-3.5 w-3.5" />}
            </Button>
            {authRequired && (
              <Button variant="ghost" size="sm" onClick={handleLogout}>
                <LogOut className="h-3.5 w-3.5" />
                <span className="hidden sm:inline">{t.status.signOut}</span>
              </Button>
            )}
          </div>
        </header>

        {/* Mobile Nav */}
        <div className="flex md:hidden border-b border-[var(--border)] bg-[var(--surface)] px-2 py-1.5 gap-1 overflow-x-auto">
          {navItems.map((item) => (
            <NavLink
              key={item.to}
              to={item.to}
              end={item.end}
              className={({ isActive }) =>
                cn(
                  'px-2.5 py-1 rounded text-xs font-medium whitespace-nowrap',
                  isActive ? 'bg-[var(--bg-subtle)] text-[var(--fg)]' : 'text-[var(--fg-muted)]',
                )
              }
            >
              {item.label}
            </NavLink>
          ))}
        </div>

        <main className="flex-1 p-4 md:p-6 max-w-7xl w-full mx-auto">
          <Outlet />
        </main>
      </div>

      {toast && (
        <div
          onClick={clearToast}
          className={cn(
            'fixed bottom-5 right-5 z-50 rounded-lg border px-3.5 py-2.5 text-xs font-medium shadow-lg cursor-pointer',
            toast.kind === 'success'
              ? 'border-[var(--success)]/40 bg-[var(--surface-elevated)] text-[var(--success)]'
              : 'border-[var(--danger)]/40 bg-[var(--surface-elevated)] text-[var(--danger)]',
          )}
        >
          {toast.text}
        </div>
      )}
    </div>
  )
}
