import { useState } from 'react'
import { useSearchParams } from 'react-router-dom'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import {
  Bot,
  Check,
  Copy,
  Eye,
  EyeOff,
  Fingerprint,
  Globe,
  KeyRound,
  Laptop,
  Pencil,
  Plus,
  Shield,
  Terminal,
  Trash2,
  Users,
  X,
} from 'lucide-react'
import { api, type UserRole } from '@/api/client'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { DomainCard } from '@/components/ui/card'
import {
  AppSelect,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  EmptyState,
  Input,
  Label,
  PageHeader,
  Switch,
  Tabs,
  TabsContent,
  TabsList,
  TabsTrigger,
} from '@/components/ui/controls'
import { useAuthCapabilities } from '@/lib/useAuthCapabilities'
import { formatDateOnly, formatRelativeTime } from '@/lib/utils'
import { createPasskeyCredential, formatWebAuthnError, isPasskeySupported, suggestPasskeyName } from '@/lib/webauthn'
import { getMessages } from '@/locales'
import { useUIStore } from '@/stores/uiStore'

type AccessTab = 'users' | 'sessions' | 'passkeys' | 'tokens'
type ScopePreset = 'all' | 'metrics' | 'readonly' | 'ai_operator' | 'ai_tuner'

const SCOPE_PRESET_MAP: Record<ScopePreset, string[]> = {
  all: [],
  metrics: ['metrics.read'],
  readonly: ['dashboard.read', 'queues.read', 'repos.read', 'policies.read', 'events.read'],
  ai_operator: [
    'dashboard.read',
    'queues.read',
    'queues.operate',
    'repos.read',
    'repos.write',
    'policies.read',
    'events.read',
  ],
  ai_tuner: [
    'dashboard.read',
    'queues.read',
    'queues.operate',
    'repos.read',
    'repos.write',
    'policies.read',
    'policies.write',
    'events.read',
  ],
}

export function AccessControlPage() {
  const { locale, showToast } = useUIStore()
  const t = getMessages(locale)
  const qc = useQueryClient()
  const { isAdmin, user: currentUser } = useAuthCapabilities()
  const [searchParams, setSearchParams] = useSearchParams()

  const defaultTab: AccessTab = isAdmin ? 'users' : 'sessions'
  const rawTab = searchParams.get('tab')
  const activeTab: AccessTab =
    rawTab === 'sessions' || rawTab === 'passkeys' || rawTab === 'tokens'
      ? rawTab
      : rawTab === 'users' && isAdmin
        ? 'users'
        : defaultTab

  function handleTabChange(nextTab: string) {
    setSearchParams(
      (prev) => {
        const next = new URLSearchParams(prev)
        if (nextTab === defaultTab) next.delete('tab')
        else next.set('tab', nextTab)
        return next
      },
      { replace: true },
    )
  }

  const { data: usersData } = useQuery({
    queryKey: ['access-users'],
    queryFn: api.listUsers,
    enabled: isAdmin,
  })
  const { data: sessionsData } = useQuery({
    queryKey: ['access-sessions'],
    queryFn: api.listAuthSessions,
  })
  const { data: tokensData } = useQuery({
    queryKey: ['access-tokens'],
    queryFn: api.listAPITokens,
  })
  const { data: passkeysData } = useQuery({
    queryKey: ['access-passkeys'],
    queryFn: api.listPasskeys,
  })

  const [passkeyName, setPasskeyName] = useState(() => suggestPasskeyName())
  const [editingPasskeyId, setEditingPasskeyId] = useState<number | null>(null)
  const [editingPasskeyName, setEditingPasskeyName] = useState('')
  const [tokenName, setTokenName] = useState('')
  const [tokenRole, setTokenRole] = useState<UserRole>('viewer')
  const [scopePreset, setScopePreset] = useState<ScopePreset>('all')
  const [expiresDays, setExpiresDays] = useState(90)
  const [createdPlain, setCreatedPlain] = useState<string | null>(null)
  const [createdTab, setCreatedTab] = useState<'raw' | 'cli' | 'mcp'>('raw')
  const [copiedKey, setCopiedKey] = useState<string | null>(null)
  const [hideRevokedTokens, setHideRevokedTokens] = useState(true)

  const updateUserMut = useMutation({
    mutationFn: ({ id, role, disabled }: { id: number; role: UserRole; disabled: boolean }) =>
      api.updateUser(id, { role, disabled }),
    onSuccess: () => {
      showToast('success', t.access.userUpdated)
      void qc.invalidateQueries({ queryKey: ['access-users'] })
      void qc.invalidateQueries({ queryKey: ['auth'] })
    },
    onError: (e: Error) => showToast('error', e.message),
  })

  const revokeSessionMut = useMutation({
    mutationFn: (familyId: string) => api.revokeAuthSession(familyId),
    onSuccess: () => {
      showToast('success', t.access.sessionRevoked)
      void qc.invalidateQueries({ queryKey: ['access-sessions'] })
    },
    onError: (e: Error) => showToast('error', e.message),
  })

  const createTokenMut = useMutation({
    mutationFn: () => {
      const scopes = SCOPE_PRESET_MAP[scopePreset] ?? []
      return api.createAPIToken({
        name: tokenName.trim(),
        role: tokenRole,
        scopes,
        expires_in_days: Math.max(0, Number(expiresDays) || 0),
      })
    },
    onSuccess: (res) => {
      setTokenName('')
      setCreatedPlain(res.plain_token)
      setCreatedTab('raw')
      void qc.invalidateQueries({ queryKey: ['access-tokens'] })
    },
    onError: (e: Error) => showToast('error', e.message),
  })

  const revokeTokenMut = useMutation({
    mutationFn: (id: number) => api.revokeAPIToken(id),
    onSuccess: () => {
      showToast('success', t.access.tokenRevoked)
      void qc.invalidateQueries({ queryKey: ['access-tokens'] })
    },
    onError: (e: Error) => showToast('error', e.message),
  })

  const registerPasskeyMut = useMutation({
    mutationFn: async () => {
      const challenge = await api.beginPasskeyRegistration()
      const cred = await createPasskeyCredential(challenge.public_key)
      return api.finishPasskeyRegistration(challenge.challenge_id, passkeyName.trim() || suggestPasskeyName(), cred)
    },
    onSuccess: () => {
      setPasskeyName(suggestPasskeyName())
      showToast('success', t.access.passkeyAdded)
      void qc.invalidateQueries({ queryKey: ['access-passkeys'] })
      void qc.invalidateQueries({ queryKey: ['auth'] })
    },
    onError: (e: unknown) => showToast('error', formatWebAuthnError(e, t.auth)),
  })

  const renamePasskeyMut = useMutation({
    mutationFn: ({ id, name }: { id: number; name: string }) => api.renamePasskey(id, name.trim()),
    onSuccess: () => {
      setEditingPasskeyId(null)
      setEditingPasskeyName('')
      showToast('success', t.access.passkeyRenamed)
      void qc.invalidateQueries({ queryKey: ['access-passkeys'] })
    },
    onError: (e: Error) => showToast('error', e.message),
  })

  const deletePasskeyMut = useMutation({
    mutationFn: (id: number) => api.deletePasskey(id),
    onSuccess: () => {
      showToast('success', t.access.passkeyDeleted)
      void qc.invalidateQueries({ queryKey: ['access-passkeys'] })
      void qc.invalidateQueries({ queryKey: ['auth'] })
    },
    onError: (e: Error) => showToast('error', e.message),
  })

  const users = usersData?.users ?? []
  const sessions = sessionsData?.sessions ?? []
  const passkeys = passkeysData?.passkeys ?? []
  const tokens = tokensData?.tokens ?? []
  const revokedTokenCount = tokens.filter((tok) => Boolean(tok.revoked_at)).length
  const visibleTokens =
    hideRevokedTokens && revokedTokenCount > 0 ? tokens.filter((tok) => !tok.revoked_at) : tokens
  const passkeySupported = isPasskeySupported()
  const isOperatorOrAbove = currentUser?.role === 'operator' || isAdmin

  const roleLabel = (role: UserRole) =>
    role === 'admin' ? t.access.roleAdmin : role === 'operator' ? t.access.roleOperator : t.access.roleViewer

  const roleOptions = [
    { value: 'viewer', label: t.access.roleViewer },
    ...(isOperatorOrAbove ? [{ value: 'operator', label: t.access.roleOperator }] : []),
    ...(isAdmin ? [{ value: 'admin', label: t.access.roleAdmin }] : []),
  ]

  const origin = typeof window !== 'undefined' ? window.location.origin : 'https://mergerail.example.com'
  const browserCliLoginCmd = `mergerail auth login --url "${origin}"`
  const zeroSecretMcpSnippet = '{\n  "command": "mergerail",\n  "args": ["mcp"]\n}'
  const cliSnippet = createdPlain
    ? `mergerail auth login --url "${origin}" --token "${createdPlain}"\nmergerail diagnose`
    : ''
  const mcpSnippet = createdPlain
    ? JSON.stringify(
        {
          mcpServers: {
            mergerail: {
              command: 'mergerail',
              args: ['mcp'],
              env: {
                MERGERAIL_URL: origin,
                MERGERAIL_TOKEN: createdPlain,
              },
            },
          },
        },
        null,
        2,
      )
    : ''

  function applyAIPreset(preset: 'analyst' | 'operator' | 'tuner') {
    if (preset === 'analyst') {
      setTokenName((cur) => cur.trim() || 'ai-analyst-readonly')
      setTokenRole('viewer')
      setScopePreset('readonly')
    } else if (preset === 'operator') {
      setTokenName((cur) => cur.trim() || 'ai-queue-operator')
      setTokenRole('operator')
      setScopePreset('ai_operator')
    } else {
      setTokenName((cur) => cur.trim() || 'ai-policy-tuner')
      setTokenRole('admin')
      setScopePreset('ai_tuner')
    }
  }

  async function handleCopyText(key: string, text: string) {
    if (!text) return
    try {
      await navigator.clipboard.writeText(text)
      setCopiedKey(key)
      showToast('success', t.status.copied)
      window.setTimeout(() => setCopiedKey(null), 2000)
    } catch {
      showToast('error', t.status.clipboardUnavailable)
    }
  }

  return (
    <div className="min-w-0 space-y-6">
      <PageHeader title={t.access.title} description={t.access.subtitle} />

      <Tabs value={activeTab} onValueChange={handleTabChange} className="space-y-5">
        <TabsList>
          {isAdmin && (
            <TabsTrigger value="users">
              <Users className="h-4 w-4" />
              <span>{t.access.tabUsers}</span>
            </TabsTrigger>
          )}
          <TabsTrigger value="sessions">
            <Laptop className="h-4 w-4" />
            <span>{t.access.tabSessions}</span>
          </TabsTrigger>
          <TabsTrigger value="passkeys">
            <Fingerprint className="h-4 w-4" />
            <span>{t.access.tabPasskeys}</span>
          </TabsTrigger>
          <TabsTrigger value="tokens">
            <KeyRound className="h-4 w-4" />
            <span>{t.access.tabTokens}</span>
          </TabsTrigger>
        </TabsList>

        {isAdmin && (
          <TabsContent value="users" className="space-y-4">
            <div className="grid grid-cols-1 md:grid-cols-3 gap-3">
              {[
                { role: 'viewer', label: t.access.roleViewer, hint: t.access.roleHintViewer, tone: 'neutral' as const },
                { role: 'operator', label: t.access.roleOperator, hint: t.access.roleHintOperator, tone: 'info' as const },
                { role: 'admin', label: t.access.roleAdmin, hint: t.access.roleHintAdmin, tone: 'primary' as const },
              ].map((r) => (
                <div key={r.role} className="app-surface-card p-3.5 space-y-1.5">
                  <Badge variant={r.tone}>{r.label}</Badge>
                  <p className="text-xs text-[var(--app-fg-muted)] leading-relaxed">{r.hint}</p>
                </div>
              ))}
            </div>

            <DomainCard title={t.access.tabUsers} icon={Shield}>
              {/* Mobile / Tablet cards (< lg) */}
              <div className="lg:hidden grid grid-cols-1 md:grid-cols-2 gap-3" data-testid="access-users-mobile-cards">
                {users.map((u) => (
                  <article
                    key={u.id}
                    className="rounded-xl border border-[var(--app-border)] bg-[var(--app-surface-muted)]/35 p-3.5 space-y-3"
                  >
                    <div className="flex items-center justify-between gap-2">
                      <div className="min-w-0">
                        <div className="font-mono text-sm font-semibold text-[var(--app-fg)] truncate">{u.username}</div>
                        <div className="text-xs text-[var(--app-fg-muted)] truncate">{u.display_name}</div>
                      </div>
                      <Badge variant="neutral">{u.source}</Badge>
                    </div>
                    <div className="flex items-center gap-2">
                      <AppSelect
                        value={u.role}
                        ariaLabel={`${t.access.colRole}: ${u.username}`}
                        onValueChange={(nextRole) =>
                          updateUserMut.mutate({ id: u.id, role: nextRole as UserRole, disabled: u.disabled })
                        }
                        options={[
                          { value: 'viewer', label: t.access.roleViewer },
                          { value: 'operator', label: t.access.roleOperator },
                          { value: 'admin', label: t.access.roleAdmin },
                        ]}
                        className="flex-1 h-9 text-xs"
                      />
                      <Switch
                        checked={!u.disabled}
                        aria-label={`${t.access.colStatus}: ${u.username}`}
                        onCheckedChange={(enabled) =>
                          updateUserMut.mutate({ id: u.id, role: u.role, disabled: !enabled })
                        }
                      />
                    </div>
                  </article>
                ))}
              </div>

              {/* Desktop table (>= lg) */}
              <div className="hidden lg:block overflow-x-auto">
                <table className="w-full text-left text-sm">
                  <thead className="border-b border-[var(--app-border)] bg-[var(--app-surface-muted)]/60 text-xs text-[var(--app-fg-muted)]">
                    <tr>
                      <th className="px-4 py-3 font-semibold">{t.access.colUser}</th>
                      <th className="px-4 py-3 font-semibold">{t.access.colSource}</th>
                      <th className="px-4 py-3 font-semibold">{t.access.colRole}</th>
                      <th className="px-4 py-3 font-semibold">{t.access.colStatus}</th>
                      <th className="px-4 py-3 font-semibold">{t.access.colLastLogin}</th>
                    </tr>
                  </thead>
                  <tbody className="divide-y divide-[var(--app-border)]">
                    {users.map((u) => (
                      <tr key={u.id}>
                        <td className="px-4 py-3">
                          <div className="font-mono font-semibold text-[var(--app-fg)]">{u.username}</div>
                          <div className="text-xs text-[var(--app-fg-muted)]">{u.display_name}</div>
                        </td>
                        <td className="px-4 py-3">
                          <Badge variant="neutral">{u.source}</Badge>
                        </td>
                        <td className="px-4 py-3 w-48">
                          <AppSelect
                            value={u.role}
                            onValueChange={(nextRole) =>
                              updateUserMut.mutate({ id: u.id, role: nextRole as UserRole, disabled: u.disabled })
                            }
                            options={[
                              { value: 'viewer', label: t.access.roleViewer },
                              { value: 'operator', label: t.access.roleOperator },
                              { value: 'admin', label: t.access.roleAdmin },
                            ]}
                            className="h-9 text-xs"
                          />
                        </td>
                        <td className="px-4 py-3">
                          <label className="inline-flex items-center gap-2 text-xs text-[var(--app-fg-muted)] cursor-pointer">
                            <Switch
                              checked={!u.disabled}
                              onCheckedChange={(enabled) =>
                                updateUserMut.mutate({ id: u.id, role: u.role, disabled: !enabled })
                              }
                            />
                            <span>{u.disabled ? t.access.disabled : t.access.enabled}</span>
                          </label>
                        </td>
                        <td className="px-4 py-3 text-xs text-[var(--app-fg-muted)] tabular-nums">
                          {u.last_login_at ? formatRelativeTime(u.last_login_at, locale) : '—'}
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            </DomainCard>
          </TabsContent>
        )}

        <TabsContent value="sessions" className="space-y-4">
          <DomainCard title={t.access.tabSessions} icon={Laptop}>
            {sessions.length === 0 ? (
              <EmptyState icon={Laptop} title={t.access.noSessions} />
            ) : (
              <div className="space-y-2.5">
                {sessions.map((s) => {
                  const isCli = s.session_kind === 'cli'
                  const scopesSummary =
                    s.scopes && s.scopes.length > 0 ? s.scopes.join(', ') : t.access.scopeAllRole
                  return (
                    <div
                      key={s.family_id}
                      data-testid={`session-row-${s.family_id}`}
                      className="rounded-xl border border-[var(--app-border)] bg-[var(--app-surface-muted)]/35 px-4 py-3 flex flex-col sm:flex-row sm:items-center justify-between gap-2.5"
                    >
                      <div className="min-w-0 space-y-1">
                        <div className="flex items-center flex-wrap gap-2">
                          <span className="font-mono text-xs font-semibold text-[var(--app-fg)]">{s.username}</span>
                          {isCli ? (
                            <Badge variant="info">
                              <Terminal className="h-3 w-3" />
                              <span>{t.access.sessionKindCli}</span>
                            </Badge>
                          ) : (
                            <Badge variant="neutral">
                              <Globe className="h-3 w-3" />
                              <span>{t.access.sessionKindWeb}</span>
                            </Badge>
                          )}
                          {isCli && s.role_cap && (
                            <Badge variant="primary">
                              {t.access.sessionRoleCap}: {roleLabel(s.role_cap)}
                            </Badge>
                          )}
                          <Badge variant="neutral" className="font-mono text-[10px]">
                            {s.ip || t.access.localIp}
                          </Badge>
                          {s.current && <Badge variant="success">{t.access.sessionCurrent}</Badge>}
                        </div>
                        <div className="text-xs text-[var(--app-fg-muted)] break-all line-clamp-1">
                          {isCli ? s.client_name || s.user_agent || '—' : s.user_agent || '—'}
                        </div>
                        {isCli && (
                          <div className="text-[11px] text-[var(--app-fg-muted)] break-words">
                            <span className="font-medium">{t.access.sessionScopes}:</span>{' '}
                            <span className="font-mono">{scopesSummary}</span>
                          </div>
                        )}
                        <div className="text-[11px] text-[var(--app-fg-faint)] tabular-nums">
                          {formatRelativeTime(s.created_at, locale)} · {t.access.sessionExpires}{' '}
                          {formatDateOnly(s.expires_at, locale)}
                        </div>
                      </div>
                      <Button
                        size="sm"
                        variant="danger"
                        className="w-full sm:w-auto shrink-0"
                        onClick={() => revokeSessionMut.mutate(s.family_id)}
                        disabled={revokeSessionMut.isPending}
                      >
                        <Trash2 className="h-3.5 w-3.5" />
                        <span>{t.access.sessionRevoke}</span>
                      </Button>
                    </div>
                  )
                })}
              </div>
            )}
          </DomainCard>
        </TabsContent>

        <TabsContent value="passkeys" className="space-y-5">
          <DomainCard title={t.access.registerPasskey} icon={Fingerprint}>
            <p className="text-xs text-[var(--app-fg-muted)] mb-4 leading-relaxed">{t.access.passkeyDesc}</p>
            {!passkeySupported && (
              <div className="mb-4 rounded-lg border border-[var(--app-danger-border)] bg-[var(--app-danger-soft)] px-3 py-2 text-xs text-[var(--app-danger)]">
                {t.access.passkeyUnsupported}
              </div>
            )}
            <form
              onSubmit={(e) => {
                e.preventDefault()
                if (!passkeySupported) return
                registerPasskeyMut.mutate()
              }}
              className="flex flex-col sm:flex-row gap-3 items-stretch sm:items-end"
            >
              <div className="space-y-1.5 flex-1">
                <Label htmlFor="passkey-name-input">{t.access.passkeyName}</Label>
                <Input
                  id="passkey-name-input"
                  value={passkeyName}
                  onChange={(e) => setPasskeyName(e.target.value)}
                  placeholder={t.access.passkeyNamePlaceholder}
                  maxLength={80}
                  disabled={!passkeySupported || registerPasskeyMut.isPending}
                  required
                />
              </div>
              <Button
                type="submit"
                className="shrink-0"
                disabled={!passkeySupported || registerPasskeyMut.isPending || !passkeyName.trim()}
              >
                <Fingerprint className="h-4 w-4" />
                <span>{registerPasskeyMut.isPending ? t.access.passkeyRegistering : t.access.registerPasskey}</span>
              </Button>
            </form>
          </DomainCard>

          <DomainCard title={t.access.tabPasskeys} icon={Fingerprint}>
            {passkeys.length === 0 ? (
              <EmptyState icon={Fingerprint} title={t.access.noPasskeys} />
            ) : (
              <div className="space-y-2.5">
                {passkeys.map((pk) => {
                  const isEditing = editingPasskeyId === pk.id
                  return (
                    <div
                      key={pk.id}
                      className="rounded-xl border border-[var(--app-border)] bg-[var(--app-surface-muted)]/35 px-4 py-3 flex flex-col sm:flex-row sm:items-center justify-between gap-2.5"
                    >
                      <div className="min-w-0 space-y-1 flex-1">
                        {isEditing ? (
                          <form
                            onSubmit={(e) => {
                              e.preventDefault()
                              if (!editingPasskeyName.trim()) return
                              renamePasskeyMut.mutate({ id: pk.id, name: editingPasskeyName })
                            }}
                            className="flex items-center gap-2 max-w-md"
                          >
                            <Input
                              value={editingPasskeyName}
                              onChange={(e) => setEditingPasskeyName(e.target.value)}
                              maxLength={80}
                              className="h-8 text-xs"
                              autoFocus
                            />
                            <Button
                              type="submit"
                              size="sm"
                              disabled={renamePasskeyMut.isPending || !editingPasskeyName.trim()}
                            >
                              <Check className="h-3.5 w-3.5" />
                            </Button>
                            <Button
                              type="button"
                              size="sm"
                              variant="ghost"
                              onClick={() => {
                                setEditingPasskeyId(null)
                                setEditingPasskeyName('')
                              }}
                            >
                              <X className="h-3.5 w-3.5" />
                            </Button>
                          </form>
                        ) : (
                          <div className="flex items-center flex-wrap gap-2">
                            <span className="text-sm font-semibold text-[var(--app-fg)]">{pk.name}</span>
                            {pk.backup_state && <Badge variant="success">{t.access.passkeySynced}</Badge>}
                            {pk.clone_warning && <Badge variant="danger">{t.access.passkeyCloneWarning}</Badge>}
                            {pk.transports.map((tr) => (
                              <Badge key={tr} variant="neutral" className="font-mono text-[10px]">
                                {tr}
                              </Badge>
                            ))}
                          </div>
                        )}
                        <div className="text-xs text-[var(--app-fg-muted)] flex flex-wrap gap-2">
                          <span className="font-mono">{pk.username}</span>
                          <span>·</span>
                          <span>
                            {t.access.passkeyCreated} {formatRelativeTime(pk.created_at, locale)}
                          </span>
                          <span>·</span>
                          <span>
                            {t.access.passkeyLastUsed}{' '}
                            {pk.last_used_at ? formatRelativeTime(pk.last_used_at, locale) : t.access.passkeyNeverUsed}
                          </span>
                        </div>
                      </div>
                      <div className="flex items-center gap-2 shrink-0">
                        {!isEditing && (
                          <Button
                            size="sm"
                            variant="outline"
                            onClick={() => {
                              setEditingPasskeyId(pk.id)
                              setEditingPasskeyName(pk.name)
                            }}
                          >
                            <Pencil className="h-3.5 w-3.5" />
                            <span>{t.access.passkeyRename}</span>
                          </Button>
                        )}
                        <Button
                          size="sm"
                          variant="danger"
                          onClick={() => deletePasskeyMut.mutate(pk.id)}
                          disabled={deletePasskeyMut.isPending}
                        >
                          <Trash2 className="h-3.5 w-3.5" />
                          <span>{t.access.passkeyDelete}</span>
                        </Button>
                      </div>
                    </div>
                  )
                })}
              </div>
            )}
          </DomainCard>
        </TabsContent>

        <TabsContent value="tokens" className="space-y-5">
          {/* Recommended Browser OAuth2 CLI / MCP Banner */}
          <section data-testid="cli-browser-oauth-banner" className="app-surface-card relative overflow-hidden">
            <div
              className="h-0.5 w-full bg-linear-to-r from-[var(--app-primary)] via-[var(--app-accent-secondary)] to-transparent opacity-80"
              aria-hidden="true"
            />
            <div className="p-4 sm:p-5 space-y-4">
              <div className="flex items-start gap-3">
                <span
                  className="inline-flex h-8 w-8 sm:h-9 sm:w-9 shrink-0 items-center justify-center rounded-lg bg-[var(--app-primary-soft)] text-[var(--app-primary-text)] border border-[var(--app-primary-border)]"
                  aria-hidden="true"
                >
                  <Terminal className="h-4 w-4" />
                </span>
                <div className="min-w-0 flex-1 space-y-1">
                  <div className="flex flex-wrap items-center gap-2">
                    <h2 className="text-[15px] sm:text-base font-semibold tracking-tight text-[var(--app-fg)] leading-snug">
                      {t.access.cliAuthBannerTitle}
                    </h2>
                    <Badge variant="primary" dot>
                      {t.access.cliAuthBannerBadge}
                    </Badge>
                  </div>
                  <p className="text-xs text-[var(--app-fg-muted)] leading-relaxed">{t.access.cliAuthBannerDesc}</p>
                </div>
              </div>

              <div className="grid grid-cols-1 lg:grid-cols-2 gap-3.5 items-stretch">
                <div
                  data-testid="cli-oauth-step-cmd"
                  className="flex flex-col rounded-xl border border-[var(--app-border)] bg-[var(--app-surface-muted)]/35 overflow-hidden min-w-0"
                >
                  <div className="flex flex-wrap items-center justify-between gap-2 px-3.5 py-2 border-b border-[var(--app-border)]/70 bg-[var(--app-surface-muted)]/55">
                    <div className="flex items-center gap-2 min-w-0">
                      <span
                        className="inline-flex h-5 w-5 shrink-0 items-center justify-center rounded-full border border-[var(--app-primary-border)] bg-[var(--app-primary-soft)] text-[11px] font-semibold text-[var(--app-primary-text)] tabular-nums"
                        aria-hidden="true"
                      >
                        1
                      </span>
                      <span className="text-xs font-medium text-[var(--app-fg)] truncate">
                        {t.access.cliAuthBannerCmdLabel}
                      </span>
                    </div>
                    <Button
                      type="button"
                      size="sm"
                      variant="outline"
                      className="h-7 px-2.5 text-xs shrink-0"
                      onClick={() => void handleCopyText('browser-cli-cmd', browserCliLoginCmd)}
                    >
                      {copiedKey === 'browser-cli-cmd' ? (
                        <Check className="h-3.5 w-3.5 text-[var(--app-success)]" />
                      ) : (
                        <Copy className="h-3.5 w-3.5" />
                      )}
                      <span>{copiedKey === 'browser-cli-cmd' ? t.status.copied : t.access.cliAuthBannerCopyCmd}</span>
                    </Button>
                  </div>
                  <div className="flex-1 flex items-center bg-[var(--app-bg)] px-3.5 py-3 min-w-0">
                    <pre className="m-0 w-full text-xs font-mono text-[var(--app-fg)] overflow-x-auto select-all leading-5">
                      {browserCliLoginCmd}
                    </pre>
                  </div>
                  <div className="px-3.5 py-2 border-t border-[var(--app-border)]/60 text-[11px] text-[var(--app-fg-muted)] leading-snug">
                    {t.access.cliAuthBannerCmdHint}
                  </div>
                </div>

                <div
                  data-testid="cli-oauth-step-mcp"
                  className="flex flex-col rounded-xl border border-[var(--app-border)] bg-[var(--app-surface-muted)]/35 overflow-hidden min-w-0"
                >
                  <div className="flex flex-wrap items-center justify-between gap-2 px-3.5 py-2 border-b border-[var(--app-border)]/70 bg-[var(--app-surface-muted)]/55">
                    <div className="flex items-center gap-2 min-w-0">
                      <span
                        className="inline-flex h-5 w-5 shrink-0 items-center justify-center rounded-full border border-[var(--app-primary-border)] bg-[var(--app-primary-soft)] text-[11px] font-semibold text-[var(--app-primary-text)] tabular-nums"
                        aria-hidden="true"
                      >
                        2
                      </span>
                      <span className="text-xs font-medium text-[var(--app-fg)] truncate">
                        {t.access.cliAuthBannerMcpLabel}
                      </span>
                    </div>
                    <Button
                      type="button"
                      size="sm"
                      variant="outline"
                      className="h-7 px-2.5 text-xs shrink-0"
                      onClick={() => void handleCopyText('browser-mcp-json', zeroSecretMcpSnippet)}
                    >
                      {copiedKey === 'browser-mcp-json' ? (
                        <Check className="h-3.5 w-3.5 text-[var(--app-success)]" />
                      ) : (
                        <Copy className="h-3.5 w-3.5" />
                      )}
                      <span>{copiedKey === 'browser-mcp-json' ? t.status.copied : t.access.cliAuthBannerCopyMcp}</span>
                    </Button>
                  </div>
                  <div className="flex-1 flex items-center bg-[var(--app-bg)] px-3.5 py-3 min-w-0">
                    <pre className="m-0 w-full text-xs font-mono text-[var(--app-fg)] overflow-x-auto select-all leading-5">
                      {zeroSecretMcpSnippet}
                    </pre>
                  </div>
                  <div className="px-3.5 py-2 border-t border-[var(--app-border)]/60 text-[11px] text-[var(--app-fg-muted)] leading-snug">
                    {t.access.cliAuthBannerMcpHint}
                  </div>
                </div>
              </div>
            </div>
          </section>

          <DomainCard title={t.access.createToken} icon={KeyRound}>
            {/* AI Agent Quick Presets */}
            <div className="mb-4 rounded-xl border border-[var(--app-border)] bg-[var(--app-surface-muted)]/35 p-3.5 space-y-2.5">
              <div className="flex items-center gap-2 text-xs font-semibold text-[var(--app-fg)]">
                <Bot className="h-4 w-4 text-[var(--app-primary-text)]" />
                <span>{t.access.aiPresetsTitle}</span>
              </div>
              <p className="text-xs text-[var(--app-fg-muted)]">{t.access.aiPresetsHint}</p>
              <div className="flex flex-wrap gap-2">
                <Button type="button" size="sm" variant="outline" onClick={() => applyAIPreset('analyst')}>
                  <span>{t.access.aiPresetAnalyst}</span>
                </Button>
                {isOperatorOrAbove && (
                  <Button type="button" size="sm" variant="outline" onClick={() => applyAIPreset('operator')}>
                    <span>{t.access.aiPresetOperator}</span>
                  </Button>
                )}
                {isAdmin && (
                  <Button type="button" size="sm" variant="outline" onClick={() => applyAIPreset('tuner')}>
                    <span>{t.access.aiPresetTuner}</span>
                  </Button>
                )}
              </div>
            </div>

            <form
              onSubmit={(e) => {
                e.preventDefault()
                if (!tokenName.trim()) return
                createTokenMut.mutate()
              }}
              className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-12 gap-4 items-end"
            >
              <div className="space-y-1.5 lg:col-span-3">
                <Label>{t.access.tokenName}</Label>
                <Input
                  value={tokenName}
                  onChange={(e) => setTokenName(e.target.value)}
                  placeholder={t.access.tokenNamePlaceholder}
                  required
                />
              </div>
              <div className="space-y-1.5 lg:col-span-2">
                <Label>{t.access.tokenRole}</Label>
                <AppSelect
                  value={tokenRole}
                  onValueChange={(v) => setTokenRole(v as UserRole)}
                  options={roleOptions}
                />
              </div>
              <div className="space-y-1.5 lg:col-span-3">
                <Label>{t.access.tokenScopePreset}</Label>
                <AppSelect
                  value={scopePreset}
                  onValueChange={(v) => setScopePreset(v as ScopePreset)}
                  options={[
                    { value: 'all', label: t.access.scopeAllRole },
                    { value: 'readonly', label: t.access.scopeReadOnly },
                    { value: 'ai_operator', label: t.access.scopeAiOperator },
                    { value: 'ai_tuner', label: t.access.scopeAiTuner },
                    { value: 'metrics', label: t.access.scopeMetricsOnly },
                  ]}
                />
              </div>
              <div className="space-y-1.5 lg:col-span-2">
                <Label>{t.access.tokenExpiresDays}</Label>
                <Input
                  type="number"
                  min={0}
                  max={365}
                  value={expiresDays}
                  onChange={(e) => setExpiresDays(Number(e.target.value))}
                />
              </div>
              <div className="lg:col-span-2">
                <Button type="submit" className="w-full" disabled={createTokenMut.isPending || !tokenName.trim()}>
                  <Plus className="h-4 w-4" />
                  <span>{t.access.createToken}</span>
                </Button>
              </div>
            </form>
          </DomainCard>

          <DomainCard
            title={t.access.tabTokens}
            icon={KeyRound}
            actions={
              revokedTokenCount > 0 ? (
                <Button
                  type="button"
                  size="sm"
                  variant={hideRevokedTokens ? 'secondary' : 'outline'}
                  aria-pressed={hideRevokedTokens}
                  onClick={() => setHideRevokedTokens((v) => !v)}
                >
                  {hideRevokedTokens ? <Eye className="h-3.5 w-3.5" /> : <EyeOff className="h-3.5 w-3.5" />}
                  <span>
                    {(hideRevokedTokens ? t.access.showRevokedTokens : t.access.hideRevokedTokens).replace(
                      '{count}',
                      String(revokedTokenCount),
                    )}
                  </span>
                </Button>
              ) : undefined
            }
          >
            {tokens.length === 0 ? (
              <EmptyState icon={KeyRound} title={t.access.noTokens} />
            ) : visibleTokens.length === 0 ? (
              <EmptyState
                icon={KeyRound}
                title={t.access.allTokensRevokedHidden}
                action={
                  <Button type="button" size="sm" variant="outline" onClick={() => setHideRevokedTokens(false)}>
                    <Eye className="h-3.5 w-3.5" />
                    <span>{t.access.showRevokedTokens.replace('{count}', String(revokedTokenCount))}</span>
                  </Button>
                }
              />
            ) : (
              <div className="space-y-2.5">
                {visibleTokens.map((tok) => {
                  const revoked = Boolean(tok.revoked_at)
                  return (
                    <div
                      key={tok.id}
                      className="rounded-xl border border-[var(--app-border)] bg-[var(--app-surface-muted)]/35 px-4 py-3 flex flex-col sm:flex-row sm:items-center justify-between gap-2.5"
                    >
                      <div className="min-w-0 space-y-1">
                        <div className="flex items-center flex-wrap gap-2">
                          <span className="text-sm font-semibold text-[var(--app-fg)]">{tok.name}</span>
                          <Badge variant="neutral" className="font-mono text-[11px]">
                            {tok.token_prefix}…
                          </Badge>
                          <Badge variant="info">{roleLabel(tok.role)}</Badge>
                          {revoked && <Badge variant="danger">{t.access.tokenRevoked}</Badge>}
                        </div>
                        <div className="text-xs text-[var(--app-fg-muted)] flex flex-wrap gap-2">
                          <span>{tok.username}</span>
                          <span>·</span>
                          <span>{tok.scopes.length > 0 ? tok.scopes.join(', ') : t.access.scopeAllRole}</span>
                          {tok.last_used_at && (
                            <>
                              <span>·</span>
                              <span>
                                {t.access.tokenLastUsed} {formatRelativeTime(tok.last_used_at, locale)}
                              </span>
                            </>
                          )}
                        </div>
                      </div>
                      {!revoked && (
                        <Button
                          size="sm"
                          variant="danger"
                          className="w-full sm:w-auto shrink-0"
                          onClick={() => revokeTokenMut.mutate(tok.id)}
                          disabled={revokeTokenMut.isPending}
                        >
                          <Trash2 className="h-3.5 w-3.5" />
                          <span>{t.access.tokenRevoke}</span>
                        </Button>
                      )}
                    </div>
                  )
                })}
              </div>
            )}
          </DomainCard>
        </TabsContent>
      </Tabs>

      <Dialog open={Boolean(createdPlain)} onOpenChange={(open) => !open && setCreatedPlain(null)}>
        <DialogContent className="w-[min(94vw,38rem)]">
          <DialogHeader>
            <DialogTitle>{t.access.tokenCreatedTitle}</DialogTitle>
            <DialogDescription>{t.access.tokenCreatedDesc}</DialogDescription>
          </DialogHeader>

          <Tabs
            value={createdTab}
            onValueChange={(v) => setCreatedTab(v as 'raw' | 'cli' | 'mcp')}
            className="mt-4 space-y-3"
          >
            <TabsList className="w-full justify-start">
              <TabsTrigger value="raw">
                <KeyRound className="h-3.5 w-3.5" />
                <span>{t.access.tokenTabRaw}</span>
              </TabsTrigger>
              <TabsTrigger value="cli">
                <Terminal className="h-3.5 w-3.5" />
                <span>{t.access.tokenTabCli}</span>
              </TabsTrigger>
              <TabsTrigger value="mcp">
                <Bot className="h-3.5 w-3.5" />
                <span>{t.access.tokenTabMcp}</span>
              </TabsTrigger>
            </TabsList>

            <TabsContent value="raw" className="space-y-2">
              <div className="flex flex-col sm:flex-row items-stretch sm:items-center gap-2">
                <code className="flex-1 min-w-0 rounded-lg border border-[var(--app-border)] bg-[var(--app-surface-muted)] px-3 py-2 text-xs font-mono break-all select-all">
                  {createdPlain}
                </code>
                <Button
                  size="sm"
                  variant="outline"
                  onClick={() => createdPlain && void handleCopyText('raw', createdPlain)}
                  className="shrink-0"
                >
                  {copiedKey === 'raw' ? (
                    <Check className="h-3.5 w-3.5 text-[var(--app-success)]" />
                  ) : (
                    <Copy className="h-3.5 w-3.5" />
                  )}
                  <span>{copiedKey === 'raw' ? t.status.copied : t.status.copy}</span>
                </Button>
              </div>
            </TabsContent>

            <TabsContent value="cli" className="space-y-2">
              <pre className="rounded-lg border border-[var(--app-border)] bg-[var(--app-surface-muted)] p-3 text-xs font-mono overflow-x-auto select-all">
                {cliSnippet}
              </pre>
              <div className="flex justify-end">
                <Button size="sm" variant="outline" onClick={() => void handleCopyText('cli', cliSnippet)}>
                  {copiedKey === 'cli' ? (
                    <Check className="h-3.5 w-3.5 text-[var(--app-success)]" />
                  ) : (
                    <Copy className="h-3.5 w-3.5" />
                  )}
                  <span>{copiedKey === 'cli' ? t.status.copied : t.status.copy}</span>
                </Button>
              </div>
            </TabsContent>

            <TabsContent value="mcp" className="space-y-2">
              <pre className="rounded-lg border border-[var(--app-border)] bg-[var(--app-surface-muted)] p-3 text-xs font-mono overflow-x-auto select-all">
                {mcpSnippet}
              </pre>
              <div className="flex justify-end">
                <Button size="sm" variant="outline" onClick={() => void handleCopyText('mcp', mcpSnippet)}>
                  {copiedKey === 'mcp' ? (
                    <Check className="h-3.5 w-3.5 text-[var(--app-success)]" />
                  ) : (
                    <Copy className="h-3.5 w-3.5" />
                  )}
                  <span>{copiedKey === 'mcp' ? t.status.copied : t.status.copy}</span>
                </Button>
              </div>
            </TabsContent>
          </Tabs>

          <DialogFooter className="mt-4">
            <Button onClick={() => setCreatedPlain(null)}>{t.status.close}</Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  )
}
