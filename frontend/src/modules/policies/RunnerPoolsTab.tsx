import { useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Cpu, Pencil, Plus, Trash2 } from 'lucide-react'
import { api, type RunnerPool } from '@/api/client'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { DomainCard } from '@/components/ui/card'
import { ConfirmDialog, Input, Label, Switch } from '@/components/ui/controls'
import { resolveApiErrorMessage } from '@/api/clientError'
import { getMessages } from '@/locales'
import { useUIStore } from '@/stores/uiStore'
import { csvToList } from './policyHelpers'

export function RunnerPoolsTab({ canWritePolicies }: { canWritePolicies: boolean }) {
  const { locale, showToast } = useUIStore()
  const t = getMessages(locale)
  const qc = useQueryClient()

  const { data: poolsData } = useQuery({ queryKey: ['policy-pools'], queryFn: api.listPools })

  const [poolName, setPoolName] = useState('')
  const [poolMax, setPoolMax] = useState(1)
  const [poolPatterns, setPoolPatterns] = useState('*')
  const [poolEnabled, setPoolEnabled] = useState(true)
  const [deletePoolTarget, setDeletePoolTarget] = useState<string | null>(null)

  const savePoolMut = useMutation({
    mutationFn: (pool: RunnerPool) => api.upsertPool(pool),
    onSuccess: () => {
      showToast('success', t.policies.saved)
      setPoolName('')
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
        <DomainCard title={t.policies.poolsTab} icon={Cpu}>
          <form onSubmit={handleSavePool} className="grid grid-cols-1 md:grid-cols-12 gap-4 items-end min-w-0">
            <div className="space-y-1.5 min-w-0 md:col-span-3">
              <Label htmlFor="pool-name-input">{t.policies.poolName}</Label>
              <Input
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
      )}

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
                      setPoolName(p.name)
                      setPoolMax(p.max_active)
                      setPoolPatterns(p.repo_patterns.join(', '))
                      setPoolEnabled(p.enabled)
                    }}
                  >
                    <Pencil className="h-3.5 w-3.5" />
                    <span>{t.policies.edit}</span>
                  </Button>
                  <Button
                    size="iconSm"
                    variant="danger"
                    aria-label={t.policies.delete}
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
