/**
 * MergeRail Design Token Governance Policy (Single Color Authority).
 * All palette colors live exclusively in src/styles/tokens.css.
 */

export const TOKEN_AUTHORITY_FILES = new Set(['src/styles/tokens.css'])

/**
 * Narrow documented non-CSS exemptions (e.g. WebGL transparent clearColor(0x000000, 0)).
 */
export const NON_CSS_COLOR_EXEMPT_PATTERNS: readonly { file: string; linePattern: RegExp }[] = [
  {
    file: 'src/components/layout/AuthParticleStage.tsx',
    linePattern: /renderer\.setClearColor\(0x000000,\s*0\)/,
  },
]

export const TAILWIND_RAW_COLOR_NAMES = [
  'slate',
  'gray',
  'zinc',
  'neutral',
  'stone',
  'red',
  'orange',
  'amber',
  'yellow',
  'lime',
  'green',
  'emerald',
  'teal',
  'cyan',
  'sky',
  'blue',
  'indigo',
  'violet',
  'purple',
  'fuchsia',
  'pink',
  'rose',
  'white',
  'black',
] as const

export const TAILWIND_COLOR_PREFIXES = [
  'bg',
  'text',
  'border',
  'ring',
  'fill',
  'stroke',
  'from',
  'via',
  'to',
  'decoration',
  'accent',
  'caret',
  'outline',
  'divide',
] as const
