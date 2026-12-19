import { useEffect, useState } from 'react'
import { cn } from '@/lib/utils'

export interface UserAvatarProps {
  avatarUrl?: string | null
  displayName?: string | null
  username?: string | null
  size?: 'sm' | 'md' | 'lg'
  className?: string
}

const SIZE_CLASSES: Record<NonNullable<UserAvatarProps['size']>, string> = {
  sm: 'h-7 w-7 text-[11px]',
  md: 'h-9 w-9 text-xs',
  lg: 'h-11 w-11 text-sm',
}

function getInitials(displayName?: string | null, username?: string | null): string {
  const source = (displayName || username || '').trim()
  if (!source) return '?'
  const parts = source.split(/\s+/).filter(Boolean)
  if (parts.length >= 2) {
    return `${parts[0][0] ?? ''}${parts[1][0] ?? ''}`.toUpperCase()
  }
  const chars = Array.from(source)
  if (chars.length <= 2) return source.toUpperCase()
  return `${chars[0]}${chars[1]}`.toUpperCase()
}

export function UserAvatar({
  avatarUrl,
  displayName,
  username,
  size = 'md',
  className,
}: UserAvatarProps) {
  const [imgError, setImgError] = useState(false)

  useEffect(() => {
    setImgError(false)
  }, [avatarUrl])

  const altText = (displayName || username || '').trim()
  const showImage = Boolean(avatarUrl && avatarUrl.trim()) && !imgError

  if (showImage) {
    return (
      <img
        src={avatarUrl!}
        alt={altText}
        onError={() => setImgError(true)}
        className={cn(
          'rounded-full object-cover shrink-0 border border-[var(--app-border)] bg-[var(--app-surface-muted)]',
          SIZE_CLASSES[size],
          className,
        )}
      />
    )
  }

  return (
    <span
      aria-hidden="true"
      className={cn(
        'inline-flex items-center justify-center rounded-full shrink-0 border border-[var(--app-primary-border)] bg-[var(--app-primary-soft)] text-[var(--app-primary-text)] font-semibold select-none',
        SIZE_CLASSES[size],
        className,
      )}
    >
      {getInitials(displayName, username)}
    </span>
  )
}
