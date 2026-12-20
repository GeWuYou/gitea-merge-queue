import { useMemo, useState } from 'react'
import { useNavigate } from 'react-router-dom'
import { useQueryClient } from '@tanstack/react-query'
import {
  ArrowUpCircle,
  FolderGit2,
  GitMerge,
  KeyRound,
  Languages,
  LayoutDashboard,
  Moon,
  RefreshCw,
  ScrollText,
  Search,
  Settings,
  Sliders,
  Sun,
} from 'lucide-react'
import { api } from '@/api/client'
import { resolveApiErrorMessage } from '@/api/clientError'
import { AppScrollArea, Dialog, DialogContent, DialogHeader, DialogTitle, Input } from '@/components/ui/controls'
import { useAuthCapabilities } from '@/lib/useAuthCapabilities'
import { getMessages } from '@/locales'
import { useUIStore } from '@/stores/uiStore'

export function CommandPalette() {
  const { locale, theme, commandOpen, setCommandOpen, toggleTheme, toggleLocale, setUpdateModalOpen, showToast } =
    useUIStore()
  const t = getMessages(locale)
  const navigate = useNavigate()
  const qc = useQueryClient()
  const { authRequired, can } = useAuthCapabilities()
  const [query, setQuery] = useState('')

  const commands = useMemo(
    () => [
      {
        id: 'nav-dashboard',
        group: t.command.groupNav,
        label: t.nav.dashboard,
        icon: LayoutDashboard,
        run: () => navigate('/'),
      },
      {
        id: 'nav-queues',
        group: t.command.groupNav,
        label: t.nav.queues,
        icon: GitMerge,
        run: () => navigate('/queues'),
      },
      {
        id: 'nav-repos',
        group: t.command.groupNav,
        label: t.nav.repos,
        icon: FolderGit2,
        run: () => navigate('/repos'),
      },
      {
        id: 'nav-policies',
        group: t.command.groupNav,
        label: t.nav.policies,
        icon: Sliders,
        run: () => navigate('/policies'),
      },
      {
        id: 'nav-events',
        group: t.command.groupNav,
        label: t.nav.events,
        icon: ScrollText,
        run: () => navigate('/events'),
      },
      ...(authRequired
        ? [
            {
              id: 'nav-access',
              group: t.command.groupNav,
              label: t.nav.access,
              icon: KeyRound,
              run: () => navigate('/access'),
            },
          ]
        : []),
      ...(can('users.manage')
        ? [
            {
              id: 'nav-settings',
              group: t.command.groupNav,
              label: t.nav.settings,
              icon: Settings,
              run: () => navigate('/settings'),
            },
          ]
        : []),
      ...(can('queues.operate')
        ? [
            {
              id: 'act-reconcile-all',
              group: t.command.groupActions,
              label: t.command.reconcileAll,
              icon: RefreshCw,
              run: () => {
                void api
                  .reconcileAll()
                  .then(() => {
                    showToast('success', t.dashboard.reconcileAllDone)
                    void qc.invalidateQueries({ queryKey: ['overview'] })
                    void qc.invalidateQueries({ queryKey: ['queues'] })
                    void qc.invalidateQueries({ queryKey: ['analytics'] })
                  })
                  .catch((e: Error) => showToast('error', resolveApiErrorMessage(e, t.apiErrors)))
              },
            },
          ]
        : []),
      {
        id: 'act-update',
        group: t.command.groupActions,
        label: t.command.openUpdate,
        icon: ArrowUpCircle,
        run: () => setUpdateModalOpen(true),
      },
      {
        id: 'act-theme',
        group: t.command.groupActions,
        label: t.command.toggleTheme,
        icon: theme === 'dark' ? Sun : Moon,
        run: () => toggleTheme(),
      },
      {
        id: 'act-locale',
        group: t.command.groupActions,
        label: t.command.toggleLocale,
        icon: Languages,
        run: () => toggleLocale(),
      },
    ],
    [t, theme, authRequired, can, navigate, qc, showToast, setUpdateModalOpen, toggleTheme, toggleLocale],
  )

  const filtered = useMemo(() => {
    const q = query.trim().toLowerCase()
    if (!q) return commands
    return commands.filter((c) => c.label.toLowerCase().includes(q) || c.group.toLowerCase().includes(q))
  }, [commands, query])

  function runItem(fn: () => void) {
    setCommandOpen(false)
    setQuery('')
    fn()
  }

  return (
    <Dialog
      open={commandOpen}
      onOpenChange={(open) => {
        setCommandOpen(open)
        if (!open) setQuery('')
      }}
    >
      <DialogContent className="w-[min(92vw,32rem)]">
        <DialogHeader className="sr-only">
          <DialogTitle>{t.command.title}</DialogTitle>
        </DialogHeader>
        <div className="relative">
          <Search className="h-4 w-4 text-[var(--app-fg-muted)] absolute left-3 top-2.5" />
          <Input
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            placeholder={t.command.placeholder}
            className="pl-9"
            autoFocus
          />
        </div>
        <AppScrollArea className="mt-3 max-h-72">
          <div className="space-y-1 pr-1">
            {filtered.length === 0 ? (
              <div className="py-8 text-center text-xs text-[var(--app-fg-muted)]">{t.command.empty}</div>
            ) : (
              filtered.map((item) => {
                const Icon = item.icon
                return (
                  <button
                    key={item.id}
                    type="button"
                    onClick={() => runItem(item.run)}
                    className="w-full flex items-center justify-between gap-3 rounded-lg px-3 py-2.5 text-sm text-[var(--app-fg)] hover:bg-[var(--app-primary-soft)] hover:text-[var(--app-primary-text)] transition-colors cursor-pointer text-left"
                  >
                    <span className="flex items-center gap-2.5 min-w-0">
                      <Icon className="h-4 w-4 shrink-0 text-[var(--app-fg-muted)]" />
                      <span className="truncate font-medium">{item.label}</span>
                    </span>
                    <span className="text-[11px] text-[var(--app-fg-faint)] shrink-0">{item.group}</span>
                  </button>
                )
              })
            )}
          </div>
        </AppScrollArea>
      </DialogContent>
    </Dialog>
  )
}
