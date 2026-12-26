import { useState } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { Bot, Globe, Laptop, Terminal, Trash2 } from 'lucide-react'
import { api, type AuthSessionView, type UserRole } from '@/api/client'
import { resolveApiErrorMessage } from '@/api/clientError'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { DomainCard } from '@/components/ui/card'
import { ConfirmDialog, EmptyState, Skeleton } from '@/components/ui/controls'
import { QueryErrorAlert } from '@/components/ui/QueryErrorAlert'
import { formatDateOnly, formatRelativeTime } from '@/lib/utils'
import { getMessages } from '@/locales'
import { useUIStore } from '@/stores/uiStore'

export interface AccessSessionsTabProps {
  sessions: readonly AuthSessionView[]
  isLoading?: boolean
  isError?: boolean
  onRetry?: () => void
  roleLabel: (role: UserRole) => string
}

export function AccessSessionsTab({ sessions, isLoading, isError, onRetry, roleLabel }: AccessSessionsTabProps) {
  const { locale, showToast } = useUIStore()
  const t = getMessages(locale)
  const qc = useQueryClient()
  const [revokeTarget, setRevokeTarget] = useState<AuthSessionView | null>(null)

  const revokeSessionMut = useMutation({
    mutationFn: (familyId: string) => api.revokeAuthSession(familyId),
    onSuccess: () => {
      setRevokeTarget(null)
      showToast('success', t.access.sessionRevoked)
      void qc.invalidateQueries({ queryKey: ['access-sessions'] })
    },
    onError: (e: Error) => {
      setRevokeTarget(null)
      showToast('error', resolveApiErrorMessage(e, t.apiErrors))
    },
  })

  return (
    <>
      <DomainCard title={t.access.tabSessions} icon={Laptop}>
        {isError ? (
          <QueryErrorAlert message={t.status.loadFailed} retryLabel={t.status.retry} onRetry={onRetry} />
        ) : isLoading ? (
          <div className="space-y-2.5">
            <Skeleton className="h-20 w-full rounded-xl" />
            <Skeleton className="h-20 w-full rounded-xl" />
          </div>
        ) : sessions.length === 0 ? (
          <EmptyState icon={Laptop} title={t.access.noSessions} />
        ) : (
          <div className="space-y-2.5">
            {sessions.map((s) => {
              const isCli = s.session_kind === 'cli'
              const isMcp = s.session_kind === 'mcp'
              const isDelegated = isCli || isMcp
              const scopesSummary = s.scopes && s.scopes.length > 0 ? s.scopes.join(', ') : t.access.scopeAllRole
              const agentText = isDelegated ? s.client_name || s.user_agent || '—' : s.user_agent || '—'
              return (
                <div
                  key={s.family_id}
                  data-testid={`session-row-${s.family_id}`}
                  className="rounded-xl border border-[var(--app-border)] bg-[var(--app-surface-muted)]/35 px-4 py-3 flex flex-col sm:flex-row sm:items-center justify-between gap-2.5"
                >
                  <div className="min-w-0 space-y-1">
                    <div className="flex items-center flex-wrap gap-2">
                      <span className="font-mono text-xs font-semibold text-[var(--app-fg)]">{s.username}</span>
                      {isMcp ? (
                        <Badge variant="primary">
                          <Bot className="h-3 w-3" />
                          <span>{t.access.sessionKindMcp}</span>
                        </Badge>
                      ) : isCli ? (
                        <Badge variant="info">
                          <Terminal className="h-3 w-3" />
                          <span>{t.access.sessionKindCli}</span>
                        </Badge>
                      ) : (
                        <Badge variant="neutral">
                          <Globe className="h-3 w-3" />
                          <span>{t.access.sessionKindWeb}</span>
                        </Badge>
                      )}
                      {isDelegated && s.role_cap && (
                        <Badge variant="primary">
                          {t.access.sessionRoleCap}: {roleLabel(s.role_cap)}
                        </Badge>
                      )}
                      <Badge variant="neutral" className="font-mono text-[10px]">
                        {s.ip || t.access.localIp}
                      </Badge>
                      {s.current && <Badge variant="success">{t.access.sessionCurrent}</Badge>}
                    </div>
                    <div
                      className="text-xs text-[var(--app-fg-muted)] break-all line-clamp-1"
                      title={agentText !== '—' ? agentText : undefined}
                    >
                      {agentText}
                    </div>
                    {isDelegated && (
                      <div className="text-[11px] text-[var(--app-fg-muted)] break-words">
                        <span className="font-medium">{t.access.sessionScopes}:</span>{' '}
                        <span className="font-mono">{scopesSummary}</span>
                      </div>
                    )}
                    <div className="text-[11px] text-[var(--app-fg-faint)] tabular-nums">
                      {formatRelativeTime(s.created_at, locale)} · {t.access.sessionExpires}{' '}
                      {formatDateOnly(s.expires_at, locale)}
                    </div>
                  </div>
                  <Button
                    size="sm"
                    variant="danger"
                    className="w-full sm:w-auto shrink-0"
                    onClick={() => setRevokeTarget(s)}
                    disabled={revokeSessionMut.isPending}
                  >
                    <Trash2 className="h-3.5 w-3.5" />
                    <span>{t.access.sessionRevoke}</span>
                  </Button>
                </div>
              )
            })}
          </div>
        )}
      </DomainCard>

      <ConfirmDialog
        open={Boolean(revokeTarget)}
        onOpenChange={(open) => !open && setRevokeTarget(null)}
        danger
        loading={revokeSessionMut.isPending}
        title={t.access.sessionRevokeConfirmTitle}
        description={
          revokeTarget?.current ? t.access.sessionRevokeCurrentConfirmDesc : t.access.sessionRevokeConfirmDesc
        }
        confirmLabel={t.access.sessionRevoke}
        cancelLabel={t.status.cancel}
        onConfirm={() => {
          if (revokeTarget) revokeSessionMut.mutate(revokeTarget.family_id)
        }}
      />
    </>
  )
}
