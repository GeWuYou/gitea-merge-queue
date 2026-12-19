import { useEffect } from 'react'
import { QueryClient, QueryClientProvider, useQuery, useQueryClient } from '@tanstack/react-query'
import { BrowserRouter, Navigate, Route, Routes } from 'react-router-dom'
import { api, subscribeAuthChange, type AuthStatusResponse } from '@/api/client'
import { AppShell } from '@/components/layout/AppShell'
import { AuthGate } from '@/components/layout/AuthGate'
import { DashboardPage } from '@/modules/dashboard/DashboardPage'
import { QueuesPage } from '@/modules/queues/QueuesPage'
import { PoliciesPage } from '@/modules/policies/PoliciesPage'
import { ReposPage } from '@/modules/repos/ReposPage'
import { AuditLogPage } from '@/modules/events/AuditLogPage'
import { AccessControlPage } from '@/modules/access/AccessControlPage'
import { CliAuthorizePage } from '@/modules/access/CliAuthorizePage'
import { SettingsPage } from '@/modules/settings/SettingsPage'
import { getMessages } from '@/locales'
import { useUIStore } from '@/stores/uiStore'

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
          <Route path="/" element={<DashboardPage />} />
          <Route path="/queues" element={<QueuesPage />} />
          <Route path="/policies" element={<PoliciesPage />} />
          <Route path="/repos" element={<ReposPage />} />
          <Route path="/events" element={<AuditLogPage />} />
          <Route path="/access" element={<AccessControlPage />} />
          <Route path="/settings" element={<SettingsPage />} />
          <Route path="/auth/cli" element={<CliAuthorizePage />} />
          <Route path="/cli/authorize/:requestId" element={<CliAuthorizePage />} />
          <Route path="/cli/authorize" element={<CliAuthorizePage />} />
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
