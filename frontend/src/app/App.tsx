import { lazy, Suspense, useEffect, type ReactNode } from 'react'
import { QueryClient, QueryClientProvider, useQuery, useQueryClient } from '@tanstack/react-query'
import { BrowserRouter, Navigate, Route, Routes } from 'react-router-dom'
import { api, subscribeAuthChange, type AuthStatusResponse } from '@/api/client'
import { AppShell } from '@/components/layout/AppShell'
import { AuthGate } from '@/components/layout/AuthGate'
import { installPressFeedback } from '@/lib/pressFeedback'
import { useDeferredPending } from '@/lib/useDeferredPending'
import { getMessages } from '@/locales'
import { useUIStore } from '@/stores/uiStore'

const DashboardPage = lazy(() =>
  import('@/modules/dashboard/DashboardPage').then((m) => ({ default: m.DashboardPage })),
)
const QueuesPage = lazy(() => import('@/modules/queues/QueuesPage').then((m) => ({ default: m.QueuesPage })))
const PoliciesPage = lazy(() => import('@/modules/policies/PoliciesPage').then((m) => ({ default: m.PoliciesPage })))
const ReposPage = lazy(() => import('@/modules/repos/ReposPage').then((m) => ({ default: m.ReposPage })))
const AuditLogPage = lazy(() => import('@/modules/events/AuditLogPage').then((m) => ({ default: m.AuditLogPage })))
const SecurityAuditPage = lazy(() =>
  import('@/modules/audit/SecurityAuditPage').then((m) => ({ default: m.SecurityAuditPage })),
)
const AccessControlPage = lazy(() =>
  import('@/modules/access/AccessControlPage').then((m) => ({ default: m.AccessControlPage })),
)
const CliAuthorizePage = lazy(() =>
  import('@/modules/access/CliAuthorizePage').then((m) => ({ default: m.CliAuthorizePage })),
)
const SettingsPage = lazy(() => import('@/modules/settings/SettingsPage').then((m) => ({ default: m.SettingsPage })))

function RouteFallback() {
  const locale = useUIStore((s) => s.locale)
  const t = getMessages(locale)
  const showFallback = useDeferredPending(true)

  if (!showFallback) return null

  return (
    <div className="min-h-[16rem] flex items-center justify-center text-sm text-[var(--app-fg-muted)]">
      {t.status.loadingApp}
    </div>
  )
}

function LazyRoute({ children }: { children: ReactNode }) {
  return <Suspense fallback={<RouteFallback />}>{children}</Suspense>
}

function createQueryClient() {
  return new QueryClient({
    defaultOptions: {
      queries: {
        retry: 1,
        staleTime: 2000,
      },
    },
  })
}

const defaultQueryClient = createQueryClient()

function AppContent() {
  const locale = useUIStore((s) => s.locale)
  const t = getMessages(locale)
  const qc = useQueryClient()
  const { data: auth, isLoading } = useQuery({
    queryKey: ['auth'],
    queryFn: api.getAuthStatus,
    staleTime: 60_000,
  })

  useEffect(() => installPressFeedback(), [])

  useEffect(() => {
    return subscribeAuthChange((event) => {
      if (event.type === 'refreshed') {
        qc.setQueryData<AuthStatusResponse>(['auth'], (prev) => ({
          auth_required: event.data.auth_required,
          authenticated: event.data.authenticated,
          oauth_forge_enabled: prev?.oauth_forge_enabled,
          forge_type: prev?.forge_type,
          admin_token_enabled: prev?.admin_token_enabled,
          passkey_enabled: prev?.passkey_enabled,
          passkey_available: prev?.passkey_available,
          user: event.data.user,
          capabilities: event.data.capabilities,
        }))
      } else if (event.type === 'expired' || event.type === 'logout') {
        qc.setQueryData<AuthStatusResponse>(['auth'], (prev) => {
          if (!prev) return prev
          return {
            ...prev,
            authenticated: false,
            user: undefined,
            capabilities: [],
          }
        })
      }
    })
  }, [qc])

  if (isLoading) {
    return (
      <div className="min-h-dvh flex items-center justify-center app-canvas-bg text-sm text-[var(--app-fg-muted)]">
        {t.status.loadingApp}
      </div>
    )
  }

  if (auth?.auth_required && !auth.authenticated) {
    return (
      <AuthGate
        oauthForgeEnabled={Boolean(auth.oauth_forge_enabled)}
        forgeType={auth.forge_type}
        adminTokenEnabled={auth.admin_token_enabled !== false}
        passkeyEnabled={Boolean(auth.passkey_enabled)}
        passkeyAvailable={Boolean(auth.passkey_available)}
        onAuthenticated={() => void qc.invalidateQueries({ queryKey: ['auth'] })}
      />
    )
  }

  return (
    <BrowserRouter>
      <Routes>
        <Route element={<AppShell authRequired={Boolean(auth?.auth_required)} user={auth?.user} />}>
          <Route
            path="/"
            element={
              <LazyRoute>
                <DashboardPage />
              </LazyRoute>
            }
          />
          <Route
            path="/queues"
            element={
              <LazyRoute>
                <QueuesPage />
              </LazyRoute>
            }
          />
          <Route
            path="/policies"
            element={
              <LazyRoute>
                <PoliciesPage />
              </LazyRoute>
            }
          />
          <Route
            path="/repos"
            element={
              <LazyRoute>
                <ReposPage />
              </LazyRoute>
            }
          />
          <Route
            path="/events"
            element={
              <LazyRoute>
                <AuditLogPage />
              </LazyRoute>
            }
          />
          <Route
            path="/access"
            element={
              <LazyRoute>
                <AccessControlPage />
              </LazyRoute>
            }
          />
          <Route
            path="/audit"
            element={
              <LazyRoute>
                <SecurityAuditPage />
              </LazyRoute>
            }
          />
          <Route
            path="/settings"
            element={
              <LazyRoute>
                <SettingsPage />
              </LazyRoute>
            }
          />
          <Route
            path="/auth/cli"
            element={
              <LazyRoute>
                <CliAuthorizePage />
              </LazyRoute>
            }
          />
          <Route
            path="/cli/authorize/:requestId"
            element={
              <LazyRoute>
                <CliAuthorizePage />
              </LazyRoute>
            }
          />
          <Route
            path="/cli/authorize"
            element={
              <LazyRoute>
                <CliAuthorizePage />
              </LazyRoute>
            }
          />
          <Route path="*" element={<Navigate to="/" replace />} />
        </Route>
      </Routes>
    </BrowserRouter>
  )
}

export function App({ client }: { client?: QueryClient } = {}) {
  return (
    <QueryClientProvider client={client ?? defaultQueryClient}>
      <AppContent />
    </QueryClientProvider>
  )
}
