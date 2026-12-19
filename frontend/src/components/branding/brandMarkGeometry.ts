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

export function renderBrandMarkSvgString(palette: BrandMarkPalette): string {
  const { primary, secondary, onPrimary } = palette
  return [
    `<svg xmlns="http://www.w3.org/2000/svg" viewBox="${BRAND_MARK_VIEWBOX}" fill="none">`,
    '<defs>',
    '<linearGradient id="mr-bg" x1="3" y1="2" x2="37" y2="38" gradientUnits="userSpaceOnUse">',
    `<stop offset="0%" stop-color="${primary}"/>`,
    `<stop offset="100%" stop-color="${secondary}"/>`,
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
