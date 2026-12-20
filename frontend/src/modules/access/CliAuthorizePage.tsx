import { useEffect, useMemo, useState } from 'react'
import { Link, useParams, useSearchParams } from 'react-router-dom'
import { useMutation, useQuery } from '@tanstack/react-query'
import {
  AlertTriangle,
  CheckCircle2,
  Clock,
  ExternalLink,
  Globe,
  Laptop,
  Link2,
  Server,
  ShieldAlert,
  ShieldCheck,
  Terminal,
  XCircle,
} from 'lucide-react'
import {
  api,
  ApiError,
  type CLIAuthApproveResponse,
  type CLIAuthDenyResponse,
  type UserRole,
} from '@/api/client'
import { BrandMark } from '@/components/branding/BrandMark'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { AppCheckbox } from '@/components/ui/checkbox'
import { Card, CardContent } from '@/components/ui/card'
import { AppSelect, Label } from '@/components/ui/controls'
import { useAuthCapabilities } from '@/lib/useAuthCapabilities'
import { formatDateTime } from '@/lib/utils'
import { getMessages } from '@/locales'
import { useUIStore } from '@/stores/uiStore'
import {
  isSafeLoopbackCallbackURL,
  isSafeOAuthCallbackURL,
  PRESET_DEFINITIONS,
  ROLE_CAPABILITIES,
  ROLE_RANK,
  TTL_DAY_OPTIONS,
  type CapabilityKey,
  type CliConsentPreset,
} from './cliAuthorizeHelpers'

interface CliAuthorizePageProps {
  onLoopbackRedirect?: (url: string) => void
}

type ConsentResolution =
  | { kind: 'idle' }
  | { kind: 'loopback_ok'; callbackUrl: string }
  | { kind: 'oauth_ok'; callbackUrl: string }
  | { kind: 'loopback_unsafe'; rawUrl: string }
  | { kind: 'device_ok' }
  | { kind: 'denied'; callbackUrl?: string }

export function CliAuthorizePage({ onLoopbackRedirect }: CliAuthorizePageProps) {
  const { locale, showToast } = useUIStore()
  const t = getMessages(locale)
  const tc = t.access.cliAuth
  const { requestId: paramReqId } = useParams<{ requestId?: string }>()
  const [searchParams] = useSearchParams()
  const reqId = (paramReqId ?? searchParams.get('req') ?? searchParams.get('request_id') ?? '').trim()

  const { authRequired, user: currentUser, can, isAdmin } = useAuthCapabilities()
  const maxRole: UserRole = !authRequired || isAdmin ? 'admin' : currentUser?.role ?? 'viewer'
  const maxRank = ROLE_RANK[maxRole]

  const [preset, setPreset] = useState<CliConsentPreset>('analyst')
  const [role, setRole] = useState<UserRole>('viewer')
  const [selectedScopes, setSelectedScopes] = useState<CapabilityKey[]>(PRESET_DEFINITIONS.analyst.scopes)
  const [ttlDays, setTtlDays] = useState<number>(30)
  const [initializedForReq, setInitializedForReq] = useState<string>('')
  const [resolution, setResolution] = useState<ConsentResolution>({ kind: 'idle' })
  const [actionError, setActionError] = useState<string>('')

  const reqQuery = useQuery({
    queryKey: ['cli-auth-request', reqId],
    queryFn: () => api.getCLIAuthRequest(reqId),
    enabled: Boolean(reqId),
    retry: false,
  })

  const allowedRoleOptions = useMemo(() => {
    const opts: { value: UserRole; label: string }[] = [{ value: 'viewer', label: t.access.roleViewer }]
    if (maxRank >= ROLE_RANK.operator) {
      opts.push({ value: 'operator', label: t.access.roleOperator })
    }
    if (maxRank >= ROLE_RANK.admin) {
      opts.push({ value: 'admin', label: t.access.roleAdmin })
    }
    return opts
  }, [maxRank, t.access.roleAdmin, t.access.roleOperator, t.access.roleViewer])

  const effectiveRole: UserRole = ROLE_RANK[role] <= maxRank ? role : maxRole

  const availableCapsForRole = useMemo(() => {
    return ROLE_CAPABILITIES[effectiveRole].filter((cap) => !authRequired || can(cap))
  }, [authRequired, can, effectiveRole])

  const effectiveScopes = useMemo(() => {
    const allowed = new Set(availableCapsForRole)
    return selectedScopes.filter((cap) => allowed.has(cap))
  }, [availableCapsForRole, selectedScopes])

  function applyPreset(next: Exclude<CliConsentPreset, 'custom'>) {
    const def = PRESET_DEFINITIONS[next]
    const clampedRole: UserRole = ROLE_RANK[def.role] <= maxRank ? def.role : maxRole
    const allowedSet = new Set(ROLE_CAPABILITIES[clampedRole].filter((cap) => !authRequired || can(cap)))
    const nextScopes = def.scopes.filter((cap) => allowedSet.has(cap))
    setPreset(ROLE_RANK[def.role] <= maxRank ? next : 'custom')
    setRole(clampedRole)
    setSelectedScopes(nextScopes.length > 0 ? nextScopes : Array.from(allowedSet))
  }

  useEffect(() => {
    const data = reqQuery.data
    if (!data || initializedForReq === data.request_id) return
    setInitializedForReq(data.request_id)
    const requested = (data.requested_preset ?? '').toLowerCase()
    let initialPreset: Exclude<CliConsentPreset, 'custom'> = 'analyst'
    if (requested === 'tuner' && maxRank >= ROLE_RANK.admin) {
      initialPreset = 'tuner'
    } else if (requested === 'operator' && maxRank >= ROLE_RANK.operator) {
      initialPreset = 'operator'
    }
    const def = PRESET_DEFINITIONS[initialPreset]
    const clampedRole: UserRole = ROLE_RANK[def.role] <= maxRank ? def.role : maxRole
    const allowedSet = new Set(ROLE_CAPABILITIES[clampedRole].filter((cap) => !authRequired || can(cap)))
    const nextScopes = def.scopes.filter((cap) => allowedSet.has(cap))
    setPreset(initialPreset)
    setRole(clampedRole)
    setSelectedScopes(nextScopes.length > 0 ? nextScopes : Array.from(allowedSet))
  }, [authRequired, can, initializedForReq, maxRank, maxRole, reqQuery.data])

  function handleRoleChange(nextRoleStr: string) {
    const nextRole = nextRoleStr as UserRole
    if (ROLE_RANK[nextRole] > maxRank) return
    const allowedSet = new Set(ROLE_CAPABILITIES[nextRole].filter((cap) => !authRequired || can(cap)))
    const filtered = selectedScopes.filter((cap) => allowedSet.has(cap))
    setRole(nextRole)
    setPreset('custom')
    setSelectedScopes(filtered.length > 0 ? filtered : Array.from(allowedSet))
  }

  function toggleCapability(cap: CapabilityKey) {
    setPreset('custom')
    setSelectedScopes((prev) => (prev.includes(cap) ? prev.filter((c) => c !== cap) : [...prev, cap]))
  }

  const approveMut = useMutation({
    mutationFn: () =>
      api.approveCLIAuthRequest(reqId, {
        role: effectiveRole,
        scopes: effectiveScopes,
        expires_in_days: ttlDays,
      }),
    onSuccess: (res: CLIAuthApproveResponse) => {
      setActionError('')
      showToast('success', tc.approvedToast)
      if (res.mode === 'oauth_redirect') {
        if (isSafeOAuthCallbackURL(res.callback_url) && res.callback_url) {
          setResolution({ kind: 'oauth_ok', callbackUrl: res.callback_url })
          if (onLoopbackRedirect) {
            onLoopbackRedirect(res.callback_url)
          } else {
            window.location.assign(res.callback_url)
          }
        } else {
          setResolution({ kind: 'loopback_unsafe', rawUrl: res.callback_url ?? '' })
        }
        return
      }
      if (res.mode === 'loopback') {
        if (isSafeLoopbackCallbackURL(res.callback_url) && res.callback_url) {
          setResolution({ kind: 'loopback_ok', callbackUrl: res.callback_url })
          if (onLoopbackRedirect) {
            onLoopbackRedirect(res.callback_url)
          } else {
            window.location.assign(res.callback_url)
          }
        } else {
          setResolution({ kind: 'loopback_unsafe', rawUrl: res.callback_url ?? '' })
        }
        return
      }
      setResolution({ kind: 'device_ok' })
    },
    onError: (err: Error) => {
      setActionError(err.message)
      showToast('error', err.message)
    },
  })

  const denyMut = useMutation({
    mutationFn: () => api.denyCLIAuthRequest(reqId),
    onSuccess: (res: CLIAuthDenyResponse) => {
      setActionError('')
      showToast('success', tc.deniedToast)
      if (res.callback_url && isSafeOAuthCallbackURL(res.callback_url)) {
        setResolution({ kind: 'denied', callbackUrl: res.callback_url })
        if (onLoopbackRedirect) {
          onLoopbackRedirect(res.callback_url)
        } else {
          window.location.assign(res.callback_url)
        }
        return
      }
      setResolution({ kind: 'denied' })
    },
    onError: (err: Error) => {
      setActionError(err.message)
      showToast('error', err.message)
    },
  })

  if (!reqId) {
    return (
      <div className="max-w-xl mx-auto py-8">
        <Card>
          <CardContent className="p-6 text-center space-y-4">
            <AlertTriangle className="h-10 w-10 mx-auto text-[var(--app-warning)]" />
            <div className="space-y-1">
              <h1 className="text-lg font-semibold text-[var(--app-fg)]">{tc.missingTitle}</h1>
              <p className="text-sm text-[var(--app-fg-muted)]">{tc.missingDesc}</p>
            </div>
            <Button asChild variant="outline">
              <Link to="/access">{tc.backToAccess}</Link>
            </Button>
          </CardContent>
        </Card>
      </div>
    )
  }

  if (reqQuery.isLoading) {
    return (
      <div className="max-w-xl mx-auto py-12 text-center text-sm text-[var(--app-fg-muted)]">{tc.loading}</div>
    )
  }

  if (reqQuery.isError || !reqQuery.data) {
    const errMsg =
      reqQuery.error instanceof ApiError && reqQuery.error.status !== 404 ? reqQuery.error.message : tc.notFoundDesc
    return (
      <div className="max-w-xl mx-auto py-8">
        <Card>
          <CardContent className="p-6 text-center space-y-4">
            <ShieldAlert className="h-10 w-10 mx-auto text-[var(--app-danger)]" />
            <div className="space-y-1">
              <h1 className="text-lg font-semibold text-[var(--app-fg)]">{tc.notFoundTitle}</h1>
              <p className="text-sm text-[var(--app-fg-muted)]">{errMsg}</p>
            </div>
            <Button asChild variant="outline">
              <Link to="/access">{tc.backToAccess}</Link>
            </Button>
          </CardContent>
        </Card>
      </div>
    )
  }

  const req = reqQuery.data

  if (resolution.kind === 'oauth_ok' || resolution.kind === 'loopback_ok') {
    const isOAuth = resolution.kind === 'oauth_ok'
    return (
      <div className="max-w-xl mx-auto py-8">
        <Card>
          <CardContent className="p-6 text-center space-y-4">
            <CheckCircle2 className="h-10 w-10 mx-auto text-[var(--app-success)]" />
            <div className="space-y-1.5">
              <h1 className="text-lg font-semibold text-[var(--app-fg)]">
                {isOAuth ? tc.oauthDoneTitle : tc.loopbackDoneTitle}
              </h1>
              <p className="text-sm text-[var(--app-fg-muted)] leading-relaxed">
                {isOAuth ? tc.oauthDoneDesc : tc.loopbackDoneDesc}
              </p>
            </div>
            <div className="flex flex-wrap items-center justify-center gap-2 pt-2">
              <Button asChild>
                <a href={resolution.callbackUrl}>
                  <ExternalLink className="h-4 w-4" />
                  <span>{isOAuth ? tc.oauthFallbackLink : tc.loopbackFallbackLink}</span>
                </a>
              </Button>
              <Button asChild variant="outline">
                <Link to="/access?tab=sessions">{tc.backToAccess}</Link>
              </Button>
            </div>
          </CardContent>
        </Card>
      </div>
    )
  }

  if (resolution.kind === 'loopback_unsafe') {
    return (
      <div className="max-w-xl mx-auto py-8">
        <Card>
          <CardContent className="p-6 text-center space-y-4" role="alert">
            <ShieldAlert className="h-10 w-10 mx-auto text-[var(--app-danger)]" />
            <div className="space-y-1.5">
              <h1 className="text-lg font-semibold text-[var(--app-danger)]">{tc.loopbackUnsafeTitle}</h1>
              <p className="text-sm text-[var(--app-fg-muted)] leading-relaxed">{tc.loopbackUnsafeDesc}</p>
            </div>
            <Button asChild variant="outline">
              <Link to="/access?tab=sessions">{tc.backToAccess}</Link>
            </Button>
          </CardContent>
        </Card>
      </div>
    )
  }

  if (resolution.kind === 'device_ok') {
    return (
      <div className="max-w-xl mx-auto py-8">
        <Card>
          <CardContent className="p-6 text-center space-y-4">
            <CheckCircle2 className="h-10 w-10 mx-auto text-[var(--app-success)]" />
            <div className="space-y-1.5">
              <h1 className="text-lg font-semibold text-[var(--app-fg)]">{tc.deviceDoneTitle}</h1>
              <p className="text-sm text-[var(--app-fg-muted)] leading-relaxed">{tc.deviceDoneDesc}</p>
            </div>
            <Button asChild variant="outline">
              <Link to="/access?tab=sessions">{tc.backToAccess}</Link>
            </Button>
          </CardContent>
        </Card>
      </div>
    )
  }

  if (resolution.kind === 'denied') {
    return (
      <div className="max-w-xl mx-auto py-8">
        <Card>
          <CardContent className="p-6 text-center space-y-4">
            <XCircle className="h-10 w-10 mx-auto text-[var(--app-danger)]" />
            <div className="space-y-1.5">
              <h1 className="text-lg font-semibold text-[var(--app-fg)]">{tc.statusDeniedTitle}</h1>
              <p className="text-sm text-[var(--app-fg-muted)] leading-relaxed">
                {resolution.callbackUrl ? tc.oauthDeniedRedirectDesc : tc.statusDeniedDesc}
              </p>
            </div>
            <div className="flex flex-wrap items-center justify-center gap-2 pt-2">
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
            </div>
          </CardContent>
        </Card>
      </div>
    )
  }

  if (req.status !== 'pending') {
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
    const info = statusMap[req.status]
    const StatusIcon = info.icon
    return (
      <div className="max-w-xl mx-auto py-8">
        <Card>
          <CardContent className="p-6 text-center space-y-4">
            <StatusIcon className={`h-10 w-10 mx-auto ${info.tone}`} />
            <div className="space-y-1.5">
              <h1 className="text-lg font-semibold text-[var(--app-fg)]">{info.title}</h1>
              <p className="text-sm text-[var(--app-fg-muted)] leading-relaxed">{info.desc}</p>
            </div>
            <div className="inline-flex flex-wrap items-center justify-center gap-2 text-xs text-[var(--app-fg-muted)]">
              {req.mode !== 'oauth_redirect' && req.user_code && (
                <Badge variant="neutral" className="font-mono">
                  {req.user_code}
                </Badge>
              )}
              <span>{req.client_name}</span>
            </div>
            <div>
              <Button asChild variant="outline">
                <Link to="/access?tab=sessions">{tc.backToAccess}</Link>
              </Button>
            </div>
          </CardContent>
        </Card>
      </div>
    )
  }

  const isOAuthRedirect = req.mode === 'oauth_redirect'

  const ttlOptions = TTL_DAY_OPTIONS.map((days) => ({
    value: String(days),
    label: days === 1 ? tc.ttlDaySingular : tc.ttlDaysOption.replace('{days}', String(days)),
  }))

  return (
    <div className="max-w-2xl mx-auto min-w-0 py-2 sm:py-4 space-y-5">
      <Card className="overflow-hidden">
        <div
          className="px-5 sm:px-6 py-5 border-b border-[var(--app-border)]"
          style={{ backgroundImage: 'var(--app-hero-wash)' }}
        >
          <div className="flex flex-wrap items-center justify-between gap-3">
            <div className="flex items-center gap-3 min-w-0">
              <BrandMark className="h-10 w-10 shrink-0 rounded-xl shadow-xs" />
              <div className="min-w-0">
                <h1 className="text-lg font-semibold tracking-tight text-[var(--app-fg)]">{tc.title}</h1>
                <p className="text-xs text-[var(--app-fg-muted)] mt-0.5 leading-relaxed">
                  {isOAuthRedirect ? tc.oauthSubtitle : tc.subtitle}
                </p>
              </div>
            </div>
            {currentUser && (
              <Badge variant="primary" className="font-mono">
                {tc.signedInAs}: {currentUser.username}
              </Badge>
            )}
          </div>
        </div>

        <CardContent className="p-5 sm:p-6 space-y-6">
          {/* Prominent monospace verification code confirmation (CLI loopback/device only) */}
          {!isOAuthRedirect && (
            <div className="rounded-xl border border-[var(--app-primary-border)] bg-[var(--app-primary-soft)] px-4 py-4 text-center space-y-1.5">
              <div className="text-xs font-medium text-[var(--app-primary-text)]">{tc.userCodeLabel}</div>
              <div
                data-testid="cli-auth-user-code"
                className="font-mono text-2xl sm:text-3xl font-bold tracking-[0.2em] text-[var(--app-fg)] select-all"
              >
                {req.user_code}
              </div>
              <p className="text-xs text-[var(--app-fg-muted)]">{tc.userCodeHint}</p>
            </div>
          )}

          {/* Device / Request metadata */}
          <div className="grid grid-cols-1 sm:grid-cols-2 gap-3 rounded-xl border border-[var(--app-border)] bg-[var(--app-surface-muted)]/40 p-4 text-xs">
            <div className="space-y-0.5 min-w-0">
              <div className="text-[var(--app-fg-muted)] flex items-center gap-1.5">
                <Terminal className="h-3.5 w-3.5 shrink-0" />
                <span>{tc.clientNameLabel}</span>
              </div>
              <div className="font-semibold text-[var(--app-fg)] break-all">{req.client_name}</div>
            </div>
            <div className="space-y-0.5 min-w-0">
              <div className="text-[var(--app-fg-muted)] flex items-center gap-1.5">
                <Globe className="h-3.5 w-3.5 shrink-0" />
                <span>{tc.requestedIpLabel}</span>
              </div>
              <div className="font-mono font-medium text-[var(--app-fg)]">{req.requested_ip || t.access.localIp}</div>
            </div>
            <div className="space-y-0.5 min-w-0">
              <div className="text-[var(--app-fg-muted)] flex items-center gap-1.5">
                <Laptop className="h-3.5 w-3.5 shrink-0" />
                <span>{tc.modeLabel}</span>
              </div>
              <div>
                {req.mode === 'oauth_redirect' ? (
                  <Badge variant="primary">{tc.modeOAuthRedirect}</Badge>
                ) : (
                  <Badge variant="info">{req.mode === 'loopback' ? tc.modeLoopback : tc.modeDevice}</Badge>
                )}
              </div>
            </div>
            <div className="space-y-0.5 min-w-0">
              <div className="text-[var(--app-fg-muted)] flex items-center gap-1.5">
                <Clock className="h-3.5 w-3.5 shrink-0" />
                <span>{tc.expiresAtLabel}</span>
              </div>
              <div className="font-mono text-[var(--app-fg)] tabular-nums">
                {formatDateTime(req.expires_at, locale)}
              </div>
            </div>
            {isOAuthRedirect && req.oauth_resource && (
              <div className="space-y-0.5 min-w-0 sm:col-span-2">
                <div className="text-[var(--app-fg-muted)] flex items-center gap-1.5">
                  <Server className="h-3.5 w-3.5 shrink-0" />
                  <span>{tc.oauthResourceLabel}</span>
                </div>
                <div className="font-mono text-[var(--app-fg)] break-all">{req.oauth_resource}</div>
              </div>
            )}
            {isOAuthRedirect && req.redirect_uri && (
              <div className="space-y-0.5 min-w-0 sm:col-span-2">
                <div className="text-[var(--app-fg-muted)] flex items-center gap-1.5">
                  <Link2 className="h-3.5 w-3.5 shrink-0" />
                  <span>{tc.oauthRedirectLabel}</span>
                </div>
                <div className="font-mono text-[var(--app-fg)] break-all">{req.redirect_uri}</div>
              </div>
            )}
          </div>

          {/* Scope Presets */}
          <div className="space-y-2">
            <Label>{tc.presetLabel}</Label>
            <div className="flex flex-wrap gap-2">
              <Button
                type="button"
                size="sm"
                variant={preset === 'analyst' ? 'default' : 'outline'}
                onClick={() => applyPreset('analyst')}
              >
                {tc.presetAnalyst}
              </Button>
              {maxRank >= ROLE_RANK.operator && (
                <Button
                  type="button"
                  size="sm"
                  variant={preset === 'operator' ? 'default' : 'outline'}
                  onClick={() => applyPreset('operator')}
                >
                  {tc.presetOperator}
                </Button>
              )}
              {maxRank >= ROLE_RANK.admin && (
                <Button
                  type="button"
                  size="sm"
                  variant={preset === 'tuner' ? 'default' : 'outline'}
                  onClick={() => applyPreset('tuner')}
                >
                  {tc.presetTuner}
                </Button>
              )}
              <Button
                type="button"
                size="sm"
                variant={preset === 'custom' ? 'default' : 'outline'}
                onClick={() => setPreset('custom')}
              >
                {tc.presetCustom}
              </Button>
            </div>
          </div>

          {/* Role Cap + TTL Selectors */}
          <div className="grid grid-cols-1 sm:grid-cols-2 gap-4">
            <div className="space-y-1.5">
              <Label>{tc.roleCapLabel}</Label>
              <AppSelect
                value={effectiveRole}
                ariaLabel={tc.roleCapLabel}
                onValueChange={handleRoleChange}
                options={allowedRoleOptions}
              />
            </div>
            <div className="space-y-1.5">
              <Label>{tc.ttlLabel}</Label>
              <AppSelect
                value={String(ttlDays)}
                ariaLabel={tc.ttlLabel}
                onValueChange={(v) => setTtlDays(Number(v) || 30)}
                options={ttlOptions}
              />
            </div>
          </div>

          {/* Capability Scopes Checkboxes */}
          <div className="space-y-2">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <Label>{tc.capabilitiesLabel}</Label>
              <span className="text-[11px] text-[var(--app-fg-muted)]">{tc.capabilitiesHint}</span>
            </div>
            <div className="grid grid-cols-1 sm:grid-cols-2 gap-2">
              {availableCapsForRole.map((cap) => {
                const checked = effectiveScopes.includes(cap)
                return (
                  <label
                    key={cap}
                    className="flex items-start gap-2.5 rounded-lg border border-[var(--app-border)] bg-[var(--app-surface-muted)]/30 px-3 py-2 cursor-pointer hover:bg-[var(--app-surface-muted)]/60 transition-colors"
                  >
                    <AppCheckbox
                      className="mt-0.5"
                      checked={checked}
                      onCheckedChange={() => toggleCapability(cap)}
                      ariaLabel={cap}
                    />
                    <span className="min-w-0 space-y-0.5">
                      <span className="block font-mono text-xs font-medium text-[var(--app-fg)]">{cap}</span>
                      <span className="block text-[11px] text-[var(--app-fg-muted)] leading-snug">
                        {tc.capDescriptions[cap]}
                      </span>
                    </span>
                  </label>
                )
              })}
            </div>
            {effectiveScopes.length === 0 && (
              <p className="text-xs text-[var(--app-danger)]" role="alert">
                {tc.selectAtLeastOneCap}
              </p>
            )}
          </div>

          {actionError && (
            <div
              role="alert"
              className="rounded-lg border border-[var(--app-danger-border)] bg-[var(--app-danger-soft)] px-3 py-2 text-xs text-[var(--app-danger)]"
            >
              {actionError}
            </div>
          )}

          {/* Action Buttons */}
          <div className="flex flex-col-reverse sm:flex-row sm:justify-end gap-2.5 pt-2 border-t border-[var(--app-border)]">
            <Button
              type="button"
              variant="danger"
              className="w-full sm:w-auto"
              onClick={() => denyMut.mutate()}
              disabled={approveMut.isPending || denyMut.isPending}
            >
              <XCircle className="h-4 w-4" />
              <span>{denyMut.isPending ? tc.denyingBtn : tc.denyBtn}</span>
            </Button>
            <Button
              type="button"
              className="w-full sm:w-auto"
              onClick={() => approveMut.mutate()}
              disabled={approveMut.isPending || denyMut.isPending || effectiveScopes.length === 0}
            >
              <ShieldCheck className="h-4 w-4" />
              <span>{approveMut.isPending ? tc.approvingBtn : tc.approveBtn}</span>
            </Button>
          </div>
        </CardContent>
      </Card>
    </div>
  )
}
