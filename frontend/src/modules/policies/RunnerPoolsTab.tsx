import { useRef, useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Cpu, Pencil, Plus, Trash2 } from 'lucide-react'
import { api, type RunnerPool } from '@/api/client'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { DomainCard } from '@/components/ui/card'
import { ConfirmDialog, EmptyState, Input, Label, Skeleton, Switch } from '@/components/ui/controls'
import { resolveApiErrorMessage } from '@/api/clientError'
import { getMessages } from '@/locales'
import { useUIStore } from '@/stores/uiStore'
import { csvToList } from './policyHelpers'

export function RunnerPoolsTab({ canWritePolicies }: { canWritePolicies: boolean }) {
  const { locale, showToast } = useUIStore()
  const t = getMessages(locale)
  const qc = useQueryClient()

  const {
    data: poolsData,
    isLoading,
    isError,
    refetch,
  } = useQuery({ queryKey: ['policy-pools'], queryFn: api.listPools })

  const formCardRef = useRef<HTMLDivElement | null>(null)
  const poolNameInputRef = useRef<HTMLInputElement | null>(null)
  const [editingPoolName, setEditingPoolName] = useState<string | null>(null)
  const [poolName, setPoolName] = useState('')
  const [poolMax, setPoolMax] = useState(1)
  const [poolPatterns, setPoolPatterns] = useState('*')
  const [poolEnabled, setPoolEnabled] = useState(true)
  const [deletePoolTarget, setDeletePoolTarget] = useState<string | null>(null)

  function resetPoolForm() {
    setEditingPoolName(null)
    setPoolName('')
    setPoolMax(1)
    setPoolPatterns('*')
    setPoolEnabled(true)
  }

  const savePoolMut = useMutation({
    mutationFn: (pool: RunnerPool) => api.upsertPool(pool),
    onSuccess: () => {
      showToast('success', t.policies.saved)
      resetPoolForm()
      void qc.invalidateQueries({ queryKey: ['policy-pools'] })
      void qc.invalidateQueries({ queryKey: ['overview'] })
    },
    onError: (e: Error) => showToast('error', resolveApiErrorMessage(e, t.apiErrors)),
  })

  const deletePoolMut = useMutation({
    mutationFn: (name: string) => api.deletePool(name),
    onSuccess: () => {
      setDeletePoolTarget(null)
      void qc.invalidateQueries({ queryKey: ['policy-pools'] })
      void qc.invalidateQueries({ queryKey: ['overview'] })
    },
    onError: (e: Error) => showToast('error', resolveApiErrorMessage(e, t.apiErrors)),
  })

  function handleSavePool(e: React.FormEvent) {
    e.preventDefault()
    if (!poolName.trim()) return
    savePoolMut.mutate({
      name: poolName.trim(),
      max_active: Math.max(1, Number(poolMax) || 1),
      repo_patterns: csvToList(poolPatterns),
      enabled: poolEnabled,
    })
  }

  return (
    <div className="space-y-5">
      {canWritePolicies && (
        <div ref={formCardRef}>
          <DomainCard
            title={t.policies.poolsTab}
            icon={Cpu}
            actions={
              editingPoolName ? (
                <div className="flex flex-wrap items-center gap-2">
                  <Badge variant="primary">{t.policies.editingBanner.replace('{name}', editingPoolName)}</Badge>
                  <Button type="button" size="sm" variant="ghost" onClick={resetPoolForm}>
                    {t.policies.cancelEdit}
                  </Button>
                </div>
              ) : undefined
            }
          >
            <form onSubmit={handleSavePool} className="grid grid-cols-1 md:grid-cols-12 gap-4 items-end min-w-0">
              <div className="space-y-1.5 min-w-0 md:col-span-3">
                <Label htmlFor="pool-name-input">{t.policies.poolName}</Label>
                <Input
                  ref={poolNameInputRef}
                  id="pool-name-input"
                  value={poolName}
                  onChange={(e) => setPoolName(e.target.value)}
                  placeholder="shared-ci"
                  required
                />
              </div>
              <div className="space-y-1.5 min-w-0 md:col-span-2">
                <Label htmlFor="pool-max-active">{t.policies.maxActive}</Label>
                <Input
                  id="pool-max-active"
                  type="number"
                  min={1}
                  max={100}
                  value={poolMax}
                  onChange={(e) => setPoolMax(Number(e.target.value))}
                />
              </div>
              <div className="space-y-1.5 min-w-0 md:col-span-4">
                <Label htmlFor="pool-repo-patterns">{t.policies.repoPatterns}</Label>
                <Input
                  id="pool-repo-patterns"
                  value={poolPatterns}
                  onChange={(e) => setPoolPatterns(e.target.value)}
                  placeholder="acme/core-engine, acme/web-app"
                />
              </div>
              <div className="flex flex-wrap items-center gap-3 md:col-span-3">
                <Switch checked={poolEnabled} aria-label={t.policies.enabled} onCheckedChange={setPoolEnabled} />
                <Button type="submit" className="flex-1 min-w-[7rem]" disabled={savePoolMut.isPending}>
                  <Plus className="h-4 w-4" />
                  <span>{t.policies.addPool}</span>
                </Button>
              </div>
            </form>
          </DomainCard>
        </div>
      )}

      {isError && !poolsData ? (
        <div
          role="alert"
          className="rounded-xl border border-[var(--app-danger-border)] bg-[var(--app-danger-soft)] p-4 flex flex-wrap items-center justify-between gap-3 text-sm text-[var(--app-danger)]"
        >
          <span>{t.status.loadFailed}</span>
          <Button type="button" size="sm" variant="outline" onClick={() => void refetch()}>
            {t.status.retry}
          </Button>
        </div>
      ) : isLoading && !poolsData ? (
        <div className="grid grid-cols-1 md:grid-cols-2 gap-4">
          <Skeleton className="h-32 w-full rounded-xl" />
          <Skeleton className="h-32 w-full rounded-xl" />
        </div>
      ) : (poolsData?.pools ?? []).length === 0 ? (
        <EmptyState icon={Cpu} title={t.policies.poolsTab} />
      ) : (
        <div className="grid grid-cols-1 md:grid-cols-2 gap-4 min-w-0">
          {(poolsData?.pools ?? []).map((p) => (
            <DomainCard
              key={p.name}
              title={p.name}
              icon={Cpu}
              actions={
                canWritePolicies ? (
                  <div className="flex flex-wrap items-center gap-1.5">
                    <Button
                      size="sm"
                      variant="outline"
                      onClick={() => {
                        setEditingPoolName(p.name)
                        setPoolName(p.name)
                        setPoolMax(p.max_active)
                        setPoolPatterns(p.repo_patterns.join(', '))
                        setPoolEnabled(p.enabled)
                        formCardRef.current?.scrollIntoView?.({ behavior: 'smooth', block: 'start' })
                        poolNameInputRef.current?.focus({ preventScroll: true })
                      }}
                    >
                      <Pencil className="h-3.5 w-3.5" />
                      <span>{t.policies.edit}</span>
                    </Button>
                    <Button
                      size="iconSm"
                      variant="danger"
                      className="h-9 w-9 sm:h-8 sm:w-8"
                      aria-label={`${t.policies.delete} ${p.name}`}
                      onClick={() => setDeletePoolTarget(p.name)}
                    >
                      <Trash2 className="h-3.5 w-3.5" />
                    </Button>
                  </div>
                ) : undefined
              }
            >
              <div className="space-y-3">
                <Badge variant={p.enabled ? 'success' : 'neutral'} dot>
                  {t.policies.maxActiveBadge.replace('{count}', String(p.max_active))}
                </Badge>
                <div className="flex flex-wrap gap-1.5">
                  {(p.repo_patterns.length ? p.repo_patterns : ['*']).map((pat) => (
                    <span
                      key={pat}
                      className="rounded-md border border-[var(--app-border)] bg-[var(--app-surface-muted)] px-2 py-1 font-mono text-xs text-[var(--app-fg-muted)] break-all"
                    >
                      {pat}
                    </span>
                  ))}
                </div>
              </div>
            </DomainCard>
          ))}
        </div>
      )}

      <ConfirmDialog
        open={Boolean(deletePoolTarget)}
        onOpenChange={(open) => !open && setDeletePoolTarget(null)}
        title={t.policies.deletePoolConfirmTitle}
        description={
          deletePoolTarget
            ? `${deletePoolTarget} — ${t.policies.deletePoolConfirmDesc}`
            : t.policies.deletePoolConfirmDesc
        }
        confirmLabel={t.policies.delete}
        cancelLabel={t.status.cancel}
        danger
        loading={deletePoolMut.isPending}
        onConfirm={() => {
          if (deletePoolTarget) deletePoolMut.mutate(deletePoolTarget)
        }}
      />
    </div>
  )
}
