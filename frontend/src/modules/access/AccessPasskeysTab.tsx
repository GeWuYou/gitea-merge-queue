import { useState } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { Check, Fingerprint, Pencil, Trash2, X } from 'lucide-react'
import { api, type PasskeyView } from '@/api/client'
import { resolveApiErrorMessage } from '@/api/clientError'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { DomainCard } from '@/components/ui/card'
import { ConfirmDialog, EmptyState, Input, Label, Skeleton } from '@/components/ui/controls'
import { QueryErrorAlert } from '@/components/ui/QueryErrorAlert'
import { formatRelativeTime } from '@/lib/utils'
import { createPasskeyCredential, formatWebAuthnError, isPasskeySupported, suggestPasskeyName } from '@/lib/webauthn'
import { getMessages } from '@/locales'
import { useUIStore } from '@/stores/uiStore'

export interface AccessPasskeysTabProps {
  passkeys: readonly PasskeyView[]
  isLoading?: boolean
  isError?: boolean
  onRetry?: () => void
}

export function AccessPasskeysTab({ passkeys, isLoading, isError, onRetry }: AccessPasskeysTabProps) {
  const { locale, showToast } = useUIStore()
  const t = getMessages(locale)
  const qc = useQueryClient()

  const [passkeyName, setPasskeyName] = useState(() => suggestPasskeyName())
  const [editingPasskeyId, setEditingPasskeyId] = useState<string | null>(null)
  const [editingPasskeyName, setEditingPasskeyName] = useState('')
  const [deleteTarget, setDeleteTarget] = useState<PasskeyView | null>(null)
  const passkeySupported = isPasskeySupported()

  const registerPasskeyMut = useMutation({
    mutationFn: async () => {
      const challenge = await api.beginPasskeyRegistration()
      const cred = await createPasskeyCredential(challenge.public_key)
      return api.finishPasskeyRegistration(challenge.challenge_id, passkeyName.trim() || suggestPasskeyName(), cred)
    },
    onSuccess: () => {
      setPasskeyName(suggestPasskeyName())
      showToast('success', t.access.passkeyAdded)
      void qc.invalidateQueries({ queryKey: ['access-passkeys'] })
      void qc.invalidateQueries({ queryKey: ['auth'] })
    },
    onError: (e: unknown) => showToast('error', formatWebAuthnError(e, t.auth)),
  })

  const renamePasskeyMut = useMutation({
    mutationFn: ({ id, name }: { id: string; name: string }) => api.renamePasskey(id, name.trim()),
    onSuccess: () => {
      setEditingPasskeyId(null)
      setEditingPasskeyName('')
      showToast('success', t.access.passkeyRenamed)
      void qc.invalidateQueries({ queryKey: ['access-passkeys'] })
    },
    onError: (e: Error) => showToast('error', resolveApiErrorMessage(e, t.apiErrors)),
  })

  const deletePasskeyMut = useMutation({
    mutationFn: (id: string) => api.deletePasskey(id),
    onSuccess: () => {
      setDeleteTarget(null)
      showToast('success', t.access.passkeyDeleted)
      void qc.invalidateQueries({ queryKey: ['access-passkeys'] })
      void qc.invalidateQueries({ queryKey: ['auth'] })
    },
    onError: (e: Error) => {
      setDeleteTarget(null)
      showToast('error', resolveApiErrorMessage(e, t.apiErrors))
    },
  })

  return (
    <div className="space-y-5">
      <DomainCard title={t.access.registerPasskey} icon={Fingerprint}>
        <p className="text-xs text-[var(--app-fg-muted)] mb-4 leading-relaxed">{t.access.passkeyDesc}</p>
        {!passkeySupported && (
          <div className="mb-4 rounded-lg border border-[var(--app-danger-border)] bg-[var(--app-danger-soft)] px-3 py-2 text-xs text-[var(--app-danger)]">
            {t.access.passkeyUnsupported}
          </div>
        )}
        <form
          onSubmit={(e) => {
            e.preventDefault()
            if (!passkeySupported) return
            registerPasskeyMut.mutate()
          }}
          className="flex flex-col sm:flex-row gap-3 items-stretch sm:items-end"
        >
          <div className="space-y-1.5 flex-1">
            <Label htmlFor="passkey-name-input">{t.access.passkeyName}</Label>
            <Input
              id="passkey-name-input"
              value={passkeyName}
              onChange={(e) => setPasskeyName(e.target.value)}
              placeholder={t.access.passkeyNamePlaceholder}
              maxLength={80}
              disabled={!passkeySupported || registerPasskeyMut.isPending}
              required
            />
          </div>
          <Button
            type="submit"
            className="shrink-0"
            disabled={!passkeySupported || registerPasskeyMut.isPending || !passkeyName.trim()}
          >
            <Fingerprint className="h-4 w-4" />
            <span>{registerPasskeyMut.isPending ? t.access.passkeyRegistering : t.access.registerPasskey}</span>
          </Button>
        </form>
      </DomainCard>

      <DomainCard title={t.access.tabPasskeys} icon={Fingerprint}>
        {isError ? (
          <QueryErrorAlert message={t.status.loadFailed} retryLabel={t.status.retry} onRetry={onRetry} />
        ) : isLoading ? (
          <div className="space-y-2.5">
            <Skeleton className="h-16 w-full rounded-xl" />
            <Skeleton className="h-16 w-full rounded-xl" />
          </div>
        ) : passkeys.length === 0 ? (
          <EmptyState icon={Fingerprint} title={t.access.noPasskeys} />
        ) : (
          <div className="space-y-2.5">
            {passkeys.map((pk) => {
              const isEditing = editingPasskeyId === pk.id
              return (
                <div
                  key={pk.id}
                  className="rounded-xl border border-[var(--app-border)] bg-[var(--app-surface-muted)]/35 px-4 py-3 flex flex-col sm:flex-row sm:items-center justify-between gap-2.5"
                >
                  <div className="min-w-0 space-y-1 flex-1">
                    {isEditing ? (
                      <form
                        onSubmit={(e) => {
                          e.preventDefault()
                          if (!editingPasskeyName.trim()) return
                          renamePasskeyMut.mutate({ id: pk.id, name: editingPasskeyName })
                        }}
                        className="flex items-center gap-2 max-w-md"
                      >
                        <Input
                          value={editingPasskeyName}
                          onChange={(e) => setEditingPasskeyName(e.target.value)}
                          aria-label={t.access.passkeyName}
                          maxLength={80}
                          className="h-8 text-xs"
                          autoFocus
                        />
                        <Button
                          type="submit"
                          size="iconSm"
                          aria-label={t.status.confirm}
                          disabled={renamePasskeyMut.isPending || !editingPasskeyName.trim()}
                        >
                          <Check className="h-3.5 w-3.5" />
                        </Button>
                        <Button
                          type="button"
                          size="iconSm"
                          variant="ghost"
                          aria-label={t.status.cancel}
                          onClick={() => {
                            setEditingPasskeyId(null)
                            setEditingPasskeyName('')
                          }}
                        >
                          <X className="h-3.5 w-3.5" />
                        </Button>
                      </form>
                    ) : (
                      <div className="flex items-center flex-wrap gap-2">
                        <span className="text-sm font-semibold text-[var(--app-fg)]">{pk.name}</span>
                        {pk.backup_state && <Badge variant="success">{t.access.passkeySynced}</Badge>}
                        {pk.clone_warning && <Badge variant="danger">{t.access.passkeyCloneWarning}</Badge>}
                        {pk.transports.map((tr) => (
                          <Badge key={tr} variant="neutral" className="font-mono text-[10px]">
                            {tr}
                          </Badge>
                        ))}
                      </div>
                    )}
                    <div className="text-xs text-[var(--app-fg-muted)] flex flex-wrap gap-2">
                      <span className="font-mono">{pk.username}</span>
                      <span>·</span>
                      <span>
                        {t.access.passkeyCreated} {formatRelativeTime(pk.created_at, locale)}
                      </span>
                      <span>·</span>
                      <span>
                        {t.access.passkeyLastUsed}{' '}
                        {pk.last_used_at ? formatRelativeTime(pk.last_used_at, locale) : t.access.passkeyNeverUsed}
                      </span>
                    </div>
                  </div>
                  <div className="flex items-center gap-2 shrink-0">
                    {!isEditing && (
                      <Button
                        size="sm"
                        variant="outline"
                        onClick={() => {
                          setEditingPasskeyId(pk.id)
                          setEditingPasskeyName(pk.name)
                        }}
                      >
                        <Pencil className="h-3.5 w-3.5" />
                        <span>{t.access.passkeyRename}</span>
                      </Button>
                    )}
                    <Button
                      size="sm"
                      variant="danger"
                      onClick={() => setDeleteTarget(pk)}
                      disabled={deletePasskeyMut.isPending}
                    >
                      <Trash2 className="h-3.5 w-3.5" />
                      <span>{t.access.passkeyDelete}</span>
                    </Button>
                  </div>
                </div>
              )
            })}
          </div>
        )}
      </DomainCard>

      <ConfirmDialog
        open={Boolean(deleteTarget)}
        onOpenChange={(open) => !open && setDeleteTarget(null)}
        danger
        loading={deletePasskeyMut.isPending}
        title={t.access.passkeyDeleteConfirmTitle}
        description={deleteTarget ? t.access.passkeyDeleteConfirmDesc.replace('{name}', deleteTarget.name) : ''}
        confirmLabel={t.access.passkeyDelete}
        cancelLabel={t.status.cancel}
        onConfirm={() => {
          if (deleteTarget) deletePasskeyMut.mutate(deleteTarget.id)
        }}
      />
    </div>
  )
}
