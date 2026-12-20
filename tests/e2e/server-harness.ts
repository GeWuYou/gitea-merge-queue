import { spawn, spawnSync, type ChildProcess } from 'node:child_process'
import fs from 'node:fs'
import http, { type Server } from 'node:http'
import net from 'node:net'
import os from 'node:os'
import path from 'node:path'

const REPO_ROOT = path.resolve(__dirname, '..', '..')

export interface E2EEnvironment {
  baseURL: string
  adminToken: string
  viewerToken: string
  stop: () => Promise<void>
}

interface MockRepo {
  id: number
  name: string
  full_name: string
  html_url: string
  default_branch: string
  default_merge_style: string
  archived: boolean
  owner: { id: number; login: string; username: string }
  permissions: { admin: boolean; push: boolean; pull: boolean }
}

function getFreePort(): Promise<number> {
  return new Promise((resolve, reject) => {
    const srv = net.createServer()
    srv.unref()
    srv.on('error', reject)
    srv.listen(0, '127.0.0.1', () => {
      const addr = srv.address()
      const port = typeof addr === 'object' && addr ? addr.port : 0
      srv.close((err) => (err ? reject(err) : resolve(port)))
    })
  })
}

function startMockForge(): Promise<{ server: Server; url: string }> {
  const repos: MockRepo[] = [
    {
      id: 101,
      name: 'demo-app',
      full_name: 'acme/demo-app',
      html_url: 'http://127.0.0.1/acme/demo-app',
      default_branch: 'main',
      default_merge_style: 'squash',
      archived: false,
      owner: { id: 10, login: 'acme', username: 'acme' },
      permissions: { admin: true, push: true, pull: true },
    },
    {
      id: 102,
      name: 'docs-site',
      full_name: 'acme/docs-site',
      html_url: 'http://127.0.0.1/acme/docs-site',
      default_branch: 'main',
      default_merge_style: 'merge',
      archived: false,
      owner: { id: 10, login: 'acme', username: 'acme' },
      permissions: { admin: true, push: true, pull: true },
    },
  ]

  const server = http.createServer((req, res) => {
    const reqUrl = new URL(req.url ?? '/', 'http://127.0.0.1')
    const pathname = reqUrl.pathname
    res.setHeader('Content-Type', 'application/json')

    if (pathname === '/api/v1/user') {
      res.end(
        JSON.stringify({
          id: 1,
          login: 'mergerail-bot',
          username: 'mergerail-bot',
          full_name: 'MergeRail Bot',
          is_admin: true,
        }),
      )
      return
    }

    if (pathname === '/api/v1/user/repos') {
      const page = Number(reqUrl.searchParams.get('page') ?? '1')
      res.end(JSON.stringify(page <= 1 ? repos : []))
      return
    }

    const repoMatch = pathname.match(/^\/api\/v1\/repos\/([^/]+)\/([^/]+)(\/.*)?$/)
    if (repoMatch) {
      const fullName = `${decodeURIComponent(repoMatch[1])}/${decodeURIComponent(repoMatch[2])}`
      const sub = repoMatch[3] ?? ''
      const found = repos.find((r) => r.full_name.toLowerCase() === fullName.toLowerCase()) ?? repos[0]

      if (sub === '') {
        res.end(JSON.stringify(found))
        return
      }
      if (sub === '/branch_protections') {
        res.end(
          JSON.stringify([
            {
              branch_name: 'main',
              rule_name: 'main',
              enable_status_check: true,
              status_check_contexts: ['ci/test'],
              block_on_outdated_branch: true,
              enable_push: false,
            },
          ]),
        )
        return
      }
      if (sub.startsWith('/branches/')) {
        res.end(JSON.stringify({ name: 'main', commit: { id: 'abc1234567890def1234567890abcdef12345678' } }))
        return
      }
      if (sub === '/pulls' || sub === '/labels' || sub.endsWith('/runs')) {
        res.end('[]')
        return
      }
    }

    res.end('{}')
  })

  return new Promise((resolve, reject) => {
    server.on('error', reject)
    server.listen(0, '127.0.0.1', () => {
      const addr = server.address()
      if (!addr || typeof addr === 'string') {
        reject(new Error('Failed to bind mock forge port'))
        return
      }
      resolve({ server, url: `http://127.0.0.1:${addr.port}` })
    })
  })
}

function buildMergeraildBinary(tmpDir: string): string {
  const prebuilt = process.env.MERGERAIL_E2E_BIN
  if (prebuilt && fs.existsSync(prebuilt)) {
    return prebuilt
  }

  const frontendDist = path.join(REPO_ROOT, 'frontend', 'dist')
  if (!fs.existsSync(path.join(frontendDist, 'index.html'))) {
    const buildWeb = spawnSync('bun', ['run', 'build'], {
      cwd: path.join(REPO_ROOT, 'frontend'),
      stdio: 'inherit',
    })
    if (buildWeb.status !== 0) {
      throw new Error('Failed to build frontend/dist for E2E harness')
    }
  }

  const webuiDist = path.join(REPO_ROOT, 'backend', 'internal', 'webui', 'dist')
  const placeholderPath = path.join(webuiDist, 'index.html')
  const originalPlaceholder = fs.readFileSync(placeholderPath)
  const outBin = path.join(tmpDir, 'mergeraild')

  try {
    fs.rmSync(path.join(webuiDist, 'assets'), { recursive: true, force: true })
    fs.cpSync(frontendDist, webuiDist, { recursive: true, force: true })
    const goBuild = spawnSync('go', ['build', '-o', outBin, './cmd/mergeraild'], {
      cwd: path.join(REPO_ROOT, 'backend'),
      env: { ...process.env, CGO_ENABLED: '0' },
      stdio: 'inherit',
    })
    if (goBuild.status !== 0) {
      throw new Error('Failed to build mergeraild binary for E2E harness')
    }
  } finally {
    // Always restore tracked placeholder & strip built Vite assets so Git stays clean.
    for (const entry of fs.readdirSync(webuiDist)) {
      if (entry !== 'index.html' && entry !== '.gitkeep') {
        fs.rmSync(path.join(webuiDist, entry), { recursive: true, force: true })
      }
    }
    fs.writeFileSync(placeholderPath, originalPlaceholder)
  }

  return outBin
}

async function waitForReady(baseURL: string, child: ChildProcess, stderrLines: string[]): Promise<void> {
  const deadline = Date.now() + 20_000
  while (Date.now() < deadline) {
    if (child.exitCode !== null) {
      throw new Error(`mergeraild exited early with code ${child.exitCode}:\n${stderrLines.join('')}`)
    }
    try {
      const resp = await fetch(`${baseURL}/api/v1/health`)
      if (resp.ok) return
    } catch {
      // Server still booting
    }
    await new Promise((r) => setTimeout(r, 150))
  }
  throw new Error(`Timed out waiting for mergeraild at ${baseURL}:\n${stderrLines.join('')}`)
}

async function createViewerToken(baseURL: string, adminToken: string): Promise<string> {
  const loginResp = await fetch(`${baseURL}/api/v1/auth/login`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ token: adminToken }),
  })
  if (!loginResp.ok) {
    throw new Error(`Harness admin login failed: HTTP ${loginResp.status}`)
  }
  const loginJson = (await loginResp.json()) as { access_token: string }

  const tokResp = await fetch(`${baseURL}/api/v1/auth/tokens`, {
    method: 'POST',
    headers: {
      'Content-Type': 'application/json',
      Authorization: `Bearer ${loginJson.access_token}`,
    },
    body: JSON.stringify({ name: 'e2e-viewer', role: 'viewer' }),
  })
  if (!tokResp.ok) {
    throw new Error(`Harness viewer token creation failed: HTTP ${tokResp.status} ${await tokResp.text()}`)
  }
  const tokJson = (await tokResp.json()) as { plain_token: string }
  return tokJson.plain_token
}

export async function startE2EEnvironment(): Promise<E2EEnvironment> {
  const tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), 'mergerail-e2e-'))
  const adminToken = 'e2e-admin-secret-token'
  const { server: forgeServer, url: forgeURL } = await startMockForge()
  const appPort = await getFreePort()
  const baseURL = `http://127.0.0.1:${appPort}`

  let child: ChildProcess | null = null
  const stderrLines: string[] = []

  const stop = async () => {
    if (child && child.exitCode === null) {
      child.kill('SIGTERM')
      await new Promise<void>((resolve) => {
        const timer = setTimeout(() => {
          if (child && child.exitCode === null) child.kill('SIGKILL')
          resolve()
        }, 4_000)
        child?.once('exit', () => {
          clearTimeout(timer)
          resolve()
        })
      })
    }
    await new Promise<void>((resolve) => forgeServer.close(() => resolve()))
    fs.rmSync(tmpDir, { recursive: true, force: true })
  }

  try {
    const binPath = buildMergeraildBinary(tmpDir)
    child = spawn(binPath, [], {
      cwd: tmpDir,
      env: {
        ...process.env,
        MERGERAIL_HTTP_ADDR: `127.0.0.1:${appPort}`,
        MERGERAIL_PUBLIC_URL: baseURL,
        MERGERAIL_FORGE_TYPE: 'gitea',
        MERGERAIL_FORGE_URL: forgeURL,
        MERGERAIL_FORGE_TOKEN: 'e2e-mock-forge-token',
        MERGERAIL_ADMIN_TOKEN: adminToken,
        MERGERAIL_FORGE_OAUTH_CLIENT_ID: 'e2e-oauth-client',
        MERGERAIL_FORGE_OAUTH_CLIENT_SECRET: 'e2e-oauth-secret',
        MERGERAIL_SQLITE_PATH: path.join(tmpDir, 'mergerail.db'),
        MERGERAIL_WEB_ENABLED: 'true',
        MERGERAIL_METRICS_ENABLED: 'true',
        MERGERAIL_UPDATE_CHECK_ENABLED: 'false',
        MERGERAIL_LOG_LEVEL: 'warn',
      },
      stdio: ['ignore', 'pipe', 'pipe'],
    })
    child.stderr?.on('data', (chunk: Buffer) => stderrLines.push(chunk.toString('utf8')))

    await waitForReady(baseURL, child, stderrLines)
    const viewerToken = await createViewerToken(baseURL, adminToken)

    return { baseURL, adminToken, viewerToken, stop }
  } catch (err) {
    await stop()
    throw err
  }
}
