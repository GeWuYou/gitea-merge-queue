import { useMemo, useState } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { Shield, Users } from 'lucide-react'
import { api, type UserProfile, type UserRole } from '@/api/client'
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
import { DomainCard } from '@/components/ui/card'
import { AppSelect, EmptyState, Switch } from '@/components/ui/controls'
import { formatRelativeTime } from '@/lib/utils'
import { getMessages } from '@/locales'
import { formatUserSource } from '@/locales/runtimeMessages'
import { useUIStore } from '@/stores/uiStore'

export interface AccessUsersTabProps {
  users: readonly UserProfile[]
  isLoading: boolean
}

export function AccessUsersTab({ users, isLoading }: AccessUsersTabProps) {
  const { locale, showToast } = useUIStore()
  const t = getMessages(locale)
  const qc = useQueryClient()

  const [search, setSearch] = useState('')
  const [roleFilter, setRoleFilter] = useState('')
  const [statusFilter, setStatusFilter] = useState('')
  const [page, setPage] = useState(1)
  const [pageSize, setPageSize] = useState(20)

  const updateUserMut = useMutation({
    mutationFn: ({ id, role, disabled }: { id: string; role: UserRole; disabled: boolean }) =>
      api.updateUser(id, { role, disabled }),
    onSuccess: () => {
      showToast('success', t.access.userUpdated)
      void qc.invalidateQueries({ queryKey: ['access-users'] })
      void qc.invalidateQueries({ queryKey: ['auth'] })
    },
    onError: (e: Error) => showToast('error', resolveApiErrorMessage(e, t.apiErrors)),
  })

  const roleOptions = useMemo(
    () => [
      { value: 'viewer', label: t.access.roleViewer },
      { value: 'operator', label: t.access.roleOperator },
      { value: 'admin', label: t.access.roleAdmin },
    ],
    [t.access.roleAdmin, t.access.roleOperator, t.access.roleViewer],
  )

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
            ariaLabel={t.access.colRole}
            onValueChange={(nextRole) =>
              updateUserMut.mutate({ id: u.id, role: nextRole as UserRole, disabled: u.disabled })
            }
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

      <DomainCard title={t.access.tabUsers} icon={Shield} contentClassName="p-0">
        <AppListPanel
          className="border-0 shadow-none rounded-none"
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
              trailing={<AppTableColumnSettings controller={columnSettings} />}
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
                <div className="flex items-center gap-2">
                  <AppSelect
                    layout="inline"
                    value={u.role}
                    ariaLabel={`${t.access.colRole}: ${u.username}`}
                    onValueChange={(nextRole) =>
                      updateUserMut.mutate({ id: u.id, role: nextRole as UserRole, disabled: u.disabled })
                    }
                    options={roleOptions}
                    className="h-9 text-xs"
                  />
                  <Switch
                    checked={!u.disabled}
                    aria-label={`${t.access.colStatus}: ${u.username}`}
                    onCheckedChange={(enabled) => updateUserMut.mutate({ id: u.id, role: u.role, disabled: !enabled })}
                  />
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
      </DomainCard>
    </div>
  )
}
