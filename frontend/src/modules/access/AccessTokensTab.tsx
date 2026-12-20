import { useState } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { api, type APITokenView } from '@/api/client'
import { resolveApiErrorMessage } from '@/api/clientError'
import { getMessages } from '@/locales'
import { useUIStore } from '@/stores/uiStore'
import { CliMcpQuickstartCard } from './CliMcpQuickstartCard'
import { CreateTokenDialog } from './CreateTokenDialog'
import { ServiceTokensSection } from './ServiceTokensSection'

interface AccessTokensTabProps {
  tokens: readonly APITokenView[]
  isAdmin: boolean
  isOperatorOrAbove: boolean
  onOpenSessions: () => void
}

export function AccessTokensTab({ tokens, isAdmin, isOperatorOrAbove, onOpenSessions }: AccessTokensTabProps) {
  const { locale, showToast } = useUIStore()
  const t = getMessages(locale)
  const qc = useQueryClient()
  const [createTokenOpen, setCreateTokenOpen] = useState(false)

  const revokeTokenMut = useMutation({
    mutationFn: (id: string) => api.revokeAPIToken(id),
    onSuccess: () => {
      showToast('success', t.access.tokenRevoked)
      void qc.invalidateQueries({ queryKey: ['access-tokens'] })
    },
    onError: (e: Error) => showToast('error', resolveApiErrorMessage(e, t.apiErrors)),
  })

  const origin = typeof window !== 'undefined' ? window.location.origin : 'https://mergerail.example.com'

  return (
    <>
      <CliMcpQuickstartCard origin={origin} onOpenSessions={onOpenSessions} />
      <ServiceTokensSection
        tokens={tokens}
        onCreateClick={() => setCreateTokenOpen(true)}
        onRevokeToken={(id) => revokeTokenMut.mutate(id)}
        isRevoking={revokeTokenMut.isPending}
      />
      <CreateTokenDialog
        open={createTokenOpen}
        onOpenChange={setCreateTokenOpen}
        origin={origin}
        isAdmin={isAdmin}
        isOperatorOrAbove={isOperatorOrAbove}
      />
    </>
  )
}
