import { useId } from 'react'
import { cn } from '@/lib/utils'
import { BRAND_MARK_PATHS, BRAND_MARK_VIEWBOX } from './brandMarkGeometry'

export interface BrandMarkProps {
  className?: string
  ariaLabel?: string
}

export function BrandMark({ className, ariaLabel }: BrandMarkProps) {
  const rawId = useId()
  const suffix = rawId.replace(/:/g, '')
  const bgGradId = `mergerail-brand-grad-${suffix}`
  const sheenGradId = `mergerail-brand-sheen-${suffix}`

  return (
    <svg
      viewBox={BRAND_MARK_VIEWBOX}
      fill="none"
      xmlns="http://www.w3.org/2000/svg"
      className={cn('h-9 w-9 shrink-0 rounded-[10px]', className)}
      role={ariaLabel ? 'img' : undefined}
      aria-label={ariaLabel}
      aria-hidden={ariaLabel ? undefined : true}
    >
      <defs>
        <linearGradient id={bgGradId} x1="3" y1="2" x2="37" y2="38" gradientUnits="userSpaceOnUse">
          <stop offset="0%" style={{ stopColor: 'var(--app-primary)' }} />
          <stop
            offset="100%"
            style={{
              stopColor: 'color-mix(in srgb, var(--app-primary) 58%, var(--app-accent-secondary))',
            }}
          />
        </linearGradient>
        <linearGradient id={sheenGradId} x1="4" y1="2" x2="26" y2="24" gradientUnits="userSpaceOnUse">
          <stop offset="0%" style={{ stopColor: 'var(--app-on-primary)', stopOpacity: 0.24 }} />
          <stop offset="65%" style={{ stopColor: 'var(--app-on-primary)', stopOpacity: 0 }} />
        </linearGradient>
      </defs>

      {/* Rounded squircle badge with subtle top-left specular sheen & 1px glass inner rim */}
      <rect x="0.75" y="0.75" width="38.5" height="38.5" rx="10.5" fill={`url(#${bgGradId})`} />
      <rect x="0.75" y="0.75" width="38.5" height="38.5" rx="10.5" fill={`url(#${sheenGradId})`} />
      <rect
        x="1.25"
        y="1.25"
        width="37.5"
        height="37.5"
        rx="10"
        style={{ stroke: 'var(--app-on-primary)' }}
        strokeOpacity="0.22"
        strokeWidth="1"
      />

      {/* Converging S-curve switch rail with optical negative-space separation */}
      <path
        d={BRAND_MARK_PATHS.switchRail}
        style={{ stroke: 'var(--app-on-primary)' }}
        strokeOpacity="0.76"
        strokeWidth="3.3"
        strokeLinecap="round"
      />

      {/* Bold main rail ascending into a forward chevron railhead */}
      <path
        d={BRAND_MARK_PATHS.mainRail}
        style={{ stroke: 'var(--app-on-primary)' }}
        strokeWidth="3.5"
        strokeLinecap="round"
      />
      <path
        d={BRAND_MARK_PATHS.railhead}
        style={{ stroke: 'var(--app-on-primary)' }}
        strokeWidth="3.3"
        strokeLinecap="round"
        strokeLinejoin="round"
      />
    </svg>
  )
}
