import { useId } from 'react'
import { cn } from '@/lib/utils'

export interface BrandMarkProps {
  className?: string
  ariaLabel?: string
}

export function BrandMark({ className, ariaLabel }: BrandMarkProps) {
  const rawId = useId()
  const gradId = `mergerail-brand-grad-${rawId.replace(/:/g, '')}`

  return (
    <svg
      viewBox="0 0 36 36"
      fill="none"
      xmlns="http://www.w3.org/2000/svg"
      className={cn('h-9 w-9 shrink-0 rounded-[10px]', className)}
      role={ariaLabel ? 'img' : undefined}
      aria-label={ariaLabel}
      aria-hidden={ariaLabel ? undefined : true}
    >
      <defs>
        <linearGradient id={gradId} x1="0" y1="0" x2="36" y2="36" gradientUnits="userSpaceOnUse">
          <stop offset="0%" style={{ stopColor: 'var(--app-primary)' }} />
          <stop
            offset="100%"
            style={{
              stopColor: 'color-mix(in srgb, var(--app-primary) 70%, var(--app-accent-secondary))',
            }}
          />
        </linearGradient>
      </defs>

      {/* Rounded squircle badge */}
      <rect x="0.5" y="0.5" width="35" height="35" rx="9" fill={`url(#${gradId})`} />
      <rect
        x="1"
        y="1"
        width="34"
        height="34"
        rx="8.5"
        style={{ stroke: 'var(--app-on-primary)' }}
        strokeOpacity="0.18"
        strokeWidth="1"
      />

      {/* Two parallel branch rails converging smoothly through a merge node onto a main rail */}
      <path
        d="M12 9.5V13C12 16.5 18 16 18 19.5M24 9.5V13C24 16.5 18 16 18 19.5M18 19.5V27.5"
        style={{ stroke: 'var(--app-on-primary)' }}
        strokeWidth="2.5"
        strokeLinecap="round"
        strokeLinejoin="round"
      />
      <circle cx="12" cy="9.5" r="2.1" style={{ fill: 'var(--app-on-primary)' }} />
      <circle cx="24" cy="9.5" r="2.1" style={{ fill: 'var(--app-on-primary)' }} />
      <circle
        cx="18"
        cy="19.5"
        r="2.9"
        fill={`url(#${gradId})`}
        style={{ stroke: 'var(--app-on-primary)' }}
        strokeWidth="2.3"
      />
      <circle cx="18" cy="27.5" r="2.1" style={{ fill: 'var(--app-on-primary)' }} />
    </svg>
  )
}
