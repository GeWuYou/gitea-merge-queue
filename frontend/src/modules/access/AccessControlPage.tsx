import { useSearchParams } from 'react-router-dom'
import { useQuery } from '@tanstack/react-query'
import { Fingerprint, KeyRound, Laptop, Users } from 'lucide-react'
import { api, type UserRole } from '@/api/client'
import { PageHeader, Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/controls'
import { useAuthCapabilities } from '@/lib/useAuthCapabilities'
import { getMessages } from '@/locales'
import { useUIStore } from '@/stores/uiStore'
import { AccessPasskeysTab } from './AccessPasskeysTab'
import { AccessSessionsTab } from './AccessSessionsTab'
import { AccessTokensTab } from './AccessTokensTab'
import { AccessUsersTab } from './AccessUsersTab'

type AccessTab = 'users' | 'sessions' | 'passkeys' | 'tokens'

export function AccessControlPage() {
  const { locale } = useUIStore()
  const t = getMessages(locale)
  const { isAdmin, user: currentUser } = useAuthCapabilities()
  const [searchParams, setSearchParams] = useSearchParams()

  const defaultTab: AccessTab = isAdmin ? 'users' : 'sessions'
  const rawTab = searchParams.get('tab')
  const activeTab: AccessTab =
    rawTab === 'sessions' || rawTab === 'passkeys' || rawTab === 'tokens'
      ? rawTab
      : rawTab === 'users' && isAdmin
        ? 'users'
        : defaultTab

  function handleTabChange(nextTab: string) {
    setSearchParams(
      (prev) => {
        const next = new URLSearchParams(prev)
        if (nextTab === defaultTab) next.delete('tab')
        else next.set('tab', nextTab)
        return next
      },
      { replace: true },
    )
  }

  const { data: usersData, isLoading: usersLoading } = useQuery({
    queryKey: ['access-users'],
    queryFn: api.listUsers,
    enabled: isAdmin,
  })
  const { data: sessionsData } = useQuery({
    queryKey: ['access-sessions'],
    queryFn: api.listAuthSessions,
  })
  const { data: tokensData } = useQuery({
    queryKey: ['access-tokens'],
    queryFn: api.listAPITokens,
  })
  const { data: passkeysData } = useQuery({
    queryKey: ['access-passkeys'],
    queryFn: api.listPasskeys,
  })

  const users = usersData?.users ?? []
  const sessions = sessionsData?.sessions ?? []
  const passkeys = passkeysData?.passkeys ?? []
  const tokens = tokensData?.tokens ?? []
  const isOperatorOrAbove = currentUser?.role === 'operator' || isAdmin

  const roleLabel = (role: UserRole) =>
    role === 'admin' ? t.access.roleAdmin : role === 'operator' ? t.access.roleOperator : t.access.roleViewer

  return (
    <div className="min-w-0 space-y-6">
      <PageHeader title={t.access.title} description={t.access.subtitle} />

      <Tabs value={activeTab} onValueChange={handleTabChange} className="space-y-5">
        <TabsList className="grid grid-cols-2 sm:inline-flex">
          {isAdmin && (
            <TabsTrigger value="users">
              <Users className="h-4 w-4" />
              <span>{t.access.tabUsers}</span>
            </TabsTrigger>
          )}
          <TabsTrigger value="sessions">
            <Laptop className="h-4 w-4" />
            <span>{t.access.tabSessions}</span>
          </TabsTrigger>
          <TabsTrigger value="passkeys">
            <Fingerprint className="h-4 w-4" />
            <span>{t.access.tabPasskeys}</span>
          </TabsTrigger>
          <TabsTrigger value="tokens">
            <KeyRound className="h-4 w-4" />
            <span>{t.access.tabTokens}</span>
          </TabsTrigger>
        </TabsList>

        {isAdmin && (
          <TabsContent value="users">
            <AccessUsersTab users={users} isLoading={usersLoading} />
          </TabsContent>
        )}

        <TabsContent value="sessions">
          <AccessSessionsTab sessions={sessions} roleLabel={roleLabel} />
        </TabsContent>

        <TabsContent value="passkeys">
          <AccessPasskeysTab passkeys={passkeys} />
        </TabsContent>

        <TabsContent value="tokens" className="space-y-5">
          <AccessTokensTab
            tokens={tokens}
            isAdmin={isAdmin}
            isOperatorOrAbove={isOperatorOrAbove}
            onOpenSessions={() => handleTabChange('sessions')}
          />
        </TabsContent>
      </Tabs>
    </div>
  )
}
