import { useState } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { Plus } from 'lucide-react'
import { api, type UserRole } from '@/api/client'
import { resolveApiErrorMessage } from '@/api/clientError'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  AppSelect,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  Input,
  Label,
} from '@/components/ui/controls'
import { getMessages } from '@/locales'
import { useUIStore } from '@/stores/uiStore'
import { PRESET_SCOPE_LISTS, type CapabilityKey } from './rbacCatalog'
import { TokenCreatedRevealPanel } from './TokenCreatedRevealPanel'

type ScopePreset = 'all' | 'metrics' | 'readonly' | 'ai_operator' | 'ai_tuner'
type ExpiryChoice = '30' | '90' | '180' | '365' | '0' | 'custom'

const SCOPE_PRESET_MAP: Record<ScopePreset, readonly CapabilityKey[]> = {
  all: [],
  metrics: PRESET_SCOPE_LISTS.metrics,
  readonly: PRESET_SCOPE_LISTS.readonly,
  ai_operator: PRESET_SCOPE_LISTS.operator,
  ai_tuner: PRESET_SCOPE_LISTS.tuner,
}

const EXPIRY_PRESET_DAYS: readonly ('30' | '90' | '180' | '365')[] = ['30', '90', '180', '365']

interface CreateTokenDialogProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  isAdmin: boolean
  isOperatorOrAbove: boolean
  origin: string
}

export function CreateTokenDialog({ open, onOpenChange, isAdmin, isOperatorOrAbove, origin }: CreateTokenDialogProps) {
  const { locale, showToast } = useUIStore()
  const t = getMessages(locale)
  const qc = useQueryClient()

  const [tokenName, setTokenName] = useState('')
  const [tokenRole, setTokenRole] = useState<UserRole>('viewer')
  const [scopePreset, setScopePreset] = useState<ScopePreset>('all')
  const [expiryChoice, setExpiryChoice] = useState<ExpiryChoice>('90')
  const [customDays, setCustomDays] = useState('60')
  const [allowedReposText, setAllowedReposText] = useState('')
  const [createdPlain, setCreatedPlain] = useState<string | null>(null)

  const parsedCustomDays = Number(customDays)
  const isExpiryValid =
    expiryChoice !== 'custom' ||
    (customDays.trim() !== '' && Number.isInteger(parsedCustomDays) && parsedCustomDays >= 1 && parsedCustomDays <= 365)

  const resolvedExpiresDays = expiryChoice === 'custom' ? parsedCustomDays : Number(expiryChoice)

  const createTokenMut = useMutation({
    mutationFn: () => {
      const scopes = [...(SCOPE_PRESET_MAP[scopePreset] ?? [])]
      const allowedRepos = allowedReposText
        .split(',')
        .map((s) => s.trim())
        .filter(Boolean)
      return api.createAPIToken({
        name: tokenName.trim(),
        role: tokenRole,
        scopes,
        allowed_repos: allowedRepos.length > 0 ? allowedRepos : undefined,
        expires_in_days: Math.max(0, Number(resolvedExpiresDays) || 0),
      })
    },
    onSuccess: (res) => {
      setCreatedPlain(res.plain_token)
      void qc.invalidateQueries({ queryKey: ['access-tokens'] })
    },
    onError: (e: Error) => showToast('error', resolveApiErrorMessage(e, t.apiErrors)),
  })

  function resetAndClose() {
    setTokenName('')
    setTokenRole('viewer')
    setScopePreset('all')
    setExpiryChoice('90')
    setCustomDays('60')
    setAllowedReposText('')
    setCreatedPlain(null)
    onOpenChange(false)
  }

  function handleOpenChange(nextOpen: boolean) {
    if (!nextOpen) {
      resetAndClose()
    } else {
      onOpenChange(true)
    }
  }

  function applyScenarioPreset(preset: 'metrics' | 'ci_readonly' | 'ai_operator' | 'ai_tuner') {
    if (preset === 'metrics') {
      setTokenName('prometheus-scraper')
      setTokenRole('viewer')
      setScopePreset('metrics')
    } else if (preset === 'ci_readonly') {
      setTokenName('ci-readonly-observer')
      setTokenRole('viewer')
      setScopePreset('readonly')
    } else if (preset === 'ai_operator') {
      setTokenName('ai-queue-operator')
      setTokenRole('operator')
      setScopePreset('ai_operator')
    } else {
      setTokenName('ai-policy-tuner')
      setTokenRole('admin')
      setScopePreset('ai_tuner')
    }
  }

  const roleOptions = [
    { value: 'viewer', label: t.access.roleViewer },
    ...(isOperatorOrAbove ? [{ value: 'operator', label: t.access.roleOperator }] : []),
    ...(isAdmin ? [{ value: 'admin', label: t.access.roleAdmin }] : []),
  ]

  const previewCaps = SCOPE_PRESET_MAP[scopePreset]

  return (
    <Dialog open={open} onOpenChange={handleOpenChange}>
      <DialogContent className="sm:w-[min(94vw,40rem)]" data-testid="create-token-dialog">
        {!createdPlain ? (
          <form
            onSubmit={(e) => {
              e.preventDefault()
              if (!tokenName.trim() || !isExpiryValid) return
              createTokenMut.mutate()
            }}
            className="space-y-4"
          >
            <DialogHeader>
              <DialogTitle>{t.access.tokenCreateDialogTitle}</DialogTitle>
              <DialogDescription>{t.access.tokenCreateDialogDesc}</DialogDescription>
            </DialogHeader>

            {/* Scenario Presets */}
            <div className="space-y-2">
              <Label>{t.access.tokenPresetsLabel}</Label>
              <div className="flex flex-wrap gap-2">
                <Button type="button" size="sm" variant="outline" onClick={() => applyScenarioPreset('metrics')}>
                  {t.access.tokenPresetMetrics}
                </Button>
                <Button type="button" size="sm" variant="outline" onClick={() => applyScenarioPreset('ci_readonly')}>
                  {t.access.tokenPresetCiReadOnly}
                </Button>
                {isOperatorOrAbove && (
                  <Button type="button" size="sm" variant="outline" onClick={() => applyScenarioPreset('ai_operator')}>
                    {t.access.tokenPresetAiOperator}
                  </Button>
                )}
                {isAdmin && (
                  <Button type="button" size="sm" variant="outline" onClick={() => applyScenarioPreset('ai_tuner')}>
                    {t.access.tokenPresetAiTuner}
                  </Button>
                )}
              </div>
            </div>

            {/* Name */}
            <div className="space-y-1.5">
              <Label htmlFor="create-token-name">{t.access.tokenName}</Label>
              <Input
                id="create-token-name"
                value={tokenName}
                onChange={(e) => setTokenName(e.target.value)}
                placeholder={t.access.tokenNamePlaceholder}
                required
              />
            </div>

            {/* Role + Scope Preset */}
            <div className="grid grid-cols-1 sm:grid-cols-2 gap-3.5">
              <div className="space-y-1.5">
                <Label>{t.access.tokenRole}</Label>
                <AppSelect
                  layout="field"
                  value={tokenRole}
                  ariaLabel={t.access.tokenRole}
                  onValueChange={(v) => setTokenRole(v as UserRole)}
                  options={roleOptions}
                />
              </div>
              <div className="space-y-1.5">
                <Label>{t.access.tokenScopePreset}</Label>
                <AppSelect
                  layout="field"
                  value={scopePreset}
                  ariaLabel={t.access.tokenScopePreset}
                  onValueChange={(v) => setScopePreset(v as ScopePreset)}
                  options={[
                    { value: 'all', label: t.access.scopeAllRole },
                    { value: 'readonly', label: t.access.scopeReadOnly },
                    ...(isOperatorOrAbove ? [{ value: 'ai_operator', label: t.access.scopeAiOperator }] : []),
                    ...(isAdmin ? [{ value: 'ai_tuner', label: t.access.scopeAiTuner }] : []),
                    { value: 'metrics', label: t.access.scopeMetricsOnly },
                  ]}
                />
              </div>
            </div>

            {/* Included Capabilities Preview */}
            <div className="space-y-1.5">
              <div className="text-xs font-medium text-[var(--app-fg-muted)]">{t.access.tokenIncludedCaps}</div>
              <div className="flex flex-wrap gap-1.5">
                {previewCaps.length === 0 ? (
                  <Badge variant="neutral">{t.access.scopeAllRole}</Badge>
                ) : (
                  previewCaps.map((cap) => (
                    <Badge key={cap} variant="neutral" className="font-mono text-[11px]">
                      {cap}
                    </Badge>
                  ))
                )}
              </div>
            </div>

            {/* Allowed Repositories (optional glob list) */}
            <div className="space-y-1.5">
              <Label htmlFor="create-token-allowed-repos">{t.access.tokenAllowedRepos}</Label>
              <Input
                id="create-token-allowed-repos"
                value={allowedReposText}
                onChange={(e) => setAllowedReposText(e.target.value)}
                placeholder={t.access.tokenAllowedReposPlaceholder}
                className="font-mono text-xs"
              />
              <p className="text-xs text-[var(--app-fg-muted)] m-0">{t.access.tokenAllowedReposHint}</p>
            </div>

            {/* Expiry Pills */}
            <div className="space-y-2">
              <Label>{t.access.tokenExpiryLabel}</Label>
              <div className="flex flex-wrap gap-1.5">
                {EXPIRY_PRESET_DAYS.map((days) => (
                  <Button
                    key={days}
                    type="button"
                    size="sm"
                    variant={expiryChoice === days ? 'default' : 'outline'}
                    aria-pressed={expiryChoice === days}
                    onClick={() => setExpiryChoice(days)}
                  >
                    {t.access.tokenExpiryDaysOption.replace('{days}', days)}
                  </Button>
                ))}
                <Button
                  type="button"
                  size="sm"
                  variant={expiryChoice === '0' ? 'default' : 'outline'}
                  aria-pressed={expiryChoice === '0'}
                  onClick={() => setExpiryChoice('0')}
                >
                  {t.access.tokenExpiryNever}
                </Button>
                <Button
                  type="button"
                  size="sm"
                  variant={expiryChoice === 'custom' ? 'default' : 'outline'}
                  aria-pressed={expiryChoice === 'custom'}
                  onClick={() => setExpiryChoice('custom')}
                >
                  {t.access.tokenExpiryCustom}
                </Button>
              </div>

              {expiryChoice === 'custom' && (
                <div className="max-w-xs pt-1">
                  <Input
                    type="number"
                    min={1}
                    max={365}
                    value={customDays}
                    aria-label={t.access.tokenExpiryCustom}
                    onChange={(e) => setCustomDays(e.target.value)}
                    placeholder={t.access.tokenExpiryCustomPlaceholder}
                    required
                  />
                </div>
              )}
            </div>

            <DialogFooter>
              <Button type="button" variant="outline" onClick={resetAndClose} disabled={createTokenMut.isPending}>
                {t.status.cancel}
              </Button>
              <Button type="submit" disabled={createTokenMut.isPending || !tokenName.trim() || !isExpiryValid}>
                <Plus className="h-4 w-4" />
                <span>{t.access.createToken}</span>
              </Button>
            </DialogFooter>
          </form>
        ) : (
          <TokenCreatedRevealPanel plainToken={createdPlain} origin={origin} onClose={resetAndClose} />
        )}
      </DialogContent>
    </Dialog>
  )
}
