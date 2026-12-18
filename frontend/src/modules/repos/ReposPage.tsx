import { useMutation, useQuery } from '@tanstack/react-query'
import { CheckCircle2, ExternalLink, ShieldAlert, ShieldCheck, Tag } from 'lucide-react'
import { api } from '@/api/client'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent } from '@/components/ui/card'
import { getMessages } from '@/locales'
import { useUIStore } from '@/stores/uiStore'

export function ReposPage() {
  const { locale, showToast } = useUIStore()
  const t = getMessages(locale)

  const { data, isLoading } = useQuery({
    queryKey: ['repos'],
    queryFn: api.listRepos,
    refetchInterval: 30000,
  })

  const syncMut = useMutation({
    mutationFn: (fullName: string) => {
      const [owner, repo] = fullName.split('/')
      return api.syncRepoLabels(owner, repo)
    },
    onSuccess: (res) => {
      showToast('success', `${t.repos.synced}: +${res.created.length} / =${res.existing.length}`)
    },
    onError: (e: Error) => showToast('error', e.message),
  })

  const repos = data?.repos ?? []

  return (
    <div className="space-y-5">
      <div>
        <h1 className="text-base font-semibold tracking-tight">{t.repos.title}</h1>
        <p className="text-xs text-[var(--fg-muted)] mt-0.5">{t.repos.subtitle}</p>
      </div>

      <Card>
        <CardContent className="p-0 overflow-x-auto">
          <table className="w-full text-left text-xs">
            <thead className="border-b border-[var(--border)] bg-[var(--bg-subtle)] text-[11px] text-[var(--fg-muted)]">
              <tr>
                <th className="px-4 py-2.5 font-medium">{t.repos.repo}</th>
                <th className="px-4 py-2.5 font-medium">{t.repos.branch}</th>
                <th className="px-4 py-2.5 font-medium">{t.repos.pool}</th>
                <th className="px-4 py-2.5 font-medium">{t.repos.protection}</th>
                <th className="px-4 py-2.5 font-medium text-right">{t.repos.actions}</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-[var(--border)]">
              {isLoading && (
                <tr>
                  <td colSpan={5} className="px-4 py-8 text-center text-[var(--fg-muted)]">
                    Loading...
                  </td>
                </tr>
              )}
              {!isLoading &&
                repos.map((r) => (
                  <tr key={r.full_name} className="hover:bg-[var(--bg-subtle)]/40">
                    <td className="px-4 py-3">
                      <div className="flex items-center gap-2">
                        <a
                          href={r.html_url || '#'}
                          target="_blank"
                          rel="noreferrer"
                          className="font-mono font-medium hover:underline inline-flex items-center gap-1"
                        >
                          {r.full_name}
                          <ExternalLink className="h-3 w-3 text-[var(--fg-muted)]" />
                        </a>
                        {!r.managed && <Badge variant="neutral">{t.repos.unmanaged}</Badge>}
                        {r.managed && r.dry_run && <Badge variant="warning">dry-run</Badge>}
                      </div>
                    </td>
                    <td className="px-4 py-3 font-mono text-[11px] text-[var(--fg-muted)]">
                      {r.default_branch} · {r.default_merge_style || 'merge'}
                    </td>
                    <td className="px-4 py-3">
                      <Badge variant="neutral">{r.pool_name || '—'}</Badge>
                    </td>
                    <td className="px-4 py-3">
                      {r.has_branch_protection ? (
                        <div className="flex flex-wrap items-center gap-1.5">
                          <Badge variant={r.status_check_enabled ? 'success' : 'warning'}>
                            <ShieldCheck className="h-3 w-3" />
                            {t.repos.statusCheck}
                          </Badge>
                          <Badge variant={r.block_on_outdated_branch ? 'success' : 'warning'}>
                            <CheckCircle2 className="h-3 w-3" />
                            {t.repos.outdatedBlock}
                          </Badge>
                          <Badge variant={r.block_admin_merge_override ? 'success' : 'neutral'}>
                            {t.repos.adminBlock}
                          </Badge>
                        </div>
                      ) : (
                        <Badge variant="danger">
                          <ShieldAlert className="h-3 w-3" />
                          {t.repos.noProtection}
                        </Badge>
                      )}
                    </td>
                    <td className="px-4 py-3 text-right">
                      <Button
                        size="sm"
                        variant="outline"
                        onClick={() => syncMut.mutate(r.full_name)}
                        disabled={syncMut.isPending}
                      >
                        <Tag className="h-3 w-3" />
                        <span>{t.repos.syncLabels}</span>
                      </Button>
                    </td>
                  </tr>
                ))}
            </tbody>
          </table>
        </CardContent>
      </Card>
    </div>
  )
}
