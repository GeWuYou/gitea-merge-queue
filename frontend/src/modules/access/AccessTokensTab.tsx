import { useState } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { api, type APITokenView } from '@/api/client'
import { resolveApiErrorMessage } from '@/api/clientError'
import { Dialog, DialogContent } from '@/components/ui/controls'
import { getMessages } from '@/locales'
import { useUIStore } from '@/stores/uiStore'
import { CliMcpQuickstartCard } from './CliMcpQuickstartCard'
import { CreateTokenDialog } from './CreateTokenDialog'
import { ServiceTokensSection } from './ServiceTokensSection'
import { TokenCreatedRevealPanel } from './TokenCreatedRevealPanel'

interface AccessTokensTabProps {
  tokens: readonly APITokenView[]
  isLoading?: boolean
  isError?: boolean
  onRetry?: () => void
  isAdmin: boolean
  isOperatorOrAbove: boolean
  onOpenSessions: () => void
}

export function AccessTokensTab({
  tokens,
  isLoading,
  isError,
  onRetry,
  isAdmin,
  isOperatorOrAbove,
  onOpenSessions,
}: AccessTokensTabProps) {
  const { locale, showToast } = useUIStore()
  const t = getMessages(locale)
  const qc = useQueryClient()
  const [createTokenOpen, setCreateTokenOpen] = useState(false)
  const [rotatedPlain, setRotatedPlain] = useState<string | null>(null)

  const revokeTokenMut = useMutation({
    mutationFn: (id: string) => api.revokeAPIToken(id),
    onSuccess: () => {
      showToast('success', t.access.tokenRevoked)
      void qc.invalidateQueries({ queryKey: ['access-tokens'] })
    },
    onError: (e: Error) => showToast('error', resolveApiErrorMessage(e, t.apiErrors)),
  })

  const rotateTokenMut = useMutation({
    mutationFn: (id: string) => api.rotateAPIToken(id),
    onSuccess: (res) => {
      setRotatedPlain(res.plain_token)
      showToast('success', t.access.tokenRotatedToast)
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
        isLoading={isLoading}
        isError={isError}
        onRetry={onRetry}
        onCreateClick={() => setCreateTokenOpen(true)}
        onRevokeToken={(id) => revokeTokenMut.mutateAsync(id)}
        onRotateToken={(id) => rotateTokenMut.mutateAsync(id)}
        isRevoking={revokeTokenMut.isPending}
        isRotating={rotateTokenMut.isPending}
      />
      <CreateTokenDialog
        open={createTokenOpen}
        onOpenChange={setCreateTokenOpen}
        origin={origin}
        isAdmin={isAdmin}
        isOperatorOrAbove={isOperatorOrAbove}
      />
      <Dialog open={Boolean(rotatedPlain)} onOpenChange={(open) => !open && setRotatedPlain(null)}>
        <DialogContent className="sm:w-[min(94vw,40rem)]" data-testid="rotated-token-dialog">
          {rotatedPlain && (
            <TokenCreatedRevealPanel
              plainToken={rotatedPlain}
              origin={origin}
              title={t.access.tokenRotatedTitle}
              description={t.access.tokenRotatedDesc}
              onClose={() => setRotatedPlain(null)}
            />
          )}
        </DialogContent>
      </Dialog>
    </>
  )
}
