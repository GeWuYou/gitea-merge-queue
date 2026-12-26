import { useEffect, useMemo, useState } from 'react'
import { useParams, useSearchParams } from 'react-router-dom'
import { useMutation, useQuery } from '@tanstack/react-query'
import { Clock, Globe, Laptop, Link2, Server, ShieldCheck, Terminal, XCircle } from 'lucide-react'
import { api, ApiError, type CLIAuthApproveResponse, type CLIAuthDenyResponse, type UserRole } from '@/api/client'
import { resolveApiErrorMessage } from '@/api/clientError'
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
  getAvailableCapsForRole,
  getRoleRank,
  isSafeLoopbackCallbackURL,
  isSafeOAuthCallbackURL,
  PRESET_DEFINITIONS,
  TTL_DAY_OPTIONS,
  type CliConsentPreset,
} from './cliAuthorizeHelpers'
import { ROLE_RANK, type CapabilityKey } from './rbacCatalog'
import {
  CliAuthorizeMissingView,
  CliAuthorizeNotFoundView,
  CliAuthorizeResolutionView,
  CliAuthorizeTerminalStatusView,
  type ConsentResolution,
} from './CliAuthorizeStatusViews'

interface CliAuthorizePageProps {
  onLoopbackRedirect?: (url: string) => void
}

export function CliAuthorizePage({ onLoopbackRedirect }: CliAuthorizePageProps) {
  const { locale, showToast } = useUIStore()
  const t = getMessages(locale)
  const tc = t.access.cliAuth
  const { requestId: paramReqId } = useParams<{ requestId?: string }>()
  const [searchParams] = useSearchParams()
  const reqId = (paramReqId ?? searchParams.get('req') ?? searchParams.get('request_id') ?? '').trim()

  const { authRequired, user: currentUser, can, isAdmin } = useAuthCapabilities()
  const maxRole: UserRole = !authRequired || isAdmin ? 'admin' : (currentUser?.role ?? 'viewer')
  const maxRank = getRoleRank(maxRole)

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
    if (maxRank >= ROLE_RANK.operator) opts.push({ value: 'operator', label: t.access.roleOperator })
    if (maxRank >= ROLE_RANK.admin) opts.push({ value: 'admin', label: t.access.roleAdmin })
    if (!(maxRole in ROLE_RANK)) opts.unshift({ value: maxRole, label: maxRole })
    return opts
  }, [maxRank, maxRole, t.access.roleAdmin, t.access.roleOperator, t.access.roleViewer])

  const effectiveRole: UserRole = role === maxRole || getRoleRank(role) <= maxRank ? role : maxRole

  const availableCapsForRole = useMemo(
    () => getAvailableCapsForRole(effectiveRole, authRequired, can),
    [authRequired, can, effectiveRole],
  )

  const effectiveScopes = useMemo(() => {
    const allowed = new Set(availableCapsForRole)
    return selectedScopes.filter((cap) => allowed.has(cap))
  }, [availableCapsForRole, selectedScopes])

  function applyPreset(next: Exclude<CliConsentPreset, 'custom'>) {
    const def = PRESET_DEFINITIONS[next]
    const clampedRole: UserRole = getRoleRank(def.role) <= maxRank ? def.role : maxRole
    const allowedSet = new Set(getAvailableCapsForRole(clampedRole, authRequired, can))
    const nextScopes = def.scopes.filter((cap) => allowedSet.has(cap))
    setPreset(getRoleRank(def.role) <= maxRank ? next : 'custom')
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
    const clampedRole: UserRole = getRoleRank(def.role) <= maxRank ? def.role : maxRole
    const allowedSet = new Set(getAvailableCapsForRole(clampedRole, authRequired, can))
    const nextScopes = def.scopes.filter((cap) => allowedSet.has(cap))
    setPreset(initialPreset)
    setRole(clampedRole)
    setSelectedScopes(nextScopes.length > 0 ? nextScopes : Array.from(allowedSet))
  }, [authRequired, can, initializedForReq, maxRank, maxRole, reqQuery.data])

  function handleRoleChange(nextRoleStr: string) {
    const nextRole = nextRoleStr as UserRole
    if (nextRole !== maxRole && getRoleRank(nextRole) > maxRank) return
    const allowedSet = new Set(getAvailableCapsForRole(nextRole, authRequired, can))
    const filtered = selectedScopes.filter((cap) => allowedSet.has(cap))
    setRole(nextRole)
    setPreset('custom')
    setSelectedScopes(filtered.length > 0 ? filtered : Array.from(allowedSet))
  }

  function toggleCapability(cap: CapabilityKey) {
    setPreset('custom')
    setSelectedScopes((prev) => (prev.includes(cap) ? prev.filter((c) => c !== cap) : [...prev, cap]))
  }

  function redirectToCallback(url: string) {
    if (onLoopbackRedirect) onLoopbackRedirect(url)
    else window.location.assign(url)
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
          redirectToCallback(res.callback_url)
        } else {
          setResolution({ kind: 'loopback_unsafe', rawUrl: res.callback_url ?? '' })
        }
        return
      }
      if (res.mode === 'loopback') {
        if (isSafeLoopbackCallbackURL(res.callback_url) && res.callback_url) {
          setResolution({ kind: 'loopback_ok', callbackUrl: res.callback_url })
          redirectToCallback(res.callback_url)
        } else {
          setResolution({ kind: 'loopback_unsafe', rawUrl: res.callback_url ?? '' })
        }
        return
      }
      setResolution({ kind: 'device_ok' })
    },
    onError: (err: Error) => {
      const msg = resolveApiErrorMessage(err, t.apiErrors)
      setActionError(msg)
      showToast('error', msg)
    },
  })

  const denyMut = useMutation({
    mutationFn: () => api.denyCLIAuthRequest(reqId),
    onSuccess: (res: CLIAuthDenyResponse) => {
      setActionError('')
      showToast('success', tc.deniedToast)
      if (res.callback_url && isSafeOAuthCallbackURL(res.callback_url)) {
        setResolution({ kind: 'denied', callbackUrl: res.callback_url })
        redirectToCallback(res.callback_url)
        return
      }
      setResolution({ kind: 'denied' })
    },
    onError: (err: Error) => {
      const msg = resolveApiErrorMessage(err, t.apiErrors)
      setActionError(msg)
      showToast('error', msg)
    },
  })

  if (!reqId) return <CliAuthorizeMissingView tc={tc} />
  if (reqQuery.isLoading) {
    return <div className="max-w-xl mx-auto py-12 text-center text-sm text-[var(--app-fg-muted)]">{tc.loading}</div>
  }
  if (reqQuery.isError || !reqQuery.data) {
    const errMsg =
      reqQuery.error instanceof ApiError && reqQuery.error.status !== 404 ? reqQuery.error.message : tc.notFoundDesc
    return <CliAuthorizeNotFoundView tc={tc} errorMessage={errMsg} />
  }

  const req = reqQuery.data
  if (resolution.kind !== 'idle') return <CliAuthorizeResolutionView resolution={resolution} tc={tc} />
  if (req.status !== 'pending') return <CliAuthorizeTerminalStatusView req={req} tc={tc} />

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

          <div className="space-y-2">
            <Label>{tc.presetLabel}</Label>
            <div className="flex flex-wrap gap-2">
              <Button
                type="button"
                size="sm"
                aria-pressed={preset === 'analyst'}
                variant={preset === 'analyst' ? 'default' : 'outline'}
                onClick={() => applyPreset('analyst')}
              >
                {tc.presetAnalyst}
              </Button>
              {maxRank >= ROLE_RANK.operator && (
                <Button
                  type="button"
                  size="sm"
                  aria-pressed={preset === 'operator'}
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
                  aria-pressed={preset === 'tuner'}
                  variant={preset === 'tuner' ? 'default' : 'outline'}
                  onClick={() => applyPreset('tuner')}
                >
                  {tc.presetTuner}
                </Button>
              )}
              <Button
                type="button"
                size="sm"
                aria-pressed={preset === 'custom'}
                variant={preset === 'custom' ? 'default' : 'outline'}
                onClick={() => setPreset('custom')}
              >
                {tc.presetCustom}
              </Button>
            </div>
          </div>

          <div className="grid grid-cols-1 sm:grid-cols-2 gap-4">
            <div className="space-y-1.5">
              <Label>{tc.roleCapLabel}</Label>
              <AppSelect
                layout="field"
                value={effectiveRole}
                ariaLabel={tc.roleCapLabel}
                onValueChange={handleRoleChange}
                options={allowedRoleOptions}
              />
            </div>
            <div className="space-y-1.5">
              <Label>{tc.ttlLabel}</Label>
              <AppSelect
                layout="field"
                value={String(ttlDays)}
                ariaLabel={tc.ttlLabel}
                onValueChange={(v) => setTtlDays(Number(v) || 30)}
                options={ttlOptions}
              />
            </div>
          </div>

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
