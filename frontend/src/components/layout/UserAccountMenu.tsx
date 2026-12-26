import { useNavigate } from 'react-router-dom'
import { ChevronDown, Fingerprint, KeyRound, Laptop, LogOut, Shield } from 'lucide-react'
import type { UserProfile, UserRole } from '@/api/client'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { UserAvatar } from '@/components/ui/UserAvatar'
import { getMessages } from '@/locales'
import { useUIStore } from '@/stores/uiStore'

export interface UserAccountMenuProps {
  user?: UserProfile
  onLogout: () => void | Promise<void>
}

export function UserAccountMenu({ user, onLogout }: UserAccountMenuProps) {
  const locale = useUIStore((s) => s.locale)
  const t = getMessages(locale)
  const navigate = useNavigate()

  const displayName = (user?.display_name || user?.username || t.access.roleAdmin).trim()
  const username = user?.username || 'admin'
  const role: UserRole = user?.role ?? 'admin'

  const roleLabel =
    role === 'admin'
      ? t.access.roleAdmin
      : role === 'operator'
        ? t.access.roleOperator
        : role === 'viewer'
          ? t.access.roleViewer
          : role

  const roleVariant = role === 'admin' ? 'primary' : role === 'operator' ? 'info' : 'neutral'

  const sourceLabel =
    user?.source === 'gitea_oauth'
      ? t.access.sourceGiteaOAuth
      : user?.source === 'forgejo_oauth'
        ? t.access.sourceForgejoOAuth
        : user?.source === 'github_oauth'
          ? t.access.sourceGitHubOAuth
          : user?.source === 'gitlab_oauth'
            ? t.access.sourceGitLabOAuth
            : user?.source === 'admin_token'
              ? t.access.sourceAdminToken
              : user?.source || t.access.sourceAdminToken

  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <Button variant="ghost" size="sm" aria-label={t.nav.accountMenu} className="h-9 gap-2 px-1.5 sm:px-2">
          <UserAvatar size="sm" avatarUrl={user?.avatar_url} displayName={user?.display_name} username={username} />
          <span className="hidden sm:inline max-w-[120px] truncate text-xs font-medium text-[var(--app-fg)]">
            {displayName}
          </span>
          <ChevronDown className="h-3.5 w-3.5 text-[var(--app-fg-muted)] shrink-0" />
        </Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end" className="w-64 p-1.5">
        <div className="flex items-center gap-2.5 px-2 py-2">
          <UserAvatar size="md" avatarUrl={user?.avatar_url} displayName={user?.display_name} username={username} />
          <div className="min-w-0 flex-1 space-y-0.5">
            <div className="text-sm font-semibold text-[var(--app-fg)] truncate">{displayName}</div>
            <div className="text-xs font-mono text-[var(--app-fg-muted)] truncate">@{username}</div>
            <div className="flex items-center flex-wrap gap-1.5 pt-1">
              <Badge variant={roleVariant} className="text-[10px] px-1.5 py-0">
                {roleLabel}
              </Badge>
              <span className="text-[10px] text-[var(--app-fg-faint)] truncate">{sourceLabel}</span>
            </div>
          </div>
        </div>

        <DropdownMenuSeparator />

        <DropdownMenuItem onSelect={() => navigate('/access')}>
          <Shield className="h-4 w-4 text-[var(--app-fg-muted)] shrink-0" />
          <span className="truncate">{t.nav.access}</span>
        </DropdownMenuItem>
        <DropdownMenuItem onSelect={() => navigate('/access?tab=sessions')}>
          <Laptop className="h-4 w-4 text-[var(--app-fg-muted)] shrink-0" />
          <span className="truncate">{t.access.tabSessions}</span>
        </DropdownMenuItem>
        <DropdownMenuItem onSelect={() => navigate('/access?tab=passkeys')}>
          <Fingerprint className="h-4 w-4 text-[var(--app-fg-muted)] shrink-0" />
          <span className="truncate">{t.access.tabPasskeys}</span>
        </DropdownMenuItem>
        <DropdownMenuItem onSelect={() => navigate('/access?tab=tokens')}>
          <KeyRound className="h-4 w-4 text-[var(--app-fg-muted)] shrink-0" />
          <span className="truncate">{t.access.tabTokens}</span>
        </DropdownMenuItem>

        <DropdownMenuSeparator />

        <DropdownMenuItem destructive onSelect={() => void onLogout()}>
          <LogOut className="h-4 w-4 shrink-0" />
          <span>{t.status.signOut}</span>
        </DropdownMenuItem>
      </DropdownMenuContent>
    </DropdownMenu>
  )
}
