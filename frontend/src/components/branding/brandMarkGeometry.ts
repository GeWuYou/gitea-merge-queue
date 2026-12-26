/**
 * Single source of truth for the MergeRail "Precision Switch Rail" brand mark geometry.
 * Shared across the inline React <BrandMark />, dynamic runtime SVG favicon, and static
 * docs/public asset exporter so all surfaces stay pixel-identical and theme-reactive.
 */

export const BRAND_MARK_VIEWBOX = '0 0 40 40'

export const BRAND_MARK_PATHS = {
  /** Solid vertical main rail ascending into the forward railhead */
  mainRail: 'M14.8 30.2V11.2',
  /** Crisp forward-pointing chevron railhead crowning the main rail */
  railhead: 'M10.2 14.8L14.8 10L19.4 14.8',
  /** Smooth S-curve switch rail converging onto the main rail with an optical negative-space notch */
  switchRail: 'M27.8 30.2V26.8C27.8 22.8 24.4 21.8 20.2 20.2',
} as const

export interface BrandMarkPalette {
  primary: string
  secondary: string
  onPrimary: string
}

function parseHexRgb(hex: string): [number, number, number] | null {
  const clean = hex.trim().replace(/^#/, '')
  if (!/^[0-9a-fA-F]{6}$/.test(clean)) return null
  return [
    Number.parseInt(clean.slice(0, 2), 16),
    Number.parseInt(clean.slice(2, 4), 16),
    Number.parseInt(clean.slice(4, 6), 16),
  ]
}

/**
 * Computes the sRGB linear interpolation matching BrandMark.tsx's
 * `color-mix(in srgb, var(--app-primary) 58%, var(--app-accent-secondary))`.
 */
export function mixHexSrgb(hexA: string, hexB: string, weightA: number): string {
  const rgbA = parseHexRgb(hexA)
  const rgbB = parseHexRgb(hexB)
  if (!rgbA || !rgbB) return hexB
  const weightB = 1 - weightA
  const parts = rgbA.map((channel, idx) =>
    Math.round(channel * weightA + rgbB[idx] * weightB)
      .toString(16)
      .padStart(2, '0'),
  )
  return `#${parts.join('')}`
}

export function renderBrandMarkSvgString(palette: BrandMarkPalette): string {
  const { primary, secondary, onPrimary } = palette
  const gradientEnd = mixHexSrgb(primary, secondary, 0.58)
  return [
    `<svg xmlns="http://www.w3.org/2000/svg" viewBox="${BRAND_MARK_VIEWBOX}" fill="none">`,
    '<defs>',
    '<linearGradient id="mr-bg" x1="3" y1="2" x2="37" y2="38" gradientUnits="userSpaceOnUse">',
    `<stop offset="0%" stop-color="${primary}"/>`,
    `<stop offset="100%" stop-color="${gradientEnd}"/>`,
    '</linearGradient>',
    '<linearGradient id="mr-sheen" x1="4" y1="2" x2="26" y2="24" gradientUnits="userSpaceOnUse">',
    `<stop offset="0%" stop-color="${onPrimary}" stop-opacity="0.24"/>`,
    `<stop offset="65%" stop-color="${onPrimary}" stop-opacity="0"/>`,
    '</linearGradient>',
    '</defs>',
    '<rect x="0.75" y="0.75" width="38.5" height="38.5" rx="10.5" fill="url(#mr-bg)"/>',
    '<rect x="0.75" y="0.75" width="38.5" height="38.5" rx="10.5" fill="url(#mr-sheen)"/>',
    `<rect x="1.25" y="1.25" width="37.5" height="37.5" rx="10" stroke="${onPrimary}" stroke-opacity="0.22" stroke-width="1"/>`,
    `<path d="${BRAND_MARK_PATHS.switchRail}" stroke="${onPrimary}" stroke-opacity="0.76" stroke-width="3.3" stroke-linecap="round"/>`,
    `<path d="${BRAND_MARK_PATHS.mainRail}" stroke="${onPrimary}" stroke-width="3.5" stroke-linecap="round"/>`,
    `<path d="${BRAND_MARK_PATHS.railhead}" stroke="${onPrimary}" stroke-width="3.3" stroke-linecap="round" stroke-linejoin="round"/>`,
    '</svg>',
  ].join('')
}
