export type ConsoleRouteId = 'dashboard' | 'queues' | 'repos' | 'policies' | 'events' | 'access' | 'audit' | 'settings'

type ConsoleRouteGroup = 'ops' | 'gov'

export interface ConsoleRouteMeta {
  readonly id: ConsoleRouteId
  readonly path: string
  readonly navKey: ConsoleRouteId
  readonly group: ConsoleRouteGroup
  readonly exact?: boolean
  readonly requiresAuth?: boolean
  readonly requiresAdmin?: boolean
}

export const CONSOLE_ROUTES: readonly ConsoleRouteMeta[] = [
  { id: 'dashboard', path: '/', navKey: 'dashboard', group: 'ops', exact: true },
  { id: 'queues', path: '/queues', navKey: 'queues', group: 'ops' },
  { id: 'repos', path: '/repos', navKey: 'repos', group: 'gov' },
  { id: 'policies', path: '/policies', navKey: 'policies', group: 'gov' },
  { id: 'events', path: '/events', navKey: 'events', group: 'gov' },
  { id: 'access', path: '/access', navKey: 'access', group: 'gov', requiresAuth: true },
  { id: 'audit', path: '/audit', navKey: 'audit', group: 'gov', requiresAdmin: true },
  { id: 'settings', path: '/settings', navKey: 'settings', group: 'gov', requiresAdmin: true },
] as const

export const CONSOLE_ROUTE_PATHS: readonly string[] = CONSOLE_ROUTES.map((route) => route.path)
