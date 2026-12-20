import { useRef, useState, type FormEvent, type ReactNode } from 'react'
import { Link } from 'react-router-dom'
import { useQuery } from '@tanstack/react-query'
import { RefreshCw } from 'lucide-react'
import { api, ApiError, type RepoDiagnostic } from '@/api/client'
import { Badge, type BadgeProps } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  Input,
  Label,
} from '@/components/ui/controls'
import { useAuthCapabilities } from '@/lib/useAuthCapabilities'
import { formatDateTime } from '@/lib/utils'
import { getMessages } from '@/locales'
import { useUIStore } from '@/stores/uiStore'

const rehearsalKind = 'dry_run_merge_ready'

type Status = {
  label: string
  variant: BadgeProps['variant']
  detail: ReactNode
}

function SetupCheck({ title, status }: { title: string; status: Status }) {
  return (
    <li className="min-w-0 space-y-1.5 py-3 first:pt-0 last:pb-0">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h3 className="text-sm font-medium">{title}</h3>
        <Badge variant={status.variant} className="max-w-full whitespace-normal">
          {status.label}
        </Badge>
      </div>
      <div className="min-w-0 text-xs leading-relaxed text-[var(--app-fg-muted)] [overflow-wrap:anywhere]">
        {status.detail}
      </div>
    </li>
  )
}

function queueMode(
  repo: RepoDiagnostic,
  enabled: boolean,
  t: ReturnType<typeof getMessages>['repos']['onboarding'],
): Status {
  if (!repo.managed) return { label: t.unmanaged, variant: 'warning', detail: t.unmanagedDetail }
  if (!enabled || repo.paused) return { label: t.paused, variant: 'warning', detail: t.pausedDetail }
  if (repo.dry_run) return { label: t.dryRun, variant: 'info', detail: t.dryRunDetail }
  return { label: t.live, variant: 'warning', detail: t.liveDetail }
}

function isPermissionError(error: unknown) {
  return error instanceof ApiError && (error.status === 401 || error.status === 403)
}

export function RepoOnboardingDialog({
  initialRepo,
  onClose,
  onRestoreFocus,
}: {
  initialRepo: string
  onClose: () => void
  onRestoreFocus: () => void
}) {
  const locale = useUIStore((s) => s.locale)
  const t = getMessages(locale).repos.onboarding
  const { auth, can } = useAuthCapabilities()
  const canReadEvents = Boolean(auth) && can('events.read')
  const canWritePolicy = Boolean(auth) && can('policies.write')
  const [fullName, setFullName] = useState(initialRepo)
  const [repoInput, setRepoInput] = useState('')
  const [invalidRepo, setInvalidRepo] = useState(false)
  const headingFocus = useRef<HTMLSpanElement>(null)
  const repoKey = fullName.toLowerCase()

  const diagnostics = useQuery({
    queryKey: ['repo-onboarding', repoKey],
    queryFn: () => api.getDiagnosticBrief({ repo: fullName, window: '24h' }),
    enabled: Boolean(fullName),
    retry: false,
    refetchOnWindowFocus: false,
    refetchOnReconnect: false,
  })
  const observations = useQuery({
    queryKey: ['repo-onboarding', repoKey, rehearsalKind],
    queryFn: () => api.listEvents({ repo: fullName, kind: rehearsalKind, limit: 1 }),
    enabled: Boolean(fullName) && canReadEvents,
    retry: false,
    refetchOnWindowFocus: false,
    refetchOnReconnect: false,
  })

  const matchesRepo = (name: string) => name.toLowerCase() === repoKey
  const brief = diagnostics.isError ? undefined : diagnostics.data
  const repo = brief?.repos?.find((entry) => matchesRepo(entry.full_name))
  const queue = brief?.live_queues?.find((entry) => matchesRepo(entry.repo_full_name))
  const pool = brief?.pools?.find((entry) => entry.enabled && entry.name === repo?.pool_name)
  const protection = repo?.has_branch_protection
  const contexts = protection && repo.status_check_enabled ? repo.status_check_contexts.filter(Boolean) : []
  const receivedWebhook = brief?.repo_webhook_evidence
  const webhook = receivedWebhook && matchesRepo(receivedWebhook.repo_full_name) ? receivedWebhook : undefined
  const observation =
    canReadEvents && !observations.isError
      ? observations.data?.events?.find(
          (event) =>
            matchesRepo(event.repo_full_name) &&
            event.kind === rehearsalKind &&
            event.pr_number > 0 &&
            Boolean(event.head_sha),
        )
      : undefined
  const currentObservation = Boolean(
    observation &&
    repo?.dry_run &&
    queue?.dry_run &&
    queue.items.some(
      (item) =>
        item.state === 'QUEUED' &&
        item.base_branch === repo.default_branch &&
        item.pr_number === observation.pr_number &&
        item.head_sha === observation.head_sha &&
        Date.parse(item.enqueued_at) <= Date.parse(observation.created_at),
    ),
  )

  let rehearsal: Status = {
    label: t.pending,
    variant: 'neutral',
    detail: repo ? t.rehearsalAction.replace('{branch}', repo.default_branch) : t.rehearsalUnconfirmed,
  }
  if ((auth && !canReadEvents) || isPermissionError(observations.error)) {
    rehearsal = { label: t.unavailable, variant: 'warning', detail: t.rehearsalDenied }
  } else if (observations.isError) {
    rehearsal = { label: t.unavailable, variant: 'warning', detail: t.rehearsalReadFailed }
  } else if (observation) {
    const audit = new URLSearchParams({
      repo: fullName,
      pr: String(observation.pr_number),
      kind: rehearsalKind,
    })
    rehearsal = {
      label: currentObservation ? t.rehearsalObserved : t.rehearsalHistorical,
      variant: currentObservation ? 'info' : 'neutral',
      detail: (
        <div className="space-y-1.5">
          <div className="flex min-w-0 flex-wrap items-baseline gap-x-2 gap-y-1">
            <span className="font-medium text-[var(--app-fg)]">PR #{observation.pr_number}</span>
            <code>{observation.head_sha}</code>
            <time dateTime={observation.created_at}>{formatDateTime(observation.created_at, locale)}</time>
          </div>
          <p>{currentObservation ? t.rehearsalScope : t.rehearsalHistoricalDetail}</p>
          <Link className="text-[var(--app-primary-text)] underline" to={`/events?${audit}`}>
            {t.evidenceLink}
          </Link>
        </div>
      ),
    }
  }

  function checkRepo(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const name = repoInput.trim()
    if (!/^[^/\s]+\/[^/\s]+$/.test(name)) {
      setInvalidRepo(true)
      return
    }
    setInvalidRepo(false)
    if (name.toLowerCase() === repoKey) refresh()
    else setFullName(name)
  }

  function refresh() {
    void diagnostics.refetch()
    if (canReadEvents) void observations.refetch()
  }

  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent
        className="w-[min(92vw,36rem)]"
        showClose={false}
        onOpenAutoFocus={(event) => {
          if (!initialRepo) return
          event.preventDefault()
          headingFocus.current?.focus({ preventScroll: true })
        }}
        onCloseAutoFocus={(event) => {
          event.preventDefault()
          onRestoreFocus()
        }}
      >
        <DialogHeader className="pr-0">
          <DialogTitle>
            <span ref={headingFocus} tabIndex={-1}>
              {t.title}
            </span>
          </DialogTitle>
          <DialogDescription className="[overflow-wrap:anywhere]">{initialRepo || t.chooseRepo}</DialogDescription>
        </DialogHeader>

        {!initialRepo && (
          <form className="mt-4 space-y-1.5" onSubmit={checkRepo}>
            <Label htmlFor="onboarding-repository">{t.repositoryInput}</Label>
            <div className="flex flex-wrap items-center gap-2">
              <Input
                id="onboarding-repository"
                placeholder="owner/repo"
                value={repoInput}
                onChange={(event) => {
                  setRepoInput(event.target.value)
                  setInvalidRepo(false)
                }}
                aria-invalid={invalidRepo}
                aria-describedby={invalidRepo ? 'onboarding-repository-error' : undefined}
                className="w-full min-w-0 sm:flex-1"
              />
              <Button type="submit" disabled={!repoInput.trim() || diagnostics.isFetching}>
                {t.checkRepository}
              </Button>
            </div>
            {invalidRepo && (
              <p id="onboarding-repository-error" className="text-xs text-[var(--app-danger)]" role="alert">
                {t.invalidRepo}
              </p>
            )}
          </form>
        )}
        {fullName && diagnostics.isPending && (
          <p className="mt-4 text-sm" role="status">
            {t.loading}
          </p>
        )}
        {diagnostics.isError && (
          <p className="mt-4 text-sm text-[var(--app-warning)]" role="alert">
            {isPermissionError(diagnostics.error)
              ? t.dashboardDenied
              : diagnostics.error instanceof ApiError && diagnostics.error.status === 404
                ? t.botUnconfirmed
                : t.checksUnavailable}
          </p>
        )}
        {brief && (
          <ul className="mt-4 divide-y divide-[var(--app-border)]" aria-label={fullName}>
            <SetupCheck
              title={t.botTitle}
              status={
                repo
                  ? { label: t.confirmed, variant: 'success', detail: t.botReadable }
                  : { label: t.pending, variant: 'warning', detail: t.botUnconfirmed }
              }
            />
            {repo && (
              <>
                <SetupCheck
                  title={t.protectionTitle}
                  status={
                    protection
                      ? {
                          label: t.confirmed,
                          variant: 'success',
                          detail: t.protectionRead.replace('{branch}', repo.default_branch),
                        }
                      : {
                          label: t.pending,
                          variant: 'warning',
                          detail: t.protectionMissing.replace('{branch}', repo.default_branch),
                        }
                  }
                />
                <SetupCheck
                  title={t.checksTitle}
                  status={
                    contexts.length > 0
                      ? { label: t.confirmed, variant: 'success', detail: contexts.join(', ') }
                      : {
                          label: protection ? t.missing : t.pending,
                          variant: 'warning',
                          detail: protection ? t.checksMissing : t.checksUnconfirmed,
                        }
                  }
                />
              </>
            )}
            <SetupCheck
              title={t.poolTitle}
              status={
                pool
                  ? {
                      label: t.confirmed,
                      variant: 'success',
                      detail: t.poolLimit.replace('{pool}', pool.name).replace('{count}', String(pool.max_active)),
                    }
                  : {
                      label: repo ? t.missing : t.pending,
                      variant: 'warning',
                      detail: repo ? t.poolMissing : t.poolUnconfirmed,
                    }
              }
            />
            {repo && <SetupCheck title={t.modeTitle} status={queueMode(repo, brief.global_policy.enabled, t)} />}
            <SetupCheck
              title={t.webhookTitle}
              status={{
                label: webhook ? (webhook.stale ? t.webhookStale : t.webhookAccepted) : t.pending,
                variant: webhook ? (webhook.stale ? 'warning' : 'info') : 'neutral',
                detail: (
                  <div className="space-y-1.5">
                    {webhook ? (
                      <>
                        <div className="flex flex-wrap items-baseline gap-x-2 gap-y-1">
                          <code>{webhook.event}</code>
                          <time dateTime={webhook.received_at}>{formatDateTime(webhook.received_at, locale)}</time>
                        </div>
                        {webhook.stale && <p>{t.webhookStaleDetail}</p>}
                      </>
                    ) : (
                      <p>{t.webhookUnverified}</p>
                    )}
                    <p>{t.webhookManual}</p>
                    {repo?.html_url && (
                      <a
                        className="text-[var(--app-primary-text)] underline"
                        href={repo.html_url}
                        target="_blank"
                        rel="noreferrer"
                      >
                        {t.webhookForgeLink}
                      </a>
                    )}
                  </div>
                ),
              }}
            />
            <SetupCheck title={t.rehearsalTitle} status={rehearsal} />
          </ul>
        )}
        {repo?.managed && repo.dry_run && (
          <p className="mt-4 rounded-lg bg-[var(--app-surface-muted)] px-3 py-2.5 text-xs leading-relaxed text-[var(--app-fg-muted)]">
            {canWritePolicy ? t.policyNext : t.policyDenied}
          </p>
        )}
        <DialogFooter>
          <Button variant="ghost" onClick={onClose}>
            {t.close}
          </Button>
          {fullName && (
            <Button variant="outline" onClick={refresh} disabled={diagnostics.isFetching || observations.isFetching}>
              <RefreshCw className="h-3.5 w-3.5" />
              {t.refresh}
            </Button>
          )}
          {repo?.managed && canWritePolicy && (
            <Button asChild>
              <Link to="/policies">{t.policyAction}</Link>
            </Button>
          )}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
