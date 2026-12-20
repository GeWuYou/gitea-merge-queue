import type { ReactNode } from 'react'
import { Link } from 'react-router-dom'
import { AlertTriangle, CheckCircle2, Clock, ExternalLink, ShieldAlert, XCircle } from 'lucide-react'
import type { CLIAuthRequestView } from '@/api/client'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent } from '@/components/ui/card'
import { getMessages } from '@/locales'

export type ConsentResolution =
  | { kind: 'idle' }
  | { kind: 'loopback_ok'; callbackUrl: string }
  | { kind: 'oauth_ok'; callbackUrl: string }
  | { kind: 'loopback_unsafe'; rawUrl: string }
  | { kind: 'device_ok' }
  | { kind: 'denied'; callbackUrl?: string }

type CliAuthMessages = ReturnType<typeof getMessages>['access']['cliAuth']

function StatusCardShell({
  icon,
  title,
  titleClassName = 'text-[var(--app-fg)]',
  description,
  role,
  extra,
  actions,
}: {
  icon: ReactNode
  title: string
  titleClassName?: string
  description: string
  role?: 'alert'
  extra?: ReactNode
  actions: ReactNode
}) {
  return (
    <div className="max-w-xl mx-auto py-8">
      <Card>
        <CardContent className="p-6 text-center space-y-4" role={role}>
          {icon}
          <div className="space-y-1.5">
            <h1 className={`text-lg font-semibold ${titleClassName}`}>{title}</h1>
            <p className="text-sm text-[var(--app-fg-muted)] leading-relaxed">{description}</p>
          </div>
          {extra}
          <div className="flex flex-wrap items-center justify-center gap-2 pt-1">{actions}</div>
        </CardContent>
      </Card>
    </div>
  )
}

export function CliAuthorizeMissingView({ tc }: { tc: CliAuthMessages }) {
  return (
    <StatusCardShell
      icon={<AlertTriangle className="h-10 w-10 mx-auto text-[var(--app-warning)]" />}
      title={tc.missingTitle}
      description={tc.missingDesc}
      actions={
        <Button asChild variant="outline">
          <Link to="/access">{tc.backToAccess}</Link>
        </Button>
      }
    />
  )
}

export function CliAuthorizeNotFoundView({ tc, errorMessage }: { tc: CliAuthMessages; errorMessage: string }) {
  return (
    <StatusCardShell
      icon={<ShieldAlert className="h-10 w-10 mx-auto text-[var(--app-danger)]" />}
      title={tc.notFoundTitle}
      description={errorMessage}
      actions={
        <Button asChild variant="outline">
          <Link to="/access">{tc.backToAccess}</Link>
        </Button>
      }
    />
  )
}

export function CliAuthorizeResolutionView({
  resolution,
  tc,
}: {
  resolution: Exclude<ConsentResolution, { kind: 'idle' }>
  tc: CliAuthMessages
}) {
  if (resolution.kind === 'oauth_ok' || resolution.kind === 'loopback_ok') {
    const isOAuth = resolution.kind === 'oauth_ok'
    return (
      <StatusCardShell
        icon={<CheckCircle2 className="h-10 w-10 mx-auto text-[var(--app-success)]" />}
        title={isOAuth ? tc.oauthDoneTitle : tc.loopbackDoneTitle}
        description={isOAuth ? tc.oauthDoneDesc : tc.loopbackDoneDesc}
        actions={
          <>
            <Button asChild>
              <a href={resolution.callbackUrl}>
                <ExternalLink className="h-4 w-4" />
                <span>{isOAuth ? tc.oauthFallbackLink : tc.loopbackFallbackLink}</span>
              </a>
            </Button>
            <Button asChild variant="outline">
              <Link to="/access?tab=sessions">{tc.backToAccess}</Link>
            </Button>
          </>
        }
      />
    )
  }

  if (resolution.kind === 'loopback_unsafe') {
    return (
      <StatusCardShell
        role="alert"
        icon={<ShieldAlert className="h-10 w-10 mx-auto text-[var(--app-danger)]" />}
        title={tc.loopbackUnsafeTitle}
        titleClassName="text-[var(--app-danger)]"
        description={tc.loopbackUnsafeDesc}
        actions={
          <Button asChild variant="outline">
            <Link to="/access?tab=sessions">{tc.backToAccess}</Link>
          </Button>
        }
      />
    )
  }

  if (resolution.kind === 'device_ok') {
    return (
      <StatusCardShell
        icon={<CheckCircle2 className="h-10 w-10 mx-auto text-[var(--app-success)]" />}
        title={tc.deviceDoneTitle}
        description={tc.deviceDoneDesc}
        actions={
          <Button asChild variant="outline">
            <Link to="/access?tab=sessions">{tc.backToAccess}</Link>
          </Button>
        }
      />
    )
  }

  return (
    <StatusCardShell
      icon={<XCircle className="h-10 w-10 mx-auto text-[var(--app-danger)]" />}
      title={tc.statusDeniedTitle}
      description={resolution.callbackUrl ? tc.oauthDeniedRedirectDesc : tc.statusDeniedDesc}
      actions={
        <>
          {resolution.callbackUrl && (
            <Button asChild>
              <a href={resolution.callbackUrl}>
                <ExternalLink className="h-4 w-4" />
                <span>{tc.oauthFallbackLink}</span>
              </a>
            </Button>
          )}
          <Button asChild variant="outline">
            <Link to="/access">{tc.backToAccess}</Link>
          </Button>
        </>
      }
    />
  )
}

export function CliAuthorizeTerminalStatusView({ req, tc }: { req: CLIAuthRequestView; tc: CliAuthMessages }) {
  const statusMap = {
    approved: {
      icon: CheckCircle2,
      tone: 'text-[var(--app-success)]',
      title: tc.statusApprovedTitle,
      desc: tc.statusApprovedDesc,
    },
    consumed: {
      icon: CheckCircle2,
      tone: 'text-[var(--app-info)]',
      title: tc.statusConsumedTitle,
      desc: tc.statusConsumedDesc,
    },
    denied: {
      icon: XCircle,
      tone: 'text-[var(--app-danger)]',
      title: tc.statusDeniedTitle,
      desc: tc.statusDeniedDesc,
    },
    expired: {
      icon: Clock,
      tone: 'text-[var(--app-warning)]',
      title: tc.statusExpiredTitle,
      desc: tc.statusExpiredDesc,
    },
  } as const
  const statusKey = req.status === 'pending' ? 'expired' : req.status
  const info = statusMap[statusKey]
  const StatusIcon = info.icon

  return (
    <StatusCardShell
      icon={<StatusIcon className={`h-10 w-10 mx-auto ${info.tone}`} />}
      title={info.title}
      description={info.desc}
      extra={
        <div className="inline-flex flex-wrap items-center justify-center gap-2 text-xs text-[var(--app-fg-muted)]">
          {req.mode !== 'oauth_redirect' && req.user_code && (
            <Badge variant="neutral" className="font-mono">
              {req.user_code}
            </Badge>
          )}
          <span>{req.client_name}</span>
        </div>
      }
      actions={
        <Button asChild variant="outline">
          <Link to="/access?tab=sessions">{tc.backToAccess}</Link>
        </Button>
      }
    />
  )
}
