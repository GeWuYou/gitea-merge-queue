import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import { spawn, spawnSync } from 'node:child_process'
import { fileURLToPath } from 'node:url'
import { renderBrandMarkSvgString, type BrandMarkPalette } from '../src/components/branding/brandMarkGeometry.ts'

const __dirname = path.dirname(fileURLToPath(import.meta.url))
const FRONTEND_DIR = path.resolve(__dirname, '..')
const REPO_ROOT = path.resolve(FRONTEND_DIR, '..')
const TOKENS_PATH = path.join(FRONTEND_DIR, 'src/styles/tokens.css')

function extractBlock(css: string, selectorRegex: RegExp): string {
  const match = css.match(selectorRegex)
  if (!match || match.index === undefined) {
    throw new Error(`Could not find selector matching ${selectorRegex} in ${TOKENS_PATH}`)
  }
  const openIdx = css.indexOf('{', match.index)
  let depth = 0
  for (let i = openIdx; i < css.length; i++) {
    if (css[i] === '{') depth++
    else if (css[i] === '}') {
      depth--
      if (depth === 0) return css.slice(openIdx + 1, i)
    }
  }
  throw new Error(`Unclosed CSS block for ${selectorRegex}`)
}

function readVarOptional(block: string, name: string): string | null {
  const re = new RegExp(`${name.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')}\\s*:\\s*([^;]+);`)
  const m = block.match(re)
  return m ? m[1].trim() : null
}

function readVar(block: string, name: string): string {
  const value = readVarOptional(block, name)
  if (!value) throw new Error(`Missing CSS token ${name} in ${TOKENS_PATH}`)
  return value
}

const ACCENT_PRESETS = ['cobalt', 'sakura', 'astral', 'emerald'] as const
type AccentPreset = (typeof ACCENT_PRESETS)[number]

function readThemePalette(css: string, mode: 'light' | 'dark', accent: AccentPreset = 'cobalt'): BrandMarkPalette {
  const baseBlock =
    mode === 'light'
      ? extractBlock(css, /:root\s*\{/)
      : extractBlock(css, /:root\[data-theme=['"]dark['"]\]/)
  if (accent === 'cobalt') {
    return {
      primary: readVar(baseBlock, '--app-primary'),
      secondary: readVar(baseBlock, '--app-accent-secondary'),
      onPrimary: readVar(baseBlock, '--app-on-primary'),
    }
  }
  const accentRegex =
    mode === 'light'
      ? new RegExp(`:root\\[data-accent=['"]${accent}['"]\\]\\s*\\{`)
      : new RegExp(`:root\\[data-theme=['"]dark['"]\\]\\[data-accent=['"]${accent}['"]\\]`)
  const accentBlock = extractBlock(css, accentRegex)
  return {
    primary: readVarOptional(accentBlock, '--app-primary') ?? readVar(baseBlock, '--app-primary'),
    secondary: readVarOptional(accentBlock, '--app-accent-secondary') ?? readVar(baseBlock, '--app-accent-secondary'),
    onPrimary: readVarOptional(accentBlock, '--app-on-primary') ?? readVar(baseBlock, '--app-on-primary'),
  }
}

function findChromiumBinary(): string | null {
  const candidates = [
    process.env.CHROME_BIN,
    process.env.CHROMIUM_BIN,
    '/usr/bin/chromium',
    '/usr/bin/chromium-browser',
    '/usr/bin/google-chrome',
  ].filter((p): p is string => Boolean(p))

  for (const bin of candidates) {
    if (fs.existsSync(bin)) return bin
  }

  const pwCache = path.join(os.homedir(), '.cache/ms-playwright')
  if (fs.existsSync(pwCache)) {
    const dirs = fs
      .readdirSync(pwCache)
      .filter((d) => d.startsWith('chromium-'))
      .sort()
      .reverse()
    for (const dir of dirs) {
      for (const subdir of ['chrome-linux64', 'chrome-linux']) {
        const chromePath = path.join(pwCache, dir, subdir, 'chrome')
        if (fs.existsSync(chromePath)) return chromePath
      }
    }
  }
  return null
}

async function rasterizeWithChromium(
  chromeBin: string,
  svgContent: string,
  outputs: { filePath: string; size: number }[],
): Promise<void> {
  const tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), 'mergerail-brand-'))
  const htmlPath = path.join(tmpDir, 'mark.html')
  fs.writeFileSync(
    htmlPath,
    `<!doctype html><html><head><style>html,body{margin:0;padding:0;background:transparent;overflow:hidden;width:100vw;height:100vh;}svg{display:block;width:100vw;height:100vh;}</style></head><body>${svgContent}</body></html>`,
    'utf8',
  )

  const port = 19222 + Math.floor(Math.random() * 1000)
  const proc = spawn(
    chromeBin,
    [
      '--headless=new',
      '--no-sandbox',
      '--disable-gpu',
      '--hide-scrollbars',
      `--remote-debugging-port=${port}`,
      `--user-data-dir=${path.join(tmpDir, 'profile')}`,
      `file://${htmlPath}`,
    ],
    { stdio: 'ignore' },
  )

  try {
    let wsUrl = ''
    for (let attempt = 0; attempt < 40; attempt++) {
      try {
        const res = await fetch(`http://127.0.0.1:${port}/json/list`)
        if (res.ok) {
          const targets = (await res.json()) as { type: string; webSocketDebuggerUrl?: string }[]
          const page = targets.find((t) => t.type === 'page' && t.webSocketDebuggerUrl)
          if (page?.webSocketDebuggerUrl) {
            wsUrl = page.webSocketDebuggerUrl
            break
          }
        }
      } catch {
        // retry until DevTools endpoint is up
      }
      await new Promise((r) => setTimeout(r, 100))
    }
    if (!wsUrl) throw new Error('Timed out waiting for Chromium DevTools endpoint')

    const ws = new WebSocket(wsUrl)
    await new Promise<void>((resolve, reject) => {
      ws.addEventListener('open', () => resolve(), { once: true })
      ws.addEventListener('error', (err) => reject(err), { once: true })
    })

    let msgId = 0
    const pending = new Map<number, { resolve: (v: Record<string, unknown>) => void; reject: (e: Error) => void }>()
    ws.addEventListener('message', (ev) => {
      const data = JSON.parse(String(ev.data)) as { id?: number; result?: Record<string, unknown>; error?: { message: string } }
      if (typeof data.id === 'number' && pending.has(data.id)) {
        const entry = pending.get(data.id)!
        pending.delete(data.id)
        if (data.error) entry.reject(new Error(data.error.message))
        else entry.resolve(data.result ?? {})
      }
    })

    const send = (method: string, params: Record<string, unknown> = {}) =>
      new Promise<Record<string, unknown>>((resolve, reject) => {
        const id = ++msgId
        pending.set(id, { resolve, reject })
        ws.send(JSON.stringify({ id, method, params }))
      })

    await send('Page.enable')
    await send('Emulation.setDefaultBackgroundColorOverride', {
      color: { r: 0, g: 0, b: 0, a: 0 },
    })

    for (const out of outputs) {
      await send('Emulation.setDeviceMetricsOverride', {
        width: out.size,
        height: out.size,
        deviceScaleFactor: 1,
        mobile: false,
      })
      await new Promise((r) => setTimeout(r, 60))
      const shot = await send('Page.captureScreenshot', {
        format: 'png',
        fromSurface: true,
      })
      const base64 = String(shot.data ?? '')
      if (!base64) throw new Error(`Empty screenshot for ${out.filePath}`)
      fs.mkdirSync(path.dirname(out.filePath), { recursive: true })
      fs.writeFileSync(out.filePath, Buffer.from(base64, 'base64'))
    }

    ws.close()
  } finally {
    proc.kill('SIGKILL')
    fs.rmSync(tmpDir, { recursive: true, force: true })
  }
}

function rasterizeWithRsvg(svgPath: string, outputs: { filePath: string; size: number }[]): boolean {
  const probe = spawnSync('rsvg-convert', ['--version'], { stdio: 'ignore' })
  if (probe.status !== 0) return false
  for (const out of outputs) {
    fs.mkdirSync(path.dirname(out.filePath), { recursive: true })
    const res = spawnSync(
      'rsvg-convert',
      ['-w', String(out.size), '-h', String(out.size), svgPath, '-o', out.filePath],
      { stdio: 'inherit' },
    )
    if (res.status !== 0) {
      throw new Error(`rsvg-convert failed for ${out.filePath}`)
    }
  }
  return true
}

async function main(): Promise<void> {
  const css = fs.readFileSync(TOKENS_PATH, 'utf8')
  const lightPalette = readThemePalette(css, 'light')
  const darkPalette = readThemePalette(css, 'dark')

  const lightSvg = `${renderBrandMarkSvgString(lightPalette)}\n`
  const darkSvg = `${renderBrandMarkSvgString(darkPalette)}\n`

  const themedFaviconTargets: { filePath: string; content: string }[] = []
  for (const mode of ['light', 'dark'] as const) {
    for (const accent of ACCENT_PRESETS) {
      const palette = readThemePalette(css, mode, accent)
      themedFaviconTargets.push({
        filePath: path.join(FRONTEND_DIR, `public/favicons/${mode}-${accent}.svg`),
        content: `${renderBrandMarkSvgString(palette)}\n`,
      })
    }
  }

  const svgTargets = [
    { filePath: path.join(REPO_ROOT, 'docs/assets/logo-light.svg'), content: lightSvg },
    { filePath: path.join(REPO_ROOT, 'docs/assets/logo-dark.svg'), content: darkSvg },
    { filePath: path.join(FRONTEND_DIR, 'public/favicon.svg'), content: lightSvg },
    ...themedFaviconTargets,
  ]

  for (const target of svgTargets) {
    fs.mkdirSync(path.dirname(target.filePath), { recursive: true })
    fs.writeFileSync(target.filePath, target.content, 'utf8')
  }

  const pngTargets = [
    { filePath: path.join(REPO_ROOT, 'docs/assets/logo.png'), size: 512 },
    { filePath: path.join(FRONTEND_DIR, 'public/logo.png'), size: 256 },
    { filePath: path.join(FRONTEND_DIR, 'public/apple-touch-icon.png'), size: 180 },
    { filePath: path.join(FRONTEND_DIR, 'public/favicon.png'), size: 64 },
  ]

  const lightSvgPath = path.join(REPO_ROOT, 'docs/assets/logo-light.svg')
  if (!rasterizeWithRsvg(lightSvgPath, pngTargets)) {
    const chromeBin = findChromiumBinary()
    if (!chromeBin) {
      throw new Error('Neither rsvg-convert nor Chromium binary found to rasterize brand PNGs')
    }
    await rasterizeWithChromium(chromeBin, lightSvg, pngTargets)
  }

  console.log('[export-brand-assets] Exported SVG & PNG brand assets:')
  for (const t of [...svgTargets, ...pngTargets]) {
    const rel = path.relative(REPO_ROOT, t.filePath)
    const size = fs.statSync(t.filePath).size
    console.log(`  - ${rel} (${size} bytes)`)
  }
}

main().catch((err) => {
  console.error(err)
  process.exit(1)
})
