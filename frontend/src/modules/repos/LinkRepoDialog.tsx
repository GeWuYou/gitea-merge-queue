import { useMemo, useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Link2, Lock, Search } from 'lucide-react'
import { api, type AvailableRepo, type LinkRepoRequest } from '@/api/client'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  AppScrollArea,
  AppSelect,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  Input,
  Label,
  Skeleton,
  Switch,
} from '@/components/ui/controls'
import { cn } from '@/lib/utils'
import { resolveApiErrorMessage } from '@/api/clientError'
import { getMessages } from '@/locales'
import { useUIStore } from '@/stores/uiStore'

export interface LinkRepoDialogProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  onLinked: (repoFullName: string) => void
}

export function LinkRepoDialog({ open, onOpenChange, onLinked }: LinkRepoDialogProps) {
  const { locale, showToast } = useUIStore()
  const t = getMessages(locale)
  const qc = useQueryClient()

  const [availSearch, setAvailSearch] = useState('')
  const [selectedRepo, setSelectedRepo] = useState('')
  const [grantBot, setGrantBot] = useState(true)
  const [botPermission, setBotPermission] = useState<'admin' | 'write'>('admin')
  const [enrollOverride, setEnrollOverride] = useState<'inherit' | 'auto_ready' | 'label'>('inherit')
  const [poolName, setPoolName] = useState('__default__')
  const [dryRun, setDryRun] = useState(true)
  const [syncLabels, setSyncLabels] = useState(false)
  const [enableBatch, setEnableBatch] = useState(false)

  const { data: availData, isLoading: availLoading } = useQuery({
    queryKey: ['repos-available'],
    queryFn: () => api.listAvailableRepos(),
    enabled: open,
  })

  const { data: poolsData } = useQuery({
    queryKey: ['pools'],
    queryFn: api.listPools,
    enabled: open,
  })

  const linkMut = useMutation({
    mutationFn: ({ owner, repo, body }: { owner: string; repo: string; body: LinkRepoRequest }) =>
      api.linkRepo(owner, repo, body),
    onSuccess: (res) => {
      const suffix = res.warnings.length > 0 ? ` (${res.warnings[0]})` : ''
      showToast('success', `${t.repos.linkSuccess}: ${res.repo_full_name}${suffix}`)
      onOpenChange(false)
      setSelectedRepo('')
      setDryRun(true)
      onLinked(res.repo_full_name)
      void qc.invalidateQueries({ queryKey: ['repos-available'] })
      void qc.invalidateQueries({ queryKey: ['queues'] })
      void qc.invalidateQueries({ queryKey: ['overview'] })
      void qc.invalidateQueries({ queryKey: ['analytics'] })
      void qc.invalidateQueries({ queryKey: ['policy-global'] })
    },
    onError: (e: Error) => showToast('error', resolveApiErrorMessage(e, t.apiErrors)),
  })

  const availableRepos = useMemo(() => {
    const list = availData?.repos ?? []
    const q = availSearch.trim().toLowerCase()
    if (!q) return list
    return list.filter((r) => r.full_name.toLowerCase().includes(q) || (r.description || '').toLowerCase().includes(q))
  }, [availData?.repos, availSearch])

  const poolOptions = [
    { value: '__default__', label: t.repos.linkPoolDefault },
    ...(poolsData?.pools ?? []).map((p) => ({
      value: p.name,
      label: t.repos.poolOptionLabel.replace('{name}', p.name).replace('{max}', String(p.max_active)),
    })),
  ]

  function selectAvailableRepo(r: AvailableRepo) {
    setSelectedRepo(r.full_name)
    setGrantBot(!r.bot_accessible)
  }

  function handleLinkSubmit() {
    const trimmed = selectedRepo.trim()
    const parts = trimmed.split('/')
    if (parts.length !== 2 || !parts[0].trim() || !parts[1].trim()) {
      showToast('error', t.repos.onboarding.invalidRepo)
      return
    }
    const body: LinkRepoRequest = {
      grant_bot_collaborator: grantBot,
      bot_permission: botPermission,
      sync_labels: syncLabels,
      enable_batch_prerequisites: enableBatch,
      ...(enrollOverride !== 'inherit' ? { enrollment_mode: enrollOverride } : {}),
      ...(poolName !== '__default__' ? { pool_name: poolName } : {}),
      ...(dryRun ? { dry_run: true } : {}),
    }
    linkMut.mutate({ owner: parts[0].trim(), repo: parts[1].trim(), body })
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent scrollable={false} className="sm:w-[min(94vw,42rem)] p-4 sm:p-6">
        <DialogHeader>
          <DialogTitle>{t.repos.linkDialogTitle}</DialogTitle>
          <DialogDescription>{t.repos.linkDialogDesc}</DialogDescription>
        </DialogHeader>

        <div className="mt-4 space-y-4">
          {availData && !availData.oauth_token_available && (
            <div className="rounded-lg border border-[var(--app-info-border)] bg-[var(--app-info-soft)] px-3.5 py-2.5 text-xs text-[var(--app-fg)]">
              {t.repos.linkOauthNotice}
            </div>
          )}

          <div className="relative">
            <Search className="h-4 w-4 text-[var(--app-fg-faint)] absolute left-3 top-2.5" />
            <Input
              value={availSearch}
              onChange={(e) => setAvailSearch(e.target.value)}
              placeholder={t.repos.linkSearchPlaceholder}
              aria-label={t.repos.linkSearchPlaceholder}
              className="pl-9"
            />
          </div>

          <AppScrollArea className="rounded-xl border border-[var(--app-border)]" viewportClassName="max-h-52">
            <div className="divide-y divide-[var(--app-border)]">
              {availLoading ? (
                <div className="p-3 space-y-2">
                  <Skeleton className="h-9 w-full" />
                  <Skeleton className="h-9 w-full" />
                </div>
              ) : availableRepos.length === 0 ? (
                <div className="p-4 text-xs text-[var(--app-fg-muted)] text-center">{t.repos.empty}</div>
              ) : (
                availableRepos.map((r) => {
                  const active = selectedRepo.toLowerCase() === r.full_name.toLowerCase()
                  return (
                    <button
                      key={r.full_name}
                      type="button"
                      aria-pressed={active}
                      onClick={() => selectAvailableRepo(r)}
                      className={cn(
                        'w-full text-left px-3.5 py-2.5 flex items-center justify-between gap-2 transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-[var(--app-ring)]',
                        active ? 'bg-[var(--app-primary-soft)]' : 'hover:bg-[var(--app-surface-hover)]',
                      )}
                    >
                      <div className="min-w-0">
                        <div className="font-mono text-xs font-semibold text-[var(--app-fg)] truncate flex items-center gap-1.5">
                          <span>{r.full_name}</span>
                          {r.private && <Lock className="h-3 w-3 text-[var(--app-fg-faint)] shrink-0" />}
                        </div>
                        {r.description && (
                          <div className="text-[11px] text-[var(--app-fg-muted)] truncate mt-0.5">{r.description}</div>
                        )}
                      </div>
                      <div className="flex items-center gap-1.5 shrink-0">
                        {r.managed && <Badge variant="success">{t.repos.linkAlreadyManaged}</Badge>}
                        <Badge variant={r.bot_accessible ? 'info' : 'warning'}>
                          {r.bot_accessible ? t.repos.linkBotAccessible : t.repos.linkNeedsBotGrant}
                        </Badge>
                      </div>
                    </button>
                  )
                })
              )}
            </div>
          </AppScrollArea>

          <div className="space-y-1.5">
            <Label htmlFor="link-repo-manual">{t.repos.linkManualLabel}</Label>
            <Input
              id="link-repo-manual"
              value={selectedRepo}
              onChange={(e) => setSelectedRepo(e.target.value)}
              placeholder={t.repos.linkManualPlaceholder}
              className="font-mono text-xs"
            />
          </div>

          <div className="grid grid-cols-1 sm:grid-cols-2 gap-3 pt-1">
            <div className="space-y-1.5">
              <Label>{t.repos.linkEnrollmentOverride}</Label>
              <AppSelect
                layout="field"
                value={enrollOverride}
                onValueChange={(v) => setEnrollOverride(v as 'inherit' | 'auto_ready' | 'label')}
                options={[
                  { value: 'inherit', label: t.repos.linkEnrollmentInherit },
                  { value: 'auto_ready', label: t.dashboard.enrollmentAutoReady },
                  { value: 'label', label: t.dashboard.enrollmentLabel },
                ]}
              />
            </div>
            <div className="space-y-1.5">
              <Label>{t.repos.linkPoolAttach}</Label>
              <AppSelect layout="field" value={poolName} onValueChange={setPoolName} options={poolOptions} />
            </div>
          </div>

          <div className="rounded-xl border border-[var(--app-border)] bg-[var(--app-surface-muted)]/35 p-3.5 space-y-3">
            <div className="flex flex-col items-stretch gap-2 sm:flex-row sm:items-center sm:justify-between">
              <label className="text-xs text-[var(--app-fg)] font-medium cursor-pointer flex items-center gap-2">
                <Switch checked={grantBot} onCheckedChange={setGrantBot} />
                <span>{t.repos.linkGrantBot}</span>
              </label>
              {grantBot && (
                <AppSelect
                  layout="inline"
                  value={botPermission}
                  onValueChange={(v) => setBotPermission(v as 'admin' | 'write')}
                  options={[
                    { value: 'admin', label: t.repos.botPermAdmin },
                    { value: 'write', label: t.repos.botPermWrite },
                  ]}
                  className="h-8 text-xs"
                />
              )}
            </div>
            <label className="text-xs text-[var(--app-fg)] cursor-pointer flex items-center gap-2">
              <Switch checked={dryRun} onCheckedChange={setDryRun} />
              <span>{t.repos.linkDryRun}</span>
            </label>
            {!dryRun && <p className="text-xs text-[var(--app-warning)]">{t.repos.linkDryRunOff}</p>}
            <label className="text-xs text-[var(--app-fg)] cursor-pointer flex items-center gap-2">
              <Switch checked={syncLabels} onCheckedChange={setSyncLabels} />
              <span>{t.repos.linkSyncLabels}</span>
            </label>
            <label className="text-xs text-[var(--app-fg)] cursor-pointer flex items-center gap-2">
              <Switch checked={enableBatch} onCheckedChange={setEnableBatch} />
              <span>{t.repos.linkEnableBatch}</span>
            </label>
          </div>
        </div>

        <DialogFooter className="mt-5">
          <Button variant="outline" onClick={() => onOpenChange(false)}>
            {t.status.cancel}
          </Button>
          <Button onClick={handleLinkSubmit} disabled={!selectedRepo.trim() || linkMut.isPending}>
            <Link2 className="h-4 w-4" />
            <span>{t.repos.linkSubmit}</span>
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
