import { useMemo, useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Users } from 'lucide-react'
import { api, type UserProfile } from '@/api/client'
import { resolveApiErrorMessage } from '@/api/clientError'
import {
  AppDataTable,
  AppListFilterToolbar,
  AppListPanel,
  AppTableColumnSettings,
  useTableColumnSettings,
  type AppliedFilterChip,
  type DataTableColumn,
} from '@/components/data'
import { Badge } from '@/components/ui/badge'
import { AppSelect, EmptyState, Switch } from '@/components/ui/controls'
import { cn, formatRelativeTime } from '@/lib/utils'
import { getMessages } from '@/locales'
import { formatUserSource } from '@/locales/runtimeMessages'
import { useUIStore } from '@/stores/uiStore'
import { buildFallbackRoles, getRoleBadgeVariant, getRoleDescription, getRoleDisplayName } from './rbacCatalog'

export interface AccessUsersTabProps {
  users: readonly UserProfile[]
  isLoading: boolean
  isError?: boolean
  onRetry?: () => void
}

export function AccessUsersTab({ users, isLoading, isError, onRetry }: AccessUsersTabProps) {
  const { locale, showToast } = useUIStore()
  const t = getMessages(locale)
  const qc = useQueryClient()

  const [search, setSearch] = useState('')
  const [roleFilter, setRoleFilter] = useState('')
  const [statusFilter, setStatusFilter] = useState('')
  const [page, setPage] = useState(1)
  const [pageSize, setPageSize] = useState(20)

  const rolesQuery = useQuery({
    queryKey: ['roles'],
    queryFn: api.fetchRoles,
    retry: false,
  })

  const roles = useMemo(() => {
    const live = rolesQuery.data?.roles
    return live && live.length > 0 ? live : buildFallbackRoles(users)
  }, [rolesQuery.data?.roles, users])

  const updateUserMut = useMutation({
    mutationFn: ({ id, role, disabled }: { id: string; role: string; disabled: boolean }) =>
      api.updateUser(id, { role, disabled }),
    onSuccess: () => {
      showToast('success', t.access.userUpdated)
      void qc.invalidateQueries({ queryKey: ['access-users'] })
      void qc.invalidateQueries({ queryKey: ['roles'] })
      void qc.invalidateQueries({ queryKey: ['auth'] })
    },
    onError: (e: Error) => showToast('error', resolveApiErrorMessage(e, t.apiErrors)),
  })

  const roleOptions = useMemo(() => {
    const opts = roles.map((role) => ({
      value: role.slug,
      label: getRoleDisplayName(role, t.access),
    }))
    const seen = new Set(opts.map((o) => o.value))
    for (const u of users) {
      if (!seen.has(u.role)) {
        seen.add(u.role)
        opts.push({ value: u.role, label: u.role })
      }
    }
    return opts
  }, [roles, t.access, users])

  const filteredUsers = useMemo(() => {
    const q = search.trim().toLowerCase()
    return users.filter((u) => {
      if (roleFilter && u.role !== roleFilter) return false
      if (statusFilter === 'enabled' && u.disabled) return false
      if (statusFilter === 'disabled' && !u.disabled) return false
      if (!q) return true
      return u.username.toLowerCase().includes(q) || (u.display_name || '').toLowerCase().includes(q)
    })
  }, [roleFilter, search, statusFilter, users])

  const appliedFilters = useMemo<AppliedFilterChip[]>(() => {
    const chips: AppliedFilterChip[] = []
    if (search.trim()) {
      chips.push({
        key: 'search',
        label: t.access.colUser,
        value: search.trim(),
        onRemove: () => {
          setSearch('')
          setPage(1)
        },
      })
    }
    if (roleFilter) {
      const opt = roleOptions.find((o) => o.value === roleFilter)
      chips.push({
        key: 'role',
        label: t.access.colRole,
        value: opt?.label ?? roleFilter,
        onRemove: () => {
          setRoleFilter('')
          setPage(1)
        },
      })
    }
    if (statusFilter) {
      chips.push({
        key: 'status',
        label: t.access.colStatus,
        value: statusFilter === 'disabled' ? t.access.disabled : t.access.enabled,
        onRemove: () => {
          setStatusFilter('')
          setPage(1)
        },
      })
    }
    return chips
  }, [roleFilter, roleOptions, search, statusFilter, t.access])

  const columns = useMemo<DataTableColumn<UserProfile>[]>(
    () => [
      {
        key: 'user',
        label: t.access.colUser,
        pinned: true,
        render: (u) => (
          <>
            <div className="font-mono font-semibold text-[var(--app-fg)]">{u.username}</div>
            <div className="text-xs text-[var(--app-fg-muted)]">{u.display_name}</div>
          </>
        ),
      },
      {
        key: 'source',
        label: t.access.colSource,
        render: (u) => <Badge variant="neutral">{formatUserSource(u.source, t)}</Badge>,
      },
      {
        key: 'role',
        label: t.access.colRole,
        cellClassName: 'w-48',
        render: (u) => (
          <AppSelect
            layout="inline"
            value={u.role}
            ariaLabel={`${t.access.colRole}: ${u.username}`}
            onValueChange={(nextRole) => updateUserMut.mutate({ id: u.id, role: nextRole, disabled: u.disabled })}
            options={roleOptions}
            className="h-9 text-xs"
          />
        ),
      },
      {
        key: 'status',
        label: t.access.colStatus,
        render: (u) => (
          <label className="inline-flex items-center gap-2 text-xs text-[var(--app-fg-muted)] cursor-pointer">
            <Switch
              checked={!u.disabled}
              aria-label={`${t.access.colStatus}: ${u.username}`}
              onCheckedChange={(enabled) => updateUserMut.mutate({ id: u.id, role: u.role, disabled: !enabled })}
            />
            <span>{u.disabled ? t.access.disabled : t.access.enabled}</span>
          </label>
        ),
      },
      {
        key: 'last_login',
        label: t.access.colLastLogin,
        cellClassName: 'text-xs text-[var(--app-fg-muted)] tabular-nums whitespace-nowrap',
        render: (u) => (u.last_login_at ? formatRelativeTime(u.last_login_at, locale) : '—'),
      },
    ],
    [locale, roleOptions, t, updateUserMut],
  )

  const columnSettings = useTableColumnSettings('access-users', columns)

  return (
    <div className="space-y-4">
      <div className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-3 gap-3">
        {roles.map((role) => {
          const active = roleFilter === role.slug
          const label = getRoleDisplayName(role, t.access)
          const hint = getRoleDescription(role, t.access)
          return (
            <button
              key={role.id}
              type="button"
              data-testid={`role-filter-card-${role.slug}`}
              aria-pressed={active}
              onClick={() => {
                setRoleFilter((prev) => (prev === role.slug ? '' : role.slug))
                setPage(1)
              }}
              className={cn(
                'app-surface-card p-3.5 space-y-1.5 text-left transition-all cursor-pointer focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--app-ring)]',
                active
                  ? 'border-[var(--app-primary)] bg-[var(--app-primary-soft)]/45 shadow-xs'
                  : 'hover:border-[var(--app-border-strong)]',
              )}
            >
              <div className="flex flex-wrap items-center justify-between gap-2">
                <div className="flex flex-wrap items-center gap-1.5">
                  <Badge variant={getRoleBadgeVariant(role.slug)}>{label}</Badge>
                  {!role.is_system && (
                    <Badge variant="neutral" className="text-[10px] px-1.5 py-0">
                      {t.access.roleCustomBadge}
                    </Badge>
                  )}
                </div>
                <div className="flex items-center gap-1.5">
                  {active && (
                    <Badge variant="primary" className="text-[10px] px-1.5 py-0">
                      {t.access.roleFilterActive}
                    </Badge>
                  )}
                  <Badge variant="neutral" className="tabular-nums">
                    {t.access.roleMemberCount.replace('{count}', String(role.user_count))}
                  </Badge>
                </div>
              </div>
              {hint && <p className="text-xs text-[var(--app-fg-muted)] leading-relaxed">{hint}</p>}
            </button>
          )
        })}
      </div>

      <AppListPanel
        toolbar={
          <AppListFilterToolbar
            searchValue={search}
            onSearchChange={(val) => {
              setSearch(val)
              setPage(1)
            }}
            searchPlaceholder={t.access.searchUsersPlaceholder}
            filters={
              <>
                <AppSelect
                  layout="compact"
                  value={roleFilter}
                  onValueChange={(v) => {
                    setRoleFilter(v)
                    setPage(1)
                  }}
                  ariaLabel={t.access.colRole}
                  options={[{ value: '', label: t.access.filterRoleAll }, ...roleOptions]}
                />
                <AppSelect
                  layout="compact"
                  value={statusFilter}
                  onValueChange={(v) => {
                    setStatusFilter(v)
                    setPage(1)
                  }}
                  ariaLabel={t.access.colStatus}
                  options={[
                    { value: '', label: t.access.filterStatusAll },
                    { value: 'enabled', label: t.access.enabled },
                    { value: 'disabled', label: t.access.disabled },
                  ]}
                />
              </>
            }
            countBadge={`${filteredUsers.length} / ${users.length}`}
            trailing={<AppTableColumnSettings controller={columnSettings} hideBelow="lg" />}
            appliedFilters={appliedFilters}
            onResetAll={() => {
              setSearch('')
              setRoleFilter('')
              setStatusFilter('')
              setPage(1)
            }}
          />
        }
      >
        <AppDataTable
          columns={columns}
          columnSettings={columnSettings}
          rows={filteredUsers}
          rowKey={(u) => u.id}
          loading={isLoading && users.length === 0}
          error={isError ? t.status.loadFailed : undefined}
          onRetry={onRetry}
          empty={<EmptyState icon={Users} title={t.access.emptyUsers} />}
          mobileCardsTestId="access-users-mobile-cards"
          renderMobileCard={(u) => (
            <article className="rounded-xl border border-[var(--app-border)] bg-[var(--app-surface-muted)]/35 p-3.5 space-y-3">
              <div className="flex items-center justify-between gap-2">
                <div className="min-w-0">
                  <div className="font-mono text-sm font-semibold text-[var(--app-fg)] truncate">{u.username}</div>
                  <div className="text-xs text-[var(--app-fg-muted)] truncate">{u.display_name}</div>
                </div>
                <Badge variant="neutral">{formatUserSource(u.source, t)}</Badge>
              </div>
              <div className="flex flex-wrap items-center justify-between gap-2">
                <AppSelect
                  layout="inline"
                  value={u.role}
                  ariaLabel={`${t.access.colRole}: ${u.username}`}
                  onValueChange={(nextRole) => updateUserMut.mutate({ id: u.id, role: nextRole, disabled: u.disabled })}
                  options={roleOptions}
                  className="h-9 text-xs"
                />
                <label className="inline-flex items-center gap-2 text-xs text-[var(--app-fg-muted)] cursor-pointer shrink-0">
                  <Switch
                    checked={!u.disabled}
                    aria-label={`${t.access.colStatus}: ${u.username}`}
                    onCheckedChange={(enabled) => updateUserMut.mutate({ id: u.id, role: u.role, disabled: !enabled })}
                  />
                  <span>{u.disabled ? t.access.disabled : t.access.enabled}</span>
                </label>
              </div>
              <div className="text-[11px] text-[var(--app-fg-faint)] tabular-nums">
                {t.access.colLastLogin}: {u.last_login_at ? formatRelativeTime(u.last_login_at, locale) : '—'}
              </div>
            </article>
          )}
          pagination={{
            mode: 'client',
            page,
            pageSize,
            onPageChange: setPage,
            onPageSizeChange: (nextSize) => {
              setPageSize(nextSize)
              setPage(1)
            },
          }}
        />
      </AppListPanel>
    </div>
  )
}
