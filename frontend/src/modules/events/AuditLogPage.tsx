import { useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { api } from '@/api/client'
import { Badge } from '@/components/ui/badge'
import { Card, CardContent } from '@/components/ui/card'
import { Input, SelectNative } from '@/components/ui/controls'
import { formatRelativeTime, shortSha } from '@/lib/utils'
import { getMessages } from '@/locales'
import { useUIStore } from '@/stores/uiStore'

function kindVariant(kind: string): 'success' | 'danger' | 'warning' | 'info' | 'neutral' {
  if (kind.includes('merged') || kind === 'ci_passed') return 'success'
  if (kind.includes('eject') || kind.includes('fail')) return 'danger'
  if (kind.includes('dry_run') || kind.includes('cancel') || kind.includes('drift')) return 'warning'
  if (kind.includes('enqueued') || kind.includes('updated') || kind.includes('promoted')) return 'info'
  return 'neutral'
}

export function AuditLogPage() {
  const locale = useUIStore((s) => s.locale)
  const t = getMessages(locale)
  const [repoFilter, setRepoFilter] = useState('')
  const [kindFilter, setKindFilter] = useState('')

  const { data } = useQuery({
    queryKey: ['events', repoFilter, kindFilter],
    queryFn: () =>
      api.listEvents({
        repo: repoFilter.trim() || undefined,
        kind: kindFilter || undefined,
        limit: 100,
      }),
    refetchInterval: 8000,
  })

  const events = data?.events ?? []

  return (
    <div className="space-y-5">
      <div className="flex flex-wrap items-end justify-between gap-3">
        <div>
          <h1 className="text-base font-semibold tracking-tight">{t.events.title}</h1>
          <p className="text-xs text-[var(--fg-muted)] mt-0.5">{t.events.subtitle}</p>
        </div>
        <div className="flex items-center gap-2">
          <Input
            value={repoFilter}
            onChange={(e) => setRepoFilter(e.target.value)}
            placeholder={t.events.filterRepo}
            className="w-52"
          />
          <SelectNative value={kindFilter} onChange={(e) => setKindFilter(e.target.value)} className="w-44">
            <option value="">{t.events.filterKind}</option>
            <option value="enqueued">enqueued</option>
            <option value="branch_updated">branch_updated</option>
            <option value="ci_passed">ci_passed</option>
            <option value="merged">merged</option>
            <option value="ejected">ejected</option>
            <option value="superseded_main_ci_cancelled">superseded_main_ci_cancelled</option>
            <option value="dry_run_skip">dry_run_skip</option>
          </SelectNative>
        </div>
      </div>

      <Card>
        <CardContent className="p-0 overflow-x-auto">
          <table className="w-full text-left text-xs">
            <thead className="border-b border-[var(--border)] bg-[var(--bg-subtle)] text-[11px] text-[var(--fg-muted)]">
              <tr>
                <th className="px-4 py-2.5 font-medium">{t.events.time}</th>
                <th className="px-4 py-2.5 font-medium">{t.events.repo}</th>
                <th className="px-4 py-2.5 font-medium">{t.events.kind}</th>
                <th className="px-4 py-2.5 font-medium">{t.events.transition}</th>
                <th className="px-4 py-2.5 font-medium">{t.events.message}</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-[var(--border)]">
              {events.length === 0 ? (
                <tr>
                  <td colSpan={5} className="px-4 py-8 text-center text-[var(--fg-muted)]">
                    {t.events.empty}
                  </td>
                </tr>
              ) : (
                events.map((ev) => (
                  <tr key={ev.id} className="hover:bg-[var(--bg-subtle)]/40">
                    <td className="px-4 py-2.5 whitespace-nowrap text-[11px] text-[var(--fg-muted)] tabular-nums">
                      {formatRelativeTime(ev.created_at)}
                    </td>
                    <td className="px-4 py-2.5 whitespace-nowrap font-mono">
                      {ev.repo_full_name}
                      {ev.pr_number > 0 ? `#${ev.pr_number}` : ''}
                    </td>
                    <td className="px-4 py-2.5 whitespace-nowrap">
                      <Badge variant={kindVariant(ev.kind)}>{ev.kind}</Badge>
                    </td>
                    <td className="px-4 py-2.5 whitespace-nowrap font-mono text-[11px] text-[var(--fg-muted)]">
                      {ev.from_state || ev.to_state ? `${ev.from_state || '·'} → ${ev.to_state || '·'}` : '—'}
                      {ev.head_sha ? ` (${shortSha(ev.head_sha)})` : ''}
                    </td>
                    <td className="px-4 py-2.5 text-[var(--fg)]">{ev.message}</td>
                  </tr>
                ))
              )}
            </tbody>
          </table>
        </CardContent>
      </Card>
    </div>
  )
}
