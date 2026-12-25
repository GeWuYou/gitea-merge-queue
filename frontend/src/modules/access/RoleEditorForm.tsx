import { useMemo, useState } from 'react'
import { ArrowLeft, Lock, Trash2 } from 'lucide-react'
import type { PermissionDefinition, RoleRecord } from '@/api/client'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { AppCheckbox } from '@/components/ui/checkbox'
import { DialogFooter, Input, Label } from '@/components/ui/controls'
import { getMessages } from '@/locales'
import { useUIStore } from '@/stores/uiStore'
import { getRoleDisplayName, groupPermissionsByDomain, type CapabilityKey } from './rbacCatalog'

export interface RoleEditorPayload {
  slug: string
  name: string
  description: string
  permissions: string[]
}

export interface RoleEditorFormProps {
  mode: 'create' | 'edit'
  initialRole?: RoleRecord
  permissions: readonly PermissionDefinition[]
  saving: boolean
  deleting: boolean
  onBack: () => void
  onSubmit: (payload: RoleEditorPayload) => void
  onDelete?: (role: RoleRecord) => void
}

const SLUG_PATTERN = /^[a-z0-9][a-z0-9_-]{1,47}$/

export function RoleEditorForm({
  mode,
  initialRole,
  permissions,
  saving,
  deleting,
  onBack,
  onSubmit,
  onDelete,
}: RoleEditorFormProps) {
  const { locale } = useUIStore()
  const t = getMessages(locale)

  const isSystem = Boolean(initialRole?.is_system)
  const isBuiltInAdmin = initialRole?.slug === 'admin'

  const [slug, setSlug] = useState(initialRole?.slug ?? '')
  const [name, setName] = useState(initialRole?.name ?? '')
  const [description, setDescription] = useState(initialRole?.description ?? '')
  const [selectedPerms, setSelectedPerms] = useState<string[]>(() => initialRole?.permissions ?? ['dashboard.read'])
  const [confirmingDelete, setConfirmingDelete] = useState(false)

  const domainGroups = useMemo(() => groupPermissionsByDomain(permissions), [permissions])
  const normalizedSlug = slug.trim().toLowerCase()
  const isSlugValid = isSystem || SLUG_PATTERN.test(normalizedSlug)
  const isNameValid = name.trim().length > 0
  const canSubmit = isSlugValid && isNameValid && !saving && !deleting

  const capDescriptions = t.access.cliAuth.capDescriptions as Record<CapabilityKey, string>
  const domainLabels = t.access.roleDomains as Record<string, string>

  function togglePerm(key: string) {
    if (isBuiltInAdmin && key === 'users.manage') return
    setSelectedPerms((prev) => (prev.includes(key) ? prev.filter((item) => item !== key) : [...prev, key]))
  }

  const displayName = initialRole ? getRoleDisplayName(initialRole, t.access) : ''
  const inUse = Boolean(initialRole && initialRole.user_count > 0)

  return (
    <form
      data-testid="role-editor-form"
      onSubmit={(e) => {
        e.preventDefault()
        if (!canSubmit) return
        const nextPerms =
          isBuiltInAdmin && !selectedPerms.includes('users.manage') ? [...selectedPerms, 'users.manage'] : selectedPerms
        onSubmit({
          slug: normalizedSlug,
          name: name.trim(),
          description: description.trim(),
          permissions: nextPerms,
        })
      }}
      className="space-y-4"
    >
      <div className="flex flex-wrap items-center justify-between gap-2 pb-2 border-b border-[var(--app-border)]">
        <div className="flex items-center gap-2 min-w-0">
          <Button type="button" variant="ghost" size="sm" onClick={onBack} disabled={saving || deleting}>
            <ArrowLeft className="h-3.5 w-3.5" />
            <span>{t.access.roleFormBackToMatrix}</span>
          </Button>
          <span className="text-sm font-semibold text-[var(--app-fg)] truncate">
            {mode === 'create'
              ? t.access.roleFormCreateTitle
              : t.access.roleFormEditTitle.replace('{name}', displayName)}
          </span>
        </div>
        {initialRole && (
          <Badge variant={isSystem ? 'info' : 'neutral'}>
            {isSystem ? t.access.roleSystemBadge : t.access.roleCustomBadge}
          </Badge>
        )}
      </div>

      <div className="grid grid-cols-1 sm:grid-cols-2 gap-3.5">
        <div className="space-y-1.5">
          <Label htmlFor="role-editor-slug">{t.access.roleFormSlugLabel}</Label>
          <Input
            id="role-editor-slug"
            value={slug}
            onChange={(e) => setSlug(e.target.value)}
            placeholder={t.access.roleFormSlugPlaceholder}
            disabled={isSystem || saving || deleting}
            required
          />
          <p className="text-[11px] text-[var(--app-fg-muted)]">
            {isSystem ? t.access.roleFormSlugProtectedHint : t.access.roleFormSlugHint}
          </p>
        </div>

        <div className="space-y-1.5">
          <Label htmlFor="role-editor-name">{t.access.roleFormNameLabel}</Label>
          <Input
            id="role-editor-name"
            value={name}
            onChange={(e) => setName(e.target.value)}
            placeholder={t.access.roleFormNamePlaceholder}
            disabled={saving || deleting}
            required
          />
        </div>
      </div>

      <div className="space-y-1.5">
        <Label htmlFor="role-editor-desc">{t.access.roleFormDescLabel}</Label>
        <Input
          id="role-editor-desc"
          value={description}
          onChange={(e) => setDescription(e.target.value)}
          placeholder={t.access.roleFormDescPlaceholder}
          disabled={saving || deleting}
        />
      </div>

      <div className="space-y-2.5">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <Label>{t.access.roleFormPermsLabel}</Label>
          {isBuiltInAdmin && (
            <span className="inline-flex items-center gap-1 text-[11px] text-[var(--app-fg-muted)]">
              <Lock className="h-3 w-3 shrink-0" aria-hidden="true" />
              <span>{t.access.roleFormAdminLockHint}</span>
            </span>
          )}
        </div>

        <div className="space-y-3 rounded-xl border border-[var(--app-border)] bg-[var(--app-surface-muted)]/35 p-3">
          {domainGroups.map((group) => (
            <div key={group.domain} className="space-y-1.5">
              <div className="text-[11px] font-semibold uppercase tracking-wider text-[var(--app-fg-faint)]">
                {domainLabels[group.domain] ?? group.domain}
              </div>
              <div className="grid grid-cols-1 sm:grid-cols-2 gap-2">
                {group.permissions.map((perm) => {
                  const locked = isBuiltInAdmin && perm.key === 'users.manage'
                  const checked = locked || selectedPerms.includes(perm.key)
                  const desc = capDescriptions[perm.key as CapabilityKey] || perm.description
                  const checkboxId = `role-perm-${perm.key.replace('.', '-')}`
                  return (
                    <div
                      key={perm.key}
                      className="flex items-start gap-2.5 rounded-lg border border-[var(--app-border)] bg-[var(--app-surface)] px-2.5 py-2"
                    >
                      <AppCheckbox
                        id={checkboxId}
                        checked={checked}
                        disabled={locked || saving || deleting}
                        onCheckedChange={() => togglePerm(perm.key)}
                        ariaLabel={perm.key}
                        className="mt-0.5"
                      />
                      <label htmlFor={checkboxId} className="min-w-0 flex-1 space-y-0.5 cursor-pointer">
                        <div className="flex flex-wrap items-center gap-1.5">
                          <span className="font-mono text-xs font-medium text-[var(--app-fg)]">{perm.key}</span>
                          {perm.is_destructive && (
                            <Badge variant="warning" className="text-[10px] px-1.5 py-0">
                              {t.access.rolePermDestructive}
                            </Badge>
                          )}
                        </div>
                        {desc && <p className="text-[11px] text-[var(--app-fg-muted)] leading-snug">{desc}</p>}
                      </label>
                    </div>
                  )
                })}
              </div>
            </div>
          ))}
        </div>
      </div>

      {mode === 'edit' && initialRole && !isSystem && onDelete && (
        <div className="rounded-xl border border-[var(--app-border)] bg-[var(--app-surface-muted)]/40 px-3.5 py-2.5">
          {!confirmingDelete ? (
            <div className="flex flex-wrap items-center justify-between gap-2">
              <span className="text-xs text-[var(--app-fg-muted)]">
                {inUse
                  ? t.access.roleDeleteInUseHint.replace('{count}', String(initialRole.user_count))
                  : t.access.roleDeleteConfirm.replace('{name}', displayName)}
              </span>
              <Button
                type="button"
                variant="danger"
                size="sm"
                data-testid="role-delete-trigger"
                disabled={inUse || saving || deleting}
                onClick={() => setConfirmingDelete(true)}
              >
                <Trash2 className="h-3.5 w-3.5" />
                <span>{t.access.roleDeleteBtn}</span>
              </Button>
            </div>
          ) : (
            <div className="flex flex-wrap items-center justify-between gap-2">
              <span className="text-xs font-medium text-[var(--app-danger)]">
                {t.access.roleDeleteConfirm.replace('{name}', displayName)}
              </span>
              <div className="flex items-center gap-2 shrink-0">
                <Button
                  type="button"
                  variant="outline"
                  size="sm"
                  disabled={deleting}
                  onClick={() => setConfirmingDelete(false)}
                >
                  {t.status.cancel}
                </Button>
                <Button
                  type="button"
                  variant="dangerSolid"
                  size="sm"
                  data-testid="role-delete-confirm"
                  disabled={deleting}
                  onClick={() => onDelete(initialRole)}
                >
                  {t.access.roleDeleteBtn}
                </Button>
              </div>
            </div>
          )}
        </div>
      )}

      <DialogFooter>
        <Button type="button" variant="outline" onClick={onBack} disabled={saving || deleting}>
          {t.status.cancel}
        </Button>
        <Button type="submit" data-testid="role-editor-submit" disabled={!canSubmit}>
          {mode === 'create' ? t.access.roleFormCreateSubmit : t.access.roleFormSave}
        </Button>
      </DialogFooter>
    </form>
  )
}
