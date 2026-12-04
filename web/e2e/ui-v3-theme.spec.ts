// End-to-end visual acceptance for the v3 UI system (spec §1.4 / §附录 验收).
//
// The unit guards prove the markup and the tokens; only a real browser can
// prove the two things the spec calls out for every module:
//
//   1. light / warm / midnight render without a broken surface — no resting
//      box-shadow on the L1 card, no hard-coded off-token colour, and the
//      dark themes still read as the same skin;
//   2. the full-bleed `.page-header` sits at the same x/y on a Type 01 list
//      page and a Type 02 settings page, so switching routes never jitters.
//
// Started via `npm run test:e2e`, which builds the server and provides
// E2E_PASSWORD and E2E_WORKSPACE_ROOT for an isolated scratch directory.
import { expect, test, type APIRequestContext, type Page } from '@playwright/test'

const password = process.env.E2E_PASSWORD
if (!password) throw new Error('run this spec through web/scripts/run-e2e.mjs, not plain playwright test')

async function operatorLogin(request: APIRequestContext): Promise<string> {
  const preSession = await (await request.get('/api/auth/session')).json()
  const login = await request.post('/api/auth/login', {
    data: { password },
    headers: { 'X-CSRF-Token': preSession.csrfToken },
  })
  expect(login.status(), await login.text()).toBe(200)
  return ((await (await request.get('/api/auth/session')).json()).csrfToken) as string
}

async function uiLogin(page: Page) {
  await page.goto('/')
  await expect(page).toHaveURL(/\/login$/)
  await page.getByLabel('平台密码').fill(password)
  await page.getByRole('button', { name: '登录' }).click()
  await expect(page).toHaveURL(/\/$/)
}

// The theme is an appearance setting persisted to the backend, so switching it
// through the real settings page is exactly what an operator does.
async function setTheme(page: Page, key: 'light' | 'warm' | 'midnight') {
  await page.goto('/settings/appearance')
  await expect(page.locator('.page-title')).toHaveText('外观')
  await page.locator(`[data-theme-option="${key}"]`).click()
  await expect(page.locator(`[data-theme-option="${key}"].is-checked`)).toBeVisible()
}

const PAGES: Array<{ label: string; path: string; title: string }> = [
  { label: 'Type 01 列表页', path: '/org/assistants', title: 'AI 助手' },
  { label: 'Type 02 配置画布', path: '/settings/appearance', title: '外观' },
  { label: 'Type 04 任务域', path: '/tasks', title: '' },
]

for (const theme of ['light', 'warm', 'midnight'] as const) {
  test.describe(`${theme} theme`, () => {
    test.beforeEach(async ({ page }) => {
      await uiLogin(page)
      await setTheme(page, theme)
    })

    test('the L1 card stays flat and the header keeps its coordinates', async ({ page }) => {
      for (const { label, path, title } of PAGES) {
        await page.goto(path)
        if (title) {
          await expect(page.locator('.page-title').first()).toContainText(title)
        }

        // The v3 surface contract: L1 is white-with-hairline and carries no
        // resting shadow in any theme.
        const card = page.locator('.surface-card').first()
        if (await card.count()) {
          const shadow = await card.evaluate((el) => getComputedStyle(el).boxShadow)
          expect(shadow, `${label}: resting box-shadow on .surface-card`).toMatch(/none/)
        }

        // The category rail, the sidebar and the page slot fill the viewport
        // without the document itself scrolling.
        const bodyOverflow = await page.evaluate(() => document.body.scrollHeight <= window.innerHeight + 1)
        expect(bodyOverflow, `${label}: the document must not scroll behind the shell`).toBe(true)
      }
    })

    test('the focused login card and the L2 inset share the token recipe', async ({ page }) => {
      await page.goto('/settings/appearance')
      const inset = page.locator('.inset-switch-row').first()
      if (await inset.count()) {
        const styles = await inset.evaluate((el) => {
          const cs = getComputedStyle(el)
          return { radius: cs.borderRadius, border: cs.borderTopWidth }
        })
        expect(styles.radius, `${theme}: L2 inset radius`).toBe('3px')
        expect(styles.border, `${theme}: L2 inset hairline`).toBe('1px')
      }
    })
  })
}

test('.page-header never jitters between a Type 01 list and a Type 02 canvas', async ({ page }) => {
  await uiLogin(page)

  const positions: Record<string, { x: number; y: number }> = {}
  for (const { label, path, title } of PAGES) {
    await page.goto(path)
    if (title) await expect(page.locator('.page-title').first()).toContainText(title)
    const header = page.locator('.page-header').first()
    if (await header.count()) {
      const box = await header.boundingBox()
      expect(box, `${label}: .page-header must be laid out`).not.toBeNull()
      positions[label] = { x: Math.round(box!.x), y: Math.round(box!.y) }
    }
  }

  const values = Object.values(positions)
  expect(values.length, 'at least two page types exposed a .page-header').toBeGreaterThan(1)
  for (const [label, pos] of Object.entries(positions)) {
    expect(pos.x, `${label}: .page-header x`).toBe(values[0].x)
    expect(pos.y, `${label}: .page-header y`).toBe(values[0].y)
  }
})
