/**
 * Runtime contracts that must stay backed by CSS custom properties rather than JS color maps.
 */

export interface RuntimeTokenContract {
  file: string
  forbiddenPattern: RegExp
  message: string
}

export const DESIGN_TOKEN_RUNTIME_CONTRACTS: readonly RuntimeTokenContract[] = [
  {
    file: 'src/stores/uiStore.ts',
    forbiddenPattern: /\bFAVICON_PALETTE\b/,
    message: 'uiStore.ts must read live CSS tokens instead of defining a duplicate FAVICON_PALETTE map',
  },
  {
    file: 'src/components/charts/useChartPalette.ts',
    forbiddenPattern: /\b(LIGHT_FALLBACK|DARK_FALLBACK)\b/,
    message: 'useChartPalette.ts must not duplicate hex tables in LIGHT_FALLBACK/DARK_FALLBACK',
  },
  {
    file: 'src/components/layout/AppShell.tsx',
    forbiddenPattern: /\bACCENT_SWATCHES\b/,
    message: 'AppShell.tsx must use shared <AppearanceMenu /> backed by --app-swatch-* tokens',
  },
]
