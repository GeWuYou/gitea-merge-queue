import { QueryClient, QueryClientProvider, useQuery, useQueryClient } from '@tanstack/react-query'
import { BrowserRouter, Navigate, Route, Routes } from 'react-router-dom'
import { api } from '@/api/client'
import { AppShell } from '@/components/layout/AppShell'
import { AuthGate } from '@/components/layout/AuthGate'
import { DashboardPage } from '@/modules/dashboard/DashboardPage'
import { PoliciesPage } from '@/modules/policies/PoliciesPage'
import { ReposPage } from '@/modules/repos/ReposPage'
import { AuditLogPage } from '@/modules/events/AuditLogPage'

const queryClient = new QueryClient({
  defaultOptions: {
    queries: {
      retry: 1,
      staleTime: 2000,
    },
  },
})

function AppContent() {
  const qc = useQueryClient()
  const { data: auth, isLoading } = useQuery({
    queryKey: ['auth'],
    queryFn: api.getAuthStatus,
  })

  if (isLoading) {
    return (
      <div className="min-h-screen flex items-center justify-center text-xs text-[var(--fg-muted)]">
        Loading Gitea Merge Queue...
      </div>
    )
  }

  if (auth?.auth_required && !auth.authenticated) {
    return <AuthGate onAuthenticated={() => void qc.invalidateQueries({ queryKey: ['auth'] })} />
  }

  return (
    <BrowserRouter>
      <Routes>
        <Route element={<AppShell authRequired={Boolean(auth?.auth_required)} />}>
          <Route path="/" element={<DashboardPage />} />
          <Route path="/policies" element={<PoliciesPage />} />
          <Route path="/repos" element={<ReposPage />} />
          <Route path="/events" element={<AuditLogPage />} />
          <Route path="*" element={<Navigate to="/" replace />} />
        </Route>
      </Routes>
    </BrowserRouter>
  )
}

export function App() {
  return (
    <QueryClientProvider client={queryClient}>
      <AppContent />
    </QueryClientProvider>
  )
}
