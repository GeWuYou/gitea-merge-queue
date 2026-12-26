import { Link } from 'react-router-dom'
import { ClipboardCheck, ExternalLink, History, Layers, MoreHorizontal, ScrollText, Tag, Unlink } from 'lucide-react'
import type { RepoDiagnostic } from '@/api/client'
import type { DataTableColumn } from '@/components/data'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { getMessages, type Locale } from '@/locales'
import { formatBatchIncompatibility } from '@/locales/runtimeMessages'
import { RepoEnrollmentBadges, RepoProtectionBadges } from './RepoDiagnosticsWidgets'

interface CreateRepoColumnsOptions {
  locale: Locale
  canWriteRepos: boolean
  canLinkRepos: boolean
  syncPending: boolean
  enableBatchPending: boolean
  onOpenOnboarding: (fullName: string, trigger: HTMLButtonElement) => void
  onNavigateEvents: (fullName: string) => void
  onSyncLabels: (fullName: string) => void
  onEnableBatch: (fullName: string) => void
  onUnlink: (fullName: string) => void
}

export function createRepoColumns({
  locale,
  canWriteRepos,
  canLinkRepos,
  syncPending,
  enableBatchPending,
  onOpenOnboarding,
  onNavigateEvents,
  onSyncLabels,
  onEnableBatch,
  onUnlink,
}: CreateRepoColumnsOptions): DataTableColumn<RepoDiagnostic>[] {
  const t = getMessages(locale)
  return [
    {
      key: 'repo',
      label: t.repos.repo,
      pinned: true,
      cellClassName: 'whitespace-nowrap',
      render: (r) =>
        r.html_url ? (
          <a
            href={r.html_url}
            target="_blank"
            rel="noreferrer"
            className="font-mono font-semibold text-[var(--app-fg)] hover:text-[var(--app-primary-text)] hover:underline inline-flex items-center gap-1.5 whitespace-nowrap"
          >
            <span>{r.full_name}</span>
            <ExternalLink className="h-3.5 w-3.5 text-[var(--app-fg-faint)] shrink-0" />
          </a>
        ) : (
          <span className="font-mono font-semibold text-[var(--app-fg)] whitespace-nowrap">{r.full_name}</span>
        ),
    },
    {
      key: 'enrollment',
      label: t.repos.colEnrollmentStatus,
      render: (r) => (
        <div className="flex flex-wrap items-center gap-1.5">
          <RepoEnrollmentBadges repo={r} locale={locale} />
        </div>
      ),
    },
    {
      key: 'branch',
      label: t.repos.branch,
      cellClassName: 'font-mono text-xs text-[var(--app-fg-muted)] whitespace-nowrap',
      render: (r) => `${r.default_branch} · ${r.default_merge_style || 'merge'}`,
    },
    {
      key: 'pool',
      label: t.repos.pool,
      cellClassName: 'whitespace-nowrap',
      render: (r) => (
        <Badge variant="neutral" className="font-mono">
          {r.pool_name || '—'}
        </Badge>
      ),
    },
    {
      key: 'protection',
      label: t.repos.protection,
      render: (r) => <RepoProtectionBadges repo={r} locale={locale} />,
    },
    {
      key: 'approvals',
      label: t.repos.colApprovals,
      defaultHidden: true,
      align: 'right',
      cellClassName: 'tabular-nums text-xs text-[var(--app-fg-muted)] whitespace-nowrap',
      render: (r) => String(r.required_approvals ?? 0),
    },
    {
      key: 'batch_note',
      label: t.repos.colBatchNote,
      defaultHidden: true,
      cellClassName: 'text-xs text-[var(--app-fg-muted)] max-w-[16rem]',
      render: (r) => formatBatchIncompatibility(r.batch_incompatibility_code, r.batch_incompatibility_reason, t) || '—',
    },
    {
      key: 'actions',
      label: t.repos.actions,
      pinned: true,
      align: 'right',
      cellClassName: 'whitespace-nowrap',
      render: (r) => (
        <div className="inline-flex items-center justify-end gap-1.5">
          <Button size="sm" variant="outline" onClick={(event) => onOpenOnboarding(r.full_name, event.currentTarget)}>
            <ClipboardCheck className="h-3.5 w-3.5" />
            {t.repos.onboarding.action}
          </Button>
          <Button size="sm" variant="ghost" asChild>
            <Link to={`/queues?tab=history&repo=${encodeURIComponent(r.full_name)}`}>
              <History className="h-3.5 w-3.5" />
              <span>{t.repos.viewHistory}</span>
            </Link>
          </Button>
          <DropdownMenu>
            <DropdownMenuTrigger asChild>
              <Button size="iconSm" variant="ghost" aria-label={`${t.status.moreActions}: ${r.full_name}`}>
                <MoreHorizontal className="h-4 w-4" />
              </Button>
            </DropdownMenuTrigger>
            <DropdownMenuContent align="end" className="w-48">
              <DropdownMenuItem onSelect={() => onNavigateEvents(r.full_name)}>
                <ScrollText className="h-3.5 w-3.5 text-[var(--app-fg-muted)]" />
                <span>{t.repos.viewEvents}</span>
              </DropdownMenuItem>
              {canWriteRepos && (
                <DropdownMenuItem disabled={syncPending} onSelect={() => onSyncLabels(r.full_name)}>
                  <Tag className="h-3.5 w-3.5 text-[var(--app-fg-muted)]" />
                  <span>{t.repos.syncLabels}</span>
                </DropdownMenuItem>
              )}
              {canWriteRepos && !r.batch_compatible && (r.required_approvals ?? 0) === 0 && (
                <DropdownMenuItem disabled={enableBatchPending} onSelect={() => onEnableBatch(r.full_name)}>
                  <Layers className="h-3.5 w-3.5 text-[var(--app-fg-muted)]" />
                  <span>{t.repos.enableBatchPrereq}</span>
                </DropdownMenuItem>
              )}
              {canLinkRepos && r.managed && (
                <>
                  <DropdownMenuSeparator />
                  <DropdownMenuItem destructive onSelect={() => onUnlink(r.full_name)}>
                    <Unlink className="h-3.5 w-3.5" />
                    <span>{t.repos.unlinkRepo}</span>
                  </DropdownMenuItem>
                </>
              )}
            </DropdownMenuContent>
          </DropdownMenu>
        </div>
      ),
    },
  ]
}
