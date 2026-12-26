import type { ReactNode } from 'react'
import { RefreshCw, Trash2 } from 'lucide-react'
import type { APITokenView, UserRole } from '@/api/client'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { cn, formatDateOnly, formatRelativeTime } from '@/lib/utils'
import { getMessages, type Locale } from '@/locales'
import { getTokenStatus, type TokenHealthStatus } from './rbacCatalog'

interface ServiceTokenMobileCardProps {
  token: APITokenView
  locale: Locale
  statusDotClass: (status: TokenHealthStatus) => string
  renderStatusBadge: (status: TokenHealthStatus) => ReactNode
  roleBadgeVariant: (role: UserRole) => 'primary' | 'info' | 'neutral'
  roleLabel: (role: UserRole) => string
  renderScopePopover: (tok: APITokenView) => ReactNode
  expiryTextClass: (status: TokenHealthStatus) => string
  canRotate: boolean
  isRotating: boolean
  isRevoking: boolean
  onRotate: (tok: APITokenView) => void
  onRevoke: (tok: APITokenView) => void
}

export function ServiceTokenMobileCard({
  token: tok,
  locale,
  statusDotClass,
  renderStatusBadge,
  roleBadgeVariant,
  roleLabel,
  renderScopePopover,
  expiryTextClass,
  canRotate,
  isRotating,
  isRevoking,
  onRotate,
  onRevoke,
}: ServiceTokenMobileCardProps) {
  const t = getMessages(locale)
  const status = getTokenStatus(tok)
  const revoked = status === 'revoked'

  return (
    <article className="rounded-xl border border-[var(--app-border)] bg-[var(--app-surface-muted)]/35 p-3.5 space-y-3 min-w-0">
      <div className="space-y-1.5 min-w-0">
        <div className="flex flex-wrap items-center gap-2">
          <span
            className={cn('inline-block h-2 w-2 rounded-full shrink-0', statusDotClass(status))}
            aria-hidden="true"
          />
          <span
            className={cn(
              'text-sm font-semibold break-words',
              revoked ? 'line-through text-[var(--app-fg-muted)]' : 'text-[var(--app-fg)]',
            )}
          >
            {tok.name}
          </span>
          {renderStatusBadge(status)}
        </div>
        <div className="flex flex-wrap items-center gap-1.5">
          <Badge variant="neutral" className="font-mono text-[11px]">
            {tok.token_prefix}…
          </Badge>
          <Badge variant={roleBadgeVariant(tok.role)}>{roleLabel(tok.role)}</Badge>
          {renderScopePopover(tok)}
          {(tok.allowed_repos ?? []).map((pat) => (
            <Badge key={pat} variant="info" className="font-mono text-[10px]">
              {pat}
            </Badge>
          ))}
        </div>
      </div>

      <div className="flex flex-wrap items-center justify-between gap-x-3 gap-y-1 text-xs text-[var(--app-fg-muted)]">
        <div className="flex flex-wrap items-center gap-1.5 min-w-0">
          <span className="font-mono text-[var(--app-fg)]">{tok.username}</span>
          <span>·</span>
          <span className="tabular-nums">
            {tok.last_used_at ? formatRelativeTime(tok.last_used_at, locale) : t.access.tokenNeverUsed}
          </span>
        </div>
        <span className={cn('tabular-nums', expiryTextClass(status))}>
          {tok.expires_at ? formatDateOnly(tok.expires_at, locale) : t.access.tokenExpiresNever}
        </span>
      </div>

      {!revoked && (
        <div className="flex flex-wrap items-center gap-2">
          {canRotate && (
            <Button
              type="button"
              size="sm"
              variant="outline"
              className="flex-1"
              onClick={() => onRotate(tok)}
              disabled={isRotating || isRevoking}
            >
              <RefreshCw className="h-3.5 w-3.5" />
              <span>{t.access.tokenRotate}</span>
            </Button>
          )}
          <Button
            type="button"
            size="sm"
            variant="danger"
            className="flex-1"
            onClick={() => onRevoke(tok)}
            disabled={isRevoking || isRotating}
          >
            <Trash2 className="h-3.5 w-3.5" />
            <span>{t.access.tokenRevoke}</span>
          </Button>
        </div>
      )}
    </article>
  )
}
