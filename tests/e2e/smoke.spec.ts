import AxeBuilder from '@axe-core/playwright'
import { expect, test, type Page } from '@playwright/test'
import { CONSOLE_ROUTE_PATHS } from '../../frontend/src/app/routeManifest'
import { startE2EEnvironment, type E2EEnvironment } from './server-harness'

let env: E2EEnvironment

test.beforeAll(async () => {
  env = await startE2EEnvironment()
})

test.afterAll(async () => {
  await env?.stop()
})

async function signInAsAdmin(page: Page, baseURL: string, adminToken: string): Promise<void> {
  await page.goto(baseURL, { waitUntil: 'domcontentloaded' })

  // Expand collapsible admin token login if OAuth primary button is shown.
  const collapsible = page.getByTestId('auth-token-collapsible')
  await expect(collapsible).toBeAttached()
  if ((await collapsible.getAttribute('data-open')) !== 'true') {
    const toggleBtn = page.getByRole('button', { name: /MERGERAIL_ADMIN_TOKEN/ })
    await toggleBtn.click()
    await expect(collapsible).toHaveAttribute('data-open', 'true')
  }

  await page.locator('#admin-token-input').fill(adminToken)
  await page.locator('form button[type="submit"]').click()

  // Wait until authenticated AppShell header mounts.
  await expect(page.getByTestId('realtime-status-badge')).toBeVisible()
}

async function navigateSpa(page: Page, route: string): Promise<void> {
  await page.evaluate((nextPath) => {
    window.history.pushState({}, '', nextPath)
    window.dispatchEvent(new PopStateEvent('popstate'))
  }, route)
  await expect.poll(() => new URL(page.url()).pathname).toBe(route)
}

/**
 * Waits until the current route reaches its final rendered state: authenticated shell mounted,
 * lazy route module rendered its PageHeader, no data-loading skeletons remain, and every finite
 * Web Animation has finished. Use this instead of fixed sleeps before Axe or layout assertions.
 */
async function waitForUiSettled(page: Page, route?: string): Promise<void> {
  await expect(page.getByTestId('realtime-status-badge')).toBeVisible()
  await expect(page.locator('main h1').first()).toBeVisible()
  if (route === '/policies') {
    await expect(page.locator('main form').first()).toBeVisible()
  } else if (route === '/settings') {
    await expect(page.locator('main nav').first()).toBeVisible()
  }
  await expect(page.locator('[data-slot="skeleton"]')).toHaveCount(0)
  await page.evaluate(async () => {
    const finite = document
      .getAnimations()
      .filter((animation) => animation.effect?.getComputedTiming().iterations !== Infinity)
    await Promise.all(finite.map((animation) => animation.finished.catch(() => undefined)))
  })
}

test.describe('MergeRail real-backend Chromium smoke suite', () => {
  test('1. AuthGate collapsible token form toggles cleanly and admin login succeeds with zero errors', async ({
    page,
  }) => {
    const consoleErrors: string[] = []
    const pageErrors: string[] = []
    page.on('console', (msg) => {
      if (msg.type() === 'error') consoleErrors.push(msg.text())
    })
    page.on('pageerror', (err) => pageErrors.push(err.message))

    await page.goto(env.baseURL, { waitUntil: 'domcontentloaded' })

    const collapsible = page.getByTestId('auth-token-collapsible')
    const toggleBtn = page.getByRole('button', { name: /MERGERAIL_ADMIN_TOKEN/ })
    await expect(toggleBtn).toHaveAttribute('aria-expanded', 'false')
    await expect(collapsible).toHaveAttribute('data-open', 'false')

    // Expand -> Collapse -> Expand
    await toggleBtn.click()
    await expect(toggleBtn).toHaveAttribute('aria-expanded', 'true')
    await expect(collapsible).toHaveAttribute('data-open', 'true')

    await toggleBtn.click()
    await expect(toggleBtn).toHaveAttribute('aria-expanded', 'false')
    await expect(collapsible).toHaveAttribute('data-open', 'false')

    await toggleBtn.click()
    await expect(toggleBtn).toHaveAttribute('aria-expanded', 'true')
    await expect(collapsible).toHaveAttribute('data-open', 'true')

    // Ignore expected pre-login unauthenticated session probe (401); assert zero errors during/after sign-in.
    consoleErrors.length = 0

    await page.locator('#admin-token-input').fill(env.adminToken)
    await page.locator('form button[type="submit"]').click()

    await expect(page.getByTestId('realtime-status-badge')).toBeVisible()
    await expect(page.getByTestId('realtime-status-badge')).toHaveAttribute('data-status', 'connected')
    expect(consoleErrors).toEqual([])
    expect(pageErrors).toEqual([])
  })

  test('2. Realtime SSE connects globally and zero generic Refresh buttons exist on / and /queues', async ({
    page,
  }) => {
    await signInAsAdmin(page, env.baseURL, env.adminToken)

    for (const route of ['/', '/queues']) {
      await page.goto(`${env.baseURL}${route}`, { waitUntil: 'domcontentloaded' })
      await expect(page.getByTestId('realtime-status-badge')).toHaveAttribute('data-status', 'connected')

      const genericRefreshButtons = await page
        .getByRole('button', { name: /^(立即刷新|Refresh)$/ })
        .count()
      expect(genericRefreshButtons, `Unexpected generic Refresh button on ${route}`).toBe(0)
    }
  })

  test('3. /repos P0 zero-loop regression lock: GET /api/v1/repos fires at most once over 3s while SSE is connected', async ({
    page,
  }) => {
    await signInAsAdmin(page, env.baseURL, env.adminToken)

    let repoFetchCount = 0
    page.on('request', (req) => {
      const url = new URL(req.url())
      if (req.method() === 'GET' && url.pathname === '/api/v1/repos') {
        repoFetchCount += 1
      }
    })

    await page.goto(`${env.baseURL}/repos`, { waitUntil: 'domcontentloaded' })
    await expect(page.getByTestId('realtime-status-badge')).toHaveAttribute('data-status', 'connected')
    await expect(page.getByRole('button', { name: /Sync from Forge|同步托管平台/ })).toBeVisible()
    await expect(page.locator('table').getByText('acme/demo-app')).toBeVisible()

    // Hold page open for 3 full seconds while SSE stays connected — must not loop!
    await page.waitForTimeout(3_000)
    expect(repoFetchCount).toBeLessThanOrEqual(1)
  })

  test('4. /events vs /audit separation, admin audit metadata collapsible, and viewer 403 RBAC', async ({
    page,
    request,
  }) => {
    await signInAsAdmin(page, env.baseURL, env.adminToken)

    // /events must never contain _system records or raw snake_case kinds.
    await page.goto(`${env.baseURL}/events`, { waitUntil: 'domcontentloaded' })
    await expect(page.getByTestId('realtime-status-badge')).toHaveAttribute('data-status', 'connected')
    const eventsText = await page.locator('main').innerText()
    expect(eventsText).not.toContain('_system')
    expect(eventsText).not.toMatch(/\bauth\.admin_token_login\b|\bapi_token_created\b/)

    // /audit shows admin login audit entry with IP & Request ID and expandable AppCollapsible metadata.
    await page.goto(`${env.baseURL}/audit`, { waitUntil: 'domcontentloaded' })
    await expect(page.locator('main')).toContainText('127.0.0.1')

    const desktopTable = page.locator('table')
    const firstMetaBtn = desktopTable.getByRole('button', { name: /Show metadata|展开元数据/ }).first()
    await expect(firstMetaBtn).toBeVisible()
    const controlsId = await firstMetaBtn.getAttribute('aria-controls')
    expect(controlsId).toBeTruthy()
    const metaToggle = desktopTable.locator(`button[aria-controls="${controlsId}"]`)
    const metaCollapsible = page.locator(`[id="${controlsId}"]`)
    await expect(metaToggle).toHaveAttribute('aria-expanded', 'false')
    await expect(metaCollapsible).toHaveAttribute('data-open', 'false')

    await metaToggle.click()
    await expect(metaToggle).toHaveAttribute('aria-expanded', 'true')
    await expect(metaCollapsible).toHaveAttribute('data-open', 'true')

    await metaToggle.click()
    await expect(metaToggle).toHaveAttribute('aria-expanded', 'false')
    await expect(metaCollapsible).toHaveAttribute('data-open', 'false')

    // Viewer-role service token must receive HTTP 403 on /api/v1/audit-logs.
    const viewerResp = await request.get(`${env.baseURL}/api/v1/audit-logs`, {
      headers: { Authorization: `Bearer ${env.viewerToken}` },
    })
    expect(viewerResp.status()).toBe(403)
  })

  test('5. /access?tab=tokens quickstart collapsible transitions data-open, aria-expanded, and inert cleanly', async ({
    page,
  }) => {
    await signInAsAdmin(page, env.baseURL, env.adminToken)

    await page.goto(`${env.baseURL}/access?tab=tokens`, { waitUntil: 'domcontentloaded' })
    const toggle = page.getByTestId('quickstart-collapse-toggle')
    const body = page.getByTestId('quickstart-body-collapsible')
    await expect(toggle).toBeVisible()

    const initialOpen = (await body.getAttribute('data-open')) === 'true'
    await expect(toggle).toHaveAttribute('aria-expanded', String(initialOpen))
    if (initialOpen) {
      await expect(body).not.toHaveAttribute('inert', '')
    } else {
      await expect(body).toHaveAttribute('inert', '')
    }

    // Toggle to opposite state
    await toggle.click()
    const flipped = !initialOpen
    await expect(toggle).toHaveAttribute('aria-expanded', String(flipped))
    await expect(body).toHaveAttribute('data-open', String(flipped))
    if (flipped) {
      await expect(body).not.toHaveAttribute('inert', '')
    } else {
      await expect(body).toHaveAttribute('inert', '')
    }

    // Toggle back to initial state
    await toggle.click()
    await expect(toggle).toHaveAttribute('aria-expanded', String(initialOpen))
    await expect(body).toHaveAttribute('data-open', String(initialOpen))
    if (initialOpen) {
      await expect(body).not.toHaveAttribute('inert', '')
    } else {
      await expect(body).toHaveAttribute('inert', '')
    }
  })

  test('6. Responsive zero-overflow (360/390/768/1024/1440), shell ergonomics, RBAC matrix, and WCAG 2.2 AA across routes', async ({
    page,
  }) => {
    await signInAsAdmin(page, env.baseURL, env.adminToken)

    const routes = CONSOLE_ROUTE_PATHS
    expect(routes).toHaveLength(8)
    const viewports = [
      { width: 360, height: 800 },
      { width: 390, height: 844 },
      { width: 768, height: 1024 },
      { width: 1024, height: 768 },
      { width: 1440, height: 900 },
    ]

    for (const vp of viewports) {
      await page.setViewportSize(vp)
      for (const route of routes) {
        await navigateSpa(page, route)
        await waitForUiSettled(page, route)
        const metrics = await page.evaluate(() => {
          const mainEl = document.querySelector('main')
          return {
            scrollWidth: document.documentElement.scrollWidth,
            innerWidth: window.innerWidth,
            mainScrollWidth: mainEl ? mainEl.scrollWidth : 0,
            mainClientWidth: mainEl ? mainEl.clientWidth : 0,
            scrollHeight: document.documentElement.scrollHeight,
            innerHeight: window.innerHeight,
            htmlOverflowY: getComputedStyle(document.documentElement).overflowY,
            bodyOverflowY: getComputedStyle(document.body).overflowY,
          }
        })
        expect(
          metrics.scrollWidth,
          `Horizontal overflow on ${route} at ${vp.width}x${vp.height} (scrollWidth=${metrics.scrollWidth}, innerWidth=${metrics.innerWidth})`,
        ).toBeLessThanOrEqual(metrics.innerWidth + 1)
        expect(
          metrics.mainScrollWidth,
          `Main horizontal overflow on ${route} at ${vp.width}x${vp.height} (main.scrollWidth=${metrics.mainScrollWidth}, main.clientWidth=${metrics.mainClientWidth})`,
        ).toBeLessThanOrEqual(metrics.mainClientWidth + 2)
        expect(
          metrics.htmlOverflowY,
          `html overflowY must stay hidden on ${route} at ${vp.width}x${vp.height}`,
        ).toBe('hidden')
        expect(
          metrics.bodyOverflowY,
          `body overflowY must stay hidden on ${route} at ${vp.width}x${vp.height}`,
        ).toBe('hidden')
        expect(
          metrics.scrollHeight,
          `Root vertical overflow on ${route} at ${vp.width}x${vp.height} (scrollHeight=${metrics.scrollHeight}, innerHeight=${metrics.innerHeight})`,
        ).toBeLessThanOrEqual(metrics.innerHeight + 1)
      }
    }

    // Mobile (390x844): verify app-style bottom tab bar, open & close More bottom sheet, inline preferences & bot status, zero overflow.
    await page.setViewportSize({ width: 390, height: 844 })
    await navigateSpa(page, '/')
    await waitForUiSettled(page, '/')
    await expect(page.locator('aside')).toBeHidden()
    const bottomNav = page.getByTestId('mobile-bottom-nav')
    await expect(bottomNav).toBeVisible()
    await page.getByTestId('mobile-nav-more-btn').click()
    const moreSheet = page.getByTestId('mobile-more-sheet')
    await expect(moreSheet).toBeVisible()
    await expect(moreSheet.getByRole('group', { name: /Accent Color|主题配色/ })).toBeVisible()
    await expect(moreSheet.getByRole('group', { name: /Language|切换语言/ })).toBeVisible()
    await expect(moreSheet.getByText(/^(Live|生产运行中|Dry-Run|演练模式)$/)).toBeVisible()
    const sheetOverflow = await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth + 1)
    expect(sheetOverflow).toBe(true)
    await page.keyboard.press('Escape')
    await expect(moreSheet).toBeHidden()

    // Tablet (768x1024): verify persistent 72px tablet icon-rail is visible without opening mobile drawer.
    await page.setViewportSize({ width: 768, height: 1024 })
    await waitForUiSettled(page, '/')
    const rail = page.locator('aside')
    await expect(rail).toBeVisible()
    const railBox = await rail.boundingBox()
    expect(railBox?.width ?? 0).toBeGreaterThanOrEqual(68)
    expect(railBox?.width ?? 0).toBeLessThanOrEqual(76)

    // Desktop (1440x900): verify default-ON WorkspaceTabBar, tab opening on navigation, and Personalization toggle.
    await page.setViewportSize({ width: 1440, height: 900 })
    await page.evaluate(() => {
      window.localStorage.setItem('mq_locale', 'zh-CN')
    })
    await page.goto(`${env.baseURL}/`, { waitUntil: 'domcontentloaded' })
    await waitForUiSettled(page, '/')
    const tabBar = page.getByTestId('workspace-tab-bar')
    await expect(tabBar).toBeVisible()
    await expect(tabBar.locator('[data-workspace-tab="dashboard"]')).toBeVisible()

    await navigateSpa(page, '/queues')
    await waitForUiSettled(page, '/queues')
    await expect(tabBar.locator('[data-workspace-tab="queues"]')).toBeVisible()

    // Toggle Page Tabs OFF -> ON via Personalization (AppearanceMenu)
    await page.getByRole('button', { name: /个性化|Personalization/ }).click()
    const pageTabsSwitch = page.locator('#appearance-page-tabs-switch')
    await expect(pageTabsSwitch).toBeVisible()
    await pageTabsSwitch.click()
    await expect(tabBar).toBeHidden()
    await pageTabsSwitch.click()
    await expect(tabBar).toBeVisible()
    await page.keyboard.press('Escape')

    // Verify KPI popovers on /
    await navigateSpa(page, '/')
    await waitForUiSettled(page, '/')
    const kpiCards = page.locator('[data-testid^="kpi-card-"]')
    await expect(kpiCards).toHaveCount(8)
    for (let i = 0; i < 8; i += 1) {
      await expect(kpiCards.nth(i).locator('dd')).toHaveCount(1)
    }
    await kpiCards.first().locator('button').click()
    await expect(page.getByTestId('kpi-popover-auto_merged')).toBeVisible()
    await page.keyboard.press('Escape')

    // Verify /policies bounded select, zh-CN naming localization, and sticky save bar on switch toggle.
    await navigateSpa(page, '/policies')
    await waitForUiSettled(page, '/policies')
    const presetSelect = page.getByRole('combobox', { name: /模板预设/ })
    await expect(presetSelect).toBeVisible()
    const presetBox = await presetSelect.boundingBox()
    expect(presetBox?.width ?? 0).toBeLessThanOrEqual(360)
    await expect(page.locator('main')).not.toContainText('Clear MergeRail prefix')
    await page.getByTestId('naming-preset-help').click()
    await expect(page.getByTestId('naming-preset-compare-popover')).toBeVisible()
    await page.keyboard.press('Escape')

    const policySwitch = page.locator('#policy-cancel-queued')
    await expect(policySwitch).toBeVisible()
    await policySwitch.click()
    const saveBar = page.locator('main [role="region"]').filter({ hasText: /保存全局策略|Save Global Policy/ })
    await expect(saveBar).toBeVisible()
    await saveBar.getByRole('button', { name: /重置|Reset/ }).click()
    await expect(saveBar).toBeHidden()

    // Verify /access Role Permissions Matrix dialog renders live roles & capabilities cleanly.
    await navigateSpa(page, '/access')
    await waitForUiSettled(page, '/access')
    await page.getByTestId('open-role-matrix-btn').click()
    const matrixDialog = page.getByTestId('role-permissions-dialog')
    await expect(matrixDialog).toBeVisible()
    await expect(matrixDialog.getByTestId('matrix-role-col-viewer')).toBeVisible()
    await expect(matrixDialog.getByTestId('matrix-role-col-operator')).toBeVisible()
    await expect(matrixDialog.getByTestId('matrix-role-col-admin')).toBeVisible()
    await expect(matrixDialog).toContainText('dashboard.read')
    await expect(matrixDialog).toContainText('users.manage')
    await page.keyboard.press('Escape')
    await expect(matrixDialog).toBeHidden()

    // Favicon zero-flicker & document.title regression lock: single HTTP SVG favicon stays dark-sakura across all routes.
    await page.evaluate(() => {
      window.localStorage.setItem('mq_theme', 'dark')
      window.localStorage.setItem('mq_accent', 'sakura')
    })
    await page.goto(`${env.baseURL}/`, { waitUntil: 'domcontentloaded' })
    await waitForUiSettled(page, '/')
    const faviconResp = await page.request.get(`${env.baseURL}/favicons/dark-sakura.svg`)
    expect(faviconResp.status()).toBe(200)
    expect(faviconResp.headers()['content-type']).toContain('image/svg+xml')
    for (const route of routes) {
      await navigateSpa(page, route)
      await waitForUiSettled(page, route)
      const iconState = await page.evaluate(() => {
        const icons = Array.from(
          document.head.querySelectorAll<HTMLLinkElement>('link[rel*="icon"]:not([rel="apple-touch-icon"])'),
        )
        return {
          count: icons.length,
          href: icons[0]?.getAttribute('href') ?? '',
          title: document.title,
        }
      })
      expect(iconState.count, `Expected single icon link on ${route}`).toBe(1)
      expect(iconState.href, `Favicon drifted on ${route}`).toBe('/favicons/dark-sakura.svg')
      expect(iconState.title, `document.title missing brand on ${route}`).toContain('MergeRail')
      expect(iconState.title, `document.title should include page label on ${route}`).not.toBe('MergeRail')
    }
  })

  test('7. WCAG 2.2 AA accessibility across mobile (360), tablet (768), and desktop (1440 Light & Dark)', async ({
    page,
  }) => {
    await signInAsAdmin(page, env.baseURL, env.adminToken)

    const routes = CONSOLE_ROUTE_PATHS
    expect(routes).toHaveLength(8)

    // WCAG 2.2 AA Axe audit at mobile (360x800) & tablet (768x1024) on representative routes.
    const representativeRoutes = ['/', '/queues', '/policies', '/access']
    for (const vp of [
      { width: 360, height: 800 },
      { width: 768, height: 1024 },
    ]) {
      await page.setViewportSize(vp)
      for (const route of representativeRoutes) {
        await navigateSpa(page, route)
        await waitForUiSettled(page, route)
        const results = await new AxeBuilder({ page })
          .withTags(['wcag2a', 'wcag2aa', 'wcag21aa', 'wcag22aa'])
          .analyze()
        const blocking = results.violations.filter((v) => v.impact === 'critical' || v.impact === 'serious')
        expect(
          blocking,
          `WCAG 2.2 AA violations on ${route} at ${vp.width}x${vp.height}: ${JSON.stringify(
            blocking.map((v) => ({ id: v.id, impact: v.impact, nodes: v.nodes.length, help: v.help })),
            null,
            2,
          )}`,
        ).toEqual([])
      }
    }

    // WCAG 2.2 AA Axe audit in BOTH Light and Dark themes on all 8 main routes at 1440x900.
    await page.setViewportSize({ width: 1440, height: 900 })
    for (const theme of ['light', 'dark'] as const) {
      await page.evaluate((nextTheme) => {
        window.localStorage.setItem('mq_theme', nextTheme)
      }, theme)
      await page.goto(`${env.baseURL}/`, { waitUntil: 'domcontentloaded' })
      await waitForUiSettled(page, '/')

      for (const route of routes) {
        if (route !== '/') {
          await navigateSpa(page, route)
          await waitForUiSettled(page, route)
        }

        const results = await new AxeBuilder({ page })
          .withTags(['wcag2a', 'wcag2aa', 'wcag21aa', 'wcag22aa'])
          .analyze()
        const blocking = results.violations.filter((v) => v.impact === 'critical' || v.impact === 'serious')
        expect(
          blocking,
          `WCAG 2.2 AA violations on ${route} (${theme}): ${JSON.stringify(
            blocking.map((v) => ({ id: v.id, impact: v.impact, nodes: v.nodes.length, help: v.help })),
            null,
            2,
          )}`,
        ).toEqual([])
      }
    }
  })
})
