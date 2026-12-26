import { Fragment, useMemo, useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Check, Minus, Pencil, Plus, ShieldCheck } from 'lucide-react'
import { api, type RoleRecord, type UserProfile } from '@/api/client'
import { resolveApiErrorMessage } from '@/api/clientError'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  AppScrollArea,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/controls'
import { useAuthCapabilities } from '@/lib/useAuthCapabilities'
import { getMessages } from '@/locales'
import { useUIStore } from '@/stores/uiStore'
import {
  buildFallbackRoles,
  FALLBACK_PERMISSIONS,
  getRoleBadgeVariant,
  getRoleDisplayName,
  groupPermissionsByDomain,
  type CapabilityKey,
} from './rbacCatalog'
import { RoleEditorForm, type RoleEditorPayload } from './RoleEditorForm'

export interface RolePermissionsDialogProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  users?: readonly UserProfile[]
}

type EditorState = { mode: 'create' } | { mode: 'edit'; role: RoleRecord } | null

export function RolePermissionsDialog({ open, onOpenChange, users = [] }: RolePermissionsDialogProps) {
  const { locale, showToast } = useUIStore()
  const t = getMessages(locale)
  const qc = useQueryClient()
  const { can } = useAuthCapabilities()
  const canManageRoles = can('users.manage')

  const [editorState, setEditorState] = useState<EditorState>(null)

  const rolesQuery = useQuery({
    queryKey: ['roles'],
    queryFn: api.fetchRoles,
    enabled: open,
    retry: false,
  })

  const permsQuery = useQuery({
    queryKey: ['permissions'],
    queryFn: api.fetchPermissions,
    enabled: open,
    retry: false,
  })

  const fallbackRoles = useMemo(() => buildFallbackRoles(users), [users])
  const roles = useMemo(
    () => (rolesQuery.data?.roles && rolesQuery.data.roles.length > 0 ? rolesQuery.data.roles : fallbackRoles),
    [fallbackRoles, rolesQuery.data?.roles],
  )
  const permissions = useMemo(
    () =>
      permsQuery.data?.permissions && permsQuery.data.permissions.length > 0
        ? permsQuery.data.permissions
        : FALLBACK_PERMISSIONS,
    [permsQuery.data?.permissions],
  )
  const domainGroups = useMemo(() => groupPermissionsByDomain(permissions), [permissions])

  const invalidateRbacQueries = () => {
    void qc.invalidateQueries({ queryKey: ['roles'] })
    void qc.invalidateQueries({ queryKey: ['users'] })
    void qc.invalidateQueries({ queryKey: ['access-users'] })
    void qc.invalidateQueries({ queryKey: ['auth'] })
  }

  const createRoleMut = useMutation({
    mutationFn: (payload: RoleEditorPayload) =>
      api.createRole({
        slug: payload.slug,
        name: payload.name,
        description: payload.description || undefined,
        permissions: payload.permissions,
      }),
    onSuccess: () => {
      showToast('success', t.access.roleCreatedToast)
      invalidateRbacQueries()
      setEditorState(null)
    },
    onError: (e: Error) => showToast('error', resolveApiErrorMessage(e, t.apiErrors)),
  })

  const updateRoleMut = useMutation({
    mutationFn: async ({ role, payload }: { role: RoleRecord; payload: RoleEditorPayload }) => {
      await api.updateRole(role.id, {
        slug: role.is_system ? undefined : payload.slug,
        name: payload.name,
        description: payload.description,
      })
      return api.setRolePermissions(role.id, payload.permissions)
    },
    onSuccess: () => {
      showToast('success', t.access.roleUpdatedToast)
      invalidateRbacQueries()
      setEditorState(null)
    },
    onError: (e: Error) => showToast('error', resolveApiErrorMessage(e, t.apiErrors)),
  })

  const deleteRoleMut = useMutation({
    mutationFn: (role: RoleRecord) => api.deleteRole(role.id),
    onSuccess: () => {
      showToast('success', t.access.roleDeletedToast)
      invalidateRbacQueries()
      setEditorState(null)
    },
    onError: (e: Error) => showToast('error', resolveApiErrorMessage(e, t.apiErrors)),
  })

  function handleOpenChange(nextOpen: boolean) {
    if (!nextOpen) setEditorState(null)
    onOpenChange(nextOpen)
  }

  const capDescriptions = t.access.cliAuth.capDescriptions as Record<CapabilityKey, string>
  const domainLabels = t.access.roleDomains as Record<string, string>
  const gridTemplateColumns = `minmax(14rem, 1.55fr) repeat(${roles.length}, minmax(8rem, 1fr))`

  return (
    <Dialog open={open} onOpenChange={handleOpenChange}>
      <DialogContent className="sm:w-[min(94vw,56rem)]" data-testid="role-permissions-dialog">
        <DialogHeader>
          <div className="flex flex-wrap items-start justify-between gap-3">
            <div className="space-y-1 min-w-0">
              <DialogTitle className="flex items-center gap-2">
                <ShieldCheck className="h-5 w-5 text-[var(--app-primary)] shrink-0" aria-hidden="true" />
                <span>{t.access.roleMatrixTitle}</span>
              </DialogTitle>
              <DialogDescription>{t.access.roleMatrixDesc}</DialogDescription>
            </div>
            {canManageRoles && editorState === null && (
              <Button
                type="button"
                size="sm"
                data-testid="create-role-btn"
                onClick={() => setEditorState({ mode: 'create' })}
              >
                <Plus className="h-4 w-4" />
                <span>{t.access.roleCreateBtn}</span>
              </Button>
            )}
          </div>
        </DialogHeader>

        {editorState !== null ? (
          <div className="mt-4">
            <RoleEditorForm
              key={editorState.mode === 'edit' ? editorState.role.id : 'create'}
              mode={editorState.mode}
              initialRole={editorState.mode === 'edit' ? editorState.role : undefined}
              permissions={permissions}
              saving={createRoleMut.isPending || updateRoleMut.isPending}
              deleting={deleteRoleMut.isPending}
              onBack={() => setEditorState(null)}
              onSubmit={(payload) => {
                if (editorState.mode === 'create') {
                  createRoleMut.mutate(payload)
                } else {
                  updateRoleMut.mutate({ role: editorState.role, payload })
                }
              }}
              onDelete={(role) => deleteRoleMut.mutate(role)}
            />
          </div>
        ) : (
          <div className="mt-4">
            <AppScrollArea
              orientation="horizontal"
              className="rounded-xl border border-[var(--app-border)] bg-[var(--app-surface)]"
            >
              <div role="table" aria-label={t.access.roleMatrixTitle} className="min-w-max">
                {/* Sticky Column Header Row */}
                <div
                  role="row"
                  style={{ gridTemplateColumns }}
                  className="sticky top-0 z-10 grid items-stretch border-b border-[var(--app-border)] bg-[var(--app-surface-muted)]"
                >
                  <div
                    role="columnheader"
                    className="sticky left-0 z-20 bg-[var(--app-surface-muted)] px-3.5 py-3 text-xs font-semibold uppercase tracking-wider text-[var(--app-fg-muted)] flex items-end"
                  >
                    {t.access.capabilityColumn}
                  </div>
                  {roles.map((role) => {
                    const roleName = getRoleDisplayName(role, t.access)
                    return (
                      <div
                        key={role.id}
                        role="columnheader"
                        data-testid={`matrix-role-col-${role.slug}`}
                        className="px-3 py-2.5 border-l border-[var(--app-border)] flex flex-col items-center justify-between gap-1.5 text-center"
                      >
                        <div className="flex flex-wrap items-center justify-center gap-1">
                          <Badge variant={getRoleBadgeVariant(role.slug)}>{roleName}</Badge>
                          <Badge variant="neutral" className="text-[10px] px-1.5 py-0">
                            {role.is_system ? t.access.roleSystemBadge : t.access.roleCustomBadge}
                          </Badge>
                        </div>
                        <div className="flex items-center gap-1.5">
                          <span className="text-[11px] text-[var(--app-fg-muted)] tabular-nums">
                            {t.access.roleMemberCount.replace('{count}', String(role.user_count))}
                          </span>
                          {canManageRoles && (
                            <Button
                              type="button"
                              variant="ghost"
                              size="iconSm"
                              className="h-9 w-9 sm:h-7 sm:w-7"
                              data-testid={`edit-role-btn-${role.slug}`}
                              aria-label={t.access.roleEditAria.replace('{name}', roleName)}
                              onClick={() => setEditorState({ mode: 'edit', role })}
                            >
                              <Pencil className="h-3.5 w-3.5" />
                            </Button>
                          )}
                        </div>
                      </div>
                    )
                  })}
                </div>

                {/* Grouped Capability Rows */}
                {domainGroups.map((group) => (
                  <Fragment key={group.domain}>
                    <div
                      role="row"
                      className="border-b border-[var(--app-border)] bg-[var(--app-surface-muted)]/35 px-3.5 py-1.5 text-[11px] font-semibold uppercase tracking-wider text-[var(--app-fg-faint)]"
                    >
                      <span role="rowheader">{domainLabels[group.domain] ?? group.domain}</span>
                    </div>
                    {group.permissions.map((perm) => {
                      const desc = capDescriptions[perm.key as CapabilityKey] || perm.description
                      return (
                        <div
                          key={perm.key}
                          role="row"
                          style={{ gridTemplateColumns }}
                          className="grid items-center border-b border-[var(--app-border)] last:border-b-0 hover:bg-[var(--app-surface-muted)]/25 transition-colors"
                        >
                          <div
                            role="rowheader"
                            className="sticky left-0 z-10 bg-[var(--app-surface)] px-3.5 py-2.5 min-w-0 space-y-0.5"
                          >
                            <div className="flex flex-wrap items-center gap-1.5">
                              <code className="font-mono text-xs font-medium text-[var(--app-fg)]">{perm.key}</code>
                              {perm.is_destructive && (
                                <Badge variant="warning" className="text-[10px] px-1.5 py-0">
                                  {t.access.rolePermDestructive}
                                </Badge>
                              )}
                            </div>
                            {desc && <p className="text-[11px] text-[var(--app-fg-muted)] leading-snug">{desc}</p>}
                          </div>
                          {roles.map((role) => {
                            const granted = role.permissions.includes(perm.key)
                            return (
                              <div
                                key={`${role.id}-${perm.key}`}
                                role="cell"
                                className="px-3 py-2.5 border-l border-[var(--app-border)] flex items-center justify-center"
                              >
                                {granted ? (
                                  <span className="inline-flex h-6 w-6 items-center justify-center rounded-full bg-[var(--app-success-soft)] text-[var(--app-success)]">
                                    <Check className="h-3.5 w-3.5" aria-hidden="true" />
                                    <span className="sr-only">{t.access.rolePermGranted}</span>
                                  </span>
                                ) : (
                                  <span className="inline-flex h-6 w-6 items-center justify-center text-[var(--app-fg-faint)]">
                                    <Minus className="h-3.5 w-3.5" aria-hidden="true" />
                                    <span className="sr-only">{t.access.rolePermDenied}</span>
                                  </span>
                                )}
                              </div>
                            )
                          })}
                        </div>
                      )
                    })}
                  </Fragment>
                ))}
              </div>
            </AppScrollArea>
          </div>
        )}
      </DialogContent>
    </Dialog>
  )
}
