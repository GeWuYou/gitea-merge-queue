import { useEffect, useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Plus, Save, Trash2 } from 'lucide-react'
import { api, type GlobalPolicy, type RepoOverride, type RunnerPool } from '@/api/client'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import { Input, SelectNative, Switch, Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/controls'
import { getMessages } from '@/locales'
import { useUIStore } from '@/stores/uiStore'

function csvToList(v: string): string[] {
  return v
    .split(',')
    .map((s) => s.trim())
    .filter(Boolean)
}

export function PoliciesPage() {
  const { locale, showToast } = useUIStore()
  const t = getMessages(locale)
  const qc = useQueryClient()

  const { data: globalData } = useQuery({ queryKey: ['policy-global'], queryFn: api.getGlobalPolicy })
  const { data: poolsData } = useQuery({ queryKey: ['policy-pools'], queryFn: api.listPools })
  const { data: overridesData } = useQuery({ queryKey: ['policy-repos'], queryFn: api.listRepoOverrides })

  const [form, setForm] = useState<GlobalPolicy | null>(null)
  const [allowText, setAllowText] = useState('')
  const [denyText, setDenyText] = useState('')
  const [wfText, setWfText] = useState('')

  // Pool editor state
  const [poolName, setPoolName] = useState('')
  const [poolMax, setPoolMax] = useState(1)
  const [poolPatterns, setPoolPatterns] = useState('*')
  const [poolEnabled, setPoolEnabled] = useState(true)

  // Repo override editor state
  const [ovRepo, setOvRepo] = useState('')
  const [ovMergeMethod, setOvMergeMethod] = useState('')
  const [ovDryRun, setOvDryRun] = useState<'inherit' | 'true' | 'false'>('inherit')
  const [ovCancelMain, setOvCancelMain] = useState<'inherit' | 'true' | 'false'>('inherit')
  const [ovPaused, setOvPaused] = useState(false)

  useEffect(() => {
    if (globalData) {
      setForm(globalData)
      setAllowText(globalData.repo_allowlist.join(', '))
      setDenyText(globalData.repo_denylist.join(', '))
      setWfText(globalData.superseded_main_workflows.join(', '))
    }
  }, [globalData])

  const saveGlobalMut = useMutation({
    mutationFn: (next: GlobalPolicy) => api.updateGlobalPolicy(next),
    onSuccess: () => {
      showToast('success', t.policies.saved)
      void qc.invalidateQueries({ queryKey: ['policy-global'] })
      void qc.invalidateQueries({ queryKey: ['overview'] })
    },
    onError: (e: Error) => showToast('error', e.message),
  })

  const savePoolMut = useMutation({
    mutationFn: (pool: RunnerPool) => api.upsertPool(pool),
    onSuccess: () => {
      showToast('success', t.policies.saved)
      setPoolName('')
      void qc.invalidateQueries({ queryKey: ['policy-pools'] })
      void qc.invalidateQueries({ queryKey: ['overview'] })
    },
    onError: (e: Error) => showToast('error', e.message),
  })

  const deletePoolMut = useMutation({
    mutationFn: (name: string) => api.deletePool(name),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ['policy-pools'] })
      void qc.invalidateQueries({ queryKey: ['overview'] })
    },
    onError: (e: Error) => showToast('error', e.message),
  })

  const saveOverrideMut = useMutation({
    mutationFn: ({ owner, repo, ov }: { owner: string; repo: string; ov: RepoOverride }) =>
      api.upsertRepoOverride(owner, repo, ov),
    onSuccess: () => {
      showToast('success', t.policies.saved)
      setOvRepo('')
      void qc.invalidateQueries({ queryKey: ['policy-repos'] })
      void qc.invalidateQueries({ queryKey: ['queues'] })
    },
    onError: (e: Error) => showToast('error', e.message),
  })

  const deleteOverrideMut = useMutation({
    mutationFn: ({ owner, repo }: { owner: string; repo: string }) => api.deleteRepoOverride(owner, repo),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ['policy-repos'] })
      void qc.invalidateQueries({ queryKey: ['queues'] })
    },
    onError: (e: Error) => showToast('error', e.message),
  })

  function handleSaveGlobal(e: React.FormEvent) {
    e.preventDefault()
    if (!form) return
    saveGlobalMut.mutate({
      ...form,
      repo_allowlist: csvToList(allowText),
      repo_denylist: csvToList(denyText),
      superseded_main_workflows: csvToList(wfText),
    })
  }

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

  function handleSaveOverride(e: React.FormEvent) {
    e.preventDefault()
    const [owner, repo] = ovRepo.trim().split('/')
    if (!owner || !repo) {
      showToast('error', 'Format must be owner/repo')
      return
    }
    const ov: RepoOverride = {
      repo_full_name: `${owner}/${repo}`,
      paused: ovPaused,
      merge_method: ovMergeMethod || undefined,
      dry_run: ovDryRun === 'inherit' ? null : ovDryRun === 'true',
      cancel_superseded_main_ci: ovCancelMain === 'inherit' ? null : ovCancelMain === 'true',
    }
    saveOverrideMut.mutate({ owner, repo, ov })
  }

  return (
    <div className="space-y-5">
      <div>
        <h1 className="text-base font-semibold tracking-tight">{t.policies.title}</h1>
        <p className="text-xs text-[var(--fg-muted)] mt-0.5">{t.policies.subtitle}</p>
      </div>

      <Tabs defaultValue="global" className="space-y-4">
        <TabsList>
          <TabsTrigger value="global">{t.policies.globalTab}</TabsTrigger>
          <TabsTrigger value="pools">{t.policies.poolsTab}</TabsTrigger>
          <TabsTrigger value="repos">{t.policies.reposTab}</TabsTrigger>
        </TabsList>

        <TabsContent value="global">
          {form && (
            <Card>
              <CardContent className="p-5">
                <form onSubmit={handleSaveGlobal} className="space-y-5">
                  <div className="grid grid-cols-1 md:grid-cols-3 gap-4">
                    <label className="flex items-center justify-between gap-2 rounded-md border border-[var(--border)] p-3">
                      <span className="text-xs font-medium">{t.policies.enabled}</span>
                      <Switch checked={form.enabled} onCheckedChange={(v) => setForm({ ...form, enabled: v })} />
                    </label>
                    <label className="flex items-center justify-between gap-2 rounded-md border border-[var(--border)] p-3">
                      <span className="text-xs font-medium">{t.policies.dryRun}</span>
                      <Switch checked={form.dry_run} onCheckedChange={(v) => setForm({ ...form, dry_run: v })} />
                    </label>
                    <label className="flex items-center justify-between gap-2 rounded-md border border-[var(--border)] p-3">
                      <span className="text-xs font-medium">{t.policies.cancelMainCI}</span>
                      <Switch
                        checked={form.cancel_superseded_main_ci}
                        onCheckedChange={(v) => setForm({ ...form, cancel_superseded_main_ci: v })}
                      />
                    </label>
                  </div>

                  <div className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-3 gap-4">
                    <div className="space-y-1">
                      <label className="text-[11px] font-medium text-[var(--fg-muted)]">{t.policies.mergeMethod}</label>
                      <SelectNative
                        value={form.merge_method}
                        onChange={(e) => setForm({ ...form, merge_method: e.target.value as GlobalPolicy['merge_method'] })}
                      >
                        <option value="auto">auto (repo default)</option>
                        <option value="merge">merge</option>
                        <option value="squash">squash</option>
                        <option value="rebase">rebase</option>
                        <option value="rebase-merge">rebase-merge</option>
                        <option value="fast-forward-only">fast-forward-only</option>
                      </SelectNative>
                    </div>
                    <div className="space-y-1">
                      <label className="text-[11px] font-medium text-[var(--fg-muted)]">{t.policies.updateStyle}</label>
                      <SelectNative
                        value={form.update_style}
                        onChange={(e) => setForm({ ...form, update_style: e.target.value as GlobalPolicy['update_style'] })}
                      >
                        <option value="merge">merge</option>
                        <option value="rebase">rebase</option>
                      </SelectNative>
                    </div>
                    <div className="space-y-1">
                      <label className="text-[11px] font-medium text-[var(--fg-muted)]">{t.policies.deleteBranch}</label>
                      <SelectNative
                        value={form.delete_branch_after_merge}
                        onChange={(e) =>
                          setForm({
                            ...form,
                            delete_branch_after_merge: e.target.value as GlobalPolicy['delete_branch_after_merge'],
                          })
                        }
                      >
                        <option value="repo_default">repo_default</option>
                        <option value="true">true</option>
                        <option value="false">false</option>
                      </SelectNative>
                    </div>
                    <div className="space-y-1">
                      <label className="text-[11px] font-medium text-[var(--fg-muted)]">{t.policies.requiredChecksMode}</label>
                      <SelectNative
                        value={form.required_checks_mode}
                        onChange={(e) =>
                          setForm({
                            ...form,
                            required_checks_mode: e.target.value as GlobalPolicy['required_checks_mode'],
                          })
                        }
                      >
                        <option value="branch_protection">branch_protection</option>
                        <option value="explicit">explicit</option>
                        <option value="any_success">any_success</option>
                      </SelectNative>
                    </div>
                    <div className="space-y-1">
                      <label className="text-[11px] font-medium text-[var(--fg-muted)]">{t.policies.onActivePush}</label>
                      <SelectNative
                        value={form.on_active_push}
                        onChange={(e) =>
                          setForm({ ...form, on_active_push: e.target.value as GlobalPolicy['on_active_push'] })
                        }
                      >
                        <option value="reverify">reverify</option>
                        <option value="requeue_tail">requeue_tail</option>
                        <option value="eject">eject</option>
                      </SelectNative>
                    </div>
                    <div className="space-y-1">
                      <label className="text-[11px] font-medium text-[var(--fg-muted)]">{t.policies.ciTimeout}</label>
                      <Input
                        type="number"
                        min={1}
                        max={360}
                        value={form.ci_timeout_min}
                        onChange={(e) => setForm({ ...form, ci_timeout_min: Number(e.target.value) })}
                      />
                    </div>
                    <div className="space-y-1">
                      <label className="text-[11px] font-medium text-[var(--fg-muted)]">{t.policies.ciAppearTimeout}</label>
                      <Input
                        type="number"
                        min={10}
                        max={1800}
                        value={form.ci_appear_timeout_sec}
                        onChange={(e) => setForm({ ...form, ci_appear_timeout_sec: Number(e.target.value) })}
                      />
                    </div>
                    <div className="space-y-1">
                      <label className="text-[11px] font-medium text-[var(--fg-muted)]">{t.policies.reconcileActive}</label>
                      <Input
                        type="number"
                        min={3}
                        max={300}
                        value={form.reconcile_active_sec}
                        onChange={(e) => setForm({ ...form, reconcile_active_sec: Number(e.target.value) })}
                      />
                    </div>
                    <div className="space-y-1">
                      <label className="text-[11px] font-medium text-[var(--fg-muted)]">{t.policies.reconcileIdle}</label>
                      <Input
                        type="number"
                        min={15}
                        max={3600}
                        value={form.reconcile_idle_sec}
                        onChange={(e) => setForm({ ...form, reconcile_idle_sec: Number(e.target.value) })}
                      />
                    </div>
                  </div>

                  <div className="grid grid-cols-1 md:grid-cols-3 gap-4">
                    <div className="space-y-1">
                      <label className="text-[11px] font-medium text-[var(--fg-muted)]">{t.policies.allowlist}</label>
                      <Input value={allowText} onChange={(e) => setAllowText(e.target.value)} placeholder="gewuyou/*" />
                    </div>
                    <div className="space-y-1">
                      <label className="text-[11px] font-medium text-[var(--fg-muted)]">{t.policies.denylist}</label>
                      <Input value={denyText} onChange={(e) => setDenyText(e.target.value)} placeholder="org/legacy-*" />
                    </div>
                    <div className="space-y-1">
                      <label className="text-[11px] font-medium text-[var(--fg-muted)]">{t.policies.mainWorkflows}</label>
                      <Input value={wfText} onChange={(e) => setWfText(e.target.value)} placeholder="ci.yml, ci.yaml" />
                    </div>
                  </div>

                  <div className="flex items-center justify-between pt-2 border-t border-[var(--border)]">
                    <span className="text-[11px] font-mono text-[var(--fg-muted)]">CAS v{form.version}</span>
                    <Button type="submit" disabled={saveGlobalMut.isPending}>
                      <Save className="h-3.5 w-3.5" />
                      <span>{t.policies.save}</span>
                    </Button>
                  </div>
                </form>
              </CardContent>
            </Card>
          )}
        </TabsContent>

        <TabsContent value="pools" className="space-y-4">
          <Card>
            <CardContent className="p-4">
              <form onSubmit={handleSavePool} className="grid grid-cols-1 md:grid-cols-4 gap-3 items-end">
                <div className="space-y-1">
                  <label className="text-[11px] font-medium text-[var(--fg-muted)]">{t.policies.poolName}</label>
                  <Input value={poolName} onChange={(e) => setPoolName(e.target.value)} placeholder="gewuyou-ci" required />
                </div>
                <div className="space-y-1">
                  <label className="text-[11px] font-medium text-[var(--fg-muted)]">{t.policies.maxActive}</label>
                  <Input
                    type="number"
                    min={1}
                    max={100}
                    value={poolMax}
                    onChange={(e) => setPoolMax(Number(e.target.value))}
                  />
                </div>
                <div className="space-y-1">
                  <label className="text-[11px] font-medium text-[var(--fg-muted)]">{t.policies.repoPatterns}</label>
                  <Input
                    value={poolPatterns}
                    onChange={(e) => setPoolPatterns(e.target.value)}
                    placeholder="gewuyou/CoreGrid, gewuyou/NeonFrontline"
                  />
                </div>
                <div className="flex items-center gap-2">
                  <Switch checked={poolEnabled} onCheckedChange={setPoolEnabled} />
                  <Button type="submit" className="flex-1" disabled={savePoolMut.isPending}>
                    <Plus className="h-3.5 w-3.5" />
                    <span>{t.policies.addPool}</span>
                  </Button>
                </div>
              </form>
            </CardContent>
          </Card>

          <div className="grid grid-cols-1 md:grid-cols-2 gap-3">
            {(poolsData?.pools ?? []).map((p) => (
              <Card key={p.name}>
                <CardHeader>
                  <div className="flex items-center gap-2">
                    <CardTitle className="font-mono">{p.name}</CardTitle>
                    <Badge variant={p.enabled ? 'success' : 'neutral'}>max_active={p.max_active}</Badge>
                  </div>
                  <div className="flex items-center gap-1.5">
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
                      Edit
                    </Button>
                    <Button size="sm" variant="danger" onClick={() => deletePoolMut.mutate(p.name)}>
                      <Trash2 className="h-3 w-3" />
                    </Button>
                  </div>
                </CardHeader>
                <CardContent className="text-xs font-mono text-[var(--fg-muted)]">
                  {p.repo_patterns.join(', ') || '*'}
                </CardContent>
              </Card>
            ))}
          </div>
        </TabsContent>

        <TabsContent value="repos" className="space-y-4">
          <Card>
            <CardContent className="p-4">
              <form onSubmit={handleSaveOverride} className="grid grid-cols-1 md:grid-cols-5 gap-3 items-end">
                <div className="space-y-1">
                  <label className="text-[11px] font-medium text-[var(--fg-muted)]">{t.policies.repoName}</label>
                  <Input value={ovRepo} onChange={(e) => setOvRepo(e.target.value)} placeholder="gewuyou/CoreGrid" required />
                </div>
                <div className="space-y-1">
                  <label className="text-[11px] font-medium text-[var(--fg-muted)]">{t.policies.mergeMethod}</label>
                  <SelectNative value={ovMergeMethod} onChange={(e) => setOvMergeMethod(e.target.value)}>
                    <option value="">inherit</option>
                    <option value="merge">merge</option>
                    <option value="squash">squash</option>
                    <option value="rebase">rebase</option>
                  </SelectNative>
                </div>
                <div className="space-y-1">
                  <label className="text-[11px] font-medium text-[var(--fg-muted)]">dry_run</label>
                  <SelectNative
                    value={ovDryRun}
                    onChange={(e) => setOvDryRun(e.target.value as 'inherit' | 'true' | 'false')}
                  >
                    <option value="inherit">inherit</option>
                    <option value="false">false (live)</option>
                    <option value="true">true (dry-run)</option>
                  </SelectNative>
                </div>
                <div className="space-y-1">
                  <label className="text-[11px] font-medium text-[var(--fg-muted)]">cancel_main_ci</label>
                  <SelectNative
                    value={ovCancelMain}
                    onChange={(e) => setOvCancelMain(e.target.value as 'inherit' | 'true' | 'false')}
                  >
                    <option value="inherit">inherit</option>
                    <option value="true">true</option>
                    <option value="false">false</option>
                  </SelectNative>
                </div>
                <div className="flex items-center gap-2">
                  <Switch checked={ovPaused} onCheckedChange={setOvPaused} />
                  <Button type="submit" className="flex-1" disabled={saveOverrideMut.isPending}>
                    <Save className="h-3.5 w-3.5" />
                    <span>{t.policies.saveOverride}</span>
                  </Button>
                </div>
              </form>
            </CardContent>
          </Card>

          <div className="space-y-2">
            {(overridesData?.overrides ?? []).map((ov) => {
              const [o, r] = ov.repo_full_name.split('/')
              return (
                <Card key={ov.repo_full_name}>
                  <CardContent className="p-3.5 flex flex-wrap items-center justify-between gap-2 text-xs">
                    <div className="flex items-center flex-wrap gap-2">
                      <span className="font-mono font-semibold">{ov.repo_full_name}</span>
                      {ov.paused && <Badge variant="warning">paused</Badge>}
                      {ov.dry_run !== null && ov.dry_run !== undefined && (
                        <Badge variant={ov.dry_run ? 'warning' : 'success'}>dry_run={String(ov.dry_run)}</Badge>
                      )}
                      {ov.merge_method && <Badge variant="neutral">merge={ov.merge_method}</Badge>}
                    </div>
                    <Button size="sm" variant="danger" onClick={() => deleteOverrideMut.mutate({ owner: o, repo: r })}>
                      <Trash2 className="h-3 w-3" />
                    </Button>
                  </CardContent>
                </Card>
              )
            })}
          </div>
        </TabsContent>
      </Tabs>
    </div>
  )
}
