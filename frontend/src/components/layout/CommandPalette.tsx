import { useMemo, useState } from 'react'
import { useNavigate } from 'react-router-dom'
import { useQueryClient } from '@tanstack/react-query'
import { ArrowUpCircle, Languages, Moon, PanelTop, RefreshCw, Search, Sun } from 'lucide-react'
import { api } from '@/api/client'
import { resolveApiErrorMessage } from '@/api/clientError'
import { CONSOLE_ROUTES } from '@/app/routeManifest'
import { AppScrollArea, Dialog, DialogContent, DialogHeader, DialogTitle, Input } from '@/components/ui/controls'
import { useAuthCapabilities } from '@/lib/useAuthCapabilities'
import { getMessages } from '@/locales'
import { useUIStore } from '@/stores/uiStore'
import { CONSOLE_ROUTE_ICONS } from './AppShellSidebar'

export function CommandPalette() {
  const {
    locale,
    theme,
    commandOpen,
    setCommandOpen,
    toggleTheme,
    toggleLocale,
    togglePageTabs,
    setUpdateModalOpen,
    showToast,
  } = useUIStore()
  const t = getMessages(locale)
  const navigate = useNavigate()
  const qc = useQueryClient()
  const { authRequired, isAdmin, can } = useAuthCapabilities()
  const [query, setQuery] = useState('')

  const commands = useMemo(() => {
    const navCommands = CONSOLE_ROUTES.filter(
      (route) => (!route.requiresAuth || authRequired) && (!route.requiresAdmin || isAdmin),
    ).map((route) => ({
      id: `nav-${route.id}`,
      group: t.command.groupNav,
      label: t.nav[route.navKey],
      icon: CONSOLE_ROUTE_ICONS[route.id],
      run: () => navigate(route.path),
    }))

    return [
      ...navCommands,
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
        id: 'act-page-tabs',
        group: t.command.groupActions,
        label: t.command.togglePageTabs,
        icon: PanelTop,
        run: () => togglePageTabs(),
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
    ]
  }, [
    t,
    theme,
    authRequired,
    isAdmin,
    can,
    navigate,
    qc,
    showToast,
    setUpdateModalOpen,
    togglePageTabs,
    toggleTheme,
    toggleLocale,
  ])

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
      <DialogContent
        mobileSheet={false}
        scrollable={false}
        className="top-[12dvh] translate-y-0 sm:top-1/2 sm:-translate-y-1/2 sm:w-[min(92vw,32rem)] p-4 sm:p-5"
      >
        <DialogHeader className="sr-only">
          <DialogTitle>{t.command.title}</DialogTitle>
        </DialogHeader>
        <div className="relative pr-10">
          <Search className="h-4 w-4 text-[var(--app-fg-muted)] absolute left-3 top-2.5 pointer-events-none" />
          <Input
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            placeholder={t.command.placeholder}
            className="pl-9"
            autoFocus
          />
        </div>
        <AppScrollArea className="mt-3" viewportClassName="max-h-72">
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
