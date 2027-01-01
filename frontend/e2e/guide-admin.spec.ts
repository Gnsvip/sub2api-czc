import { mkdirSync, readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { expect, test, type Page, type Route } from '@playwright/test'

const adminUser = {
  id: 1,
  username: 'admin',
  email: 'admin@example.test',
  role: 'admin',
  balance: 0,
  concurrency: 10,
  status: 'active',
  allowed_groups: null,
  balance_notify_enabled: false,
  balance_notify_threshold: null,
  balance_notify_extra_emails: [],
  created_at: '2026-08-30T00:00:00Z',
  updated_at: '2026-08-30T00:00:00Z',
}

const originalChapters = [
  { slug: 'current', title: '当前教程', content: '## 当前教程\n\n这是管理员之前发布的内容。' },
  { slug: 'faq', title: '常见问题', content: '## 常见问题\n\n这一章不应被改动。' },
]

const originalGuide = {
  display_mode: 'custom',
  content: originalChapters.map((chapter) => chapter.content).join('\n\n'),
  chapters: originalChapters,
  version: 3,
  updated_at: '2026-08-30T10:00:00Z',
  has_custom_content: true,
  revisions: [{
    chapters: originalChapters,
    version: 3,
    updated_at: '2026-08-30T10:00:00Z',
  }],
}

const bundledGuide = {
  display_mode: 'bundled',
  content: '',
  chapters: [],
  version: 0,
  updated_at: '',
  has_custom_content: false,
  revisions: [],
}

// Match the deployed document's CSP, including its same-origin embedding rule.
const configSource = readFileSync(resolve(process.cwd(), '../backend/internal/config/config.go'), 'utf8')
const defaultPolicy = configSource.match(/const DefaultCSPPolicy = "([^"]+)"/)?.[1]
if (!defaultPolicy) throw new Error('DefaultCSPPolicy was not found')
const guidePolicy = defaultPolicy.replace('__CSP_NONCE__', "'nonce-guide-admin-check'")
  .replace("frame-ancestors 'none'", "frame-ancestors 'self'")

async function applyBundledGuideCsp(page: Page) {
  await page.route(/\/guide-content\/(?:index\.html)?(?:\?.*)?$/, async (route) => {
    const response = await route.fetch()
    await route.fulfill({
      response,
      headers: {
        ...response.headers(),
        'content-security-policy': guidePolicy,
        'x-frame-options': 'SAMEORIGIN',
      },
    })
  })
}

// The API client unwraps a {code, message, data} envelope, so mocks must send
// one; a bare object leaves the response body unusable.
function json(route: Route, data: unknown) {
  return route.fulfill({
    status: 200,
    contentType: 'application/json',
    body: JSON.stringify({ code: 0, message: 'ok', data }),
  })
}

async function prepareAdminGuide(page: Page, paymentEnabled = false) {
  await page.addInitScript(({ user, payments }) => {
    if (!payments) localStorage.clear()
    localStorage.setItem('auth_token', 'browser-test-token')
    localStorage.setItem('auth_user', JSON.stringify(user))
    localStorage.setItem('sub2api_locale', 'zh')
    localStorage.setItem('theme', 'light')
    localStorage.setItem('admin_guide_1_admin_v4_interactive', 'true')
    Object.defineProperty(window, '__APP_CONFIG__', {
      configurable: true,
      writable: true,
      value: {
        site_name: 'Sub2API',
        site_logo: '',
        version: 'test',
        backend_mode_enabled: false,
        custom_menu_items: [],
        payment_enabled: payments,
        channel_monitor_enabled: false,
        affiliate_enabled: false,
      },
    })
  }, { user: adminUser, payments: paymentEnabled })

  await page.route('**/api/v1/**', async (route) => {
    const request = route.request()
    const path = new URL(request.url()).pathname

    if (path.endsWith('/auth/me')) return json(route, { ...adminUser, run_mode: 'standard' })
    if (path.endsWith('/setup/status')) return json(route, { needs_setup: false })
    if (path.endsWith('/admin/settings/guide')) {
      if (request.method() === 'PUT') {
        const payload = request.postDataJSON() as {
          chapters: Array<{ slug: string; title: string; content: string }>
          expected_version: number
        }
        expect(payload.expected_version).toBe(3)
        // Editing one chapter must still publish the untouched one verbatim.
        expect(payload.chapters.map((chapter) => chapter.slug)).toEqual(['current', 'faq'])
        expect(payload.chapters[1].content).toBe(originalChapters[1].content)
        return json(route, {
          ...originalGuide,
          content: payload.chapters.map((chapter) => chapter.content).join('\n\n'),
          chapters: payload.chapters,
          version: 4,
          updated_at: '2026-08-30T11:00:00Z',
          revisions: [
            ...originalGuide.revisions,
            {
              chapters: payload.chapters,
              version: 4,
              updated_at: '2026-08-30T11:00:00Z',
            },
          ],
        })
      }
      return json(route, originalGuide)
    }
    if (path.endsWith('/admin/settings')) return json(route, {})
    if (path.endsWith('/admin/settings/guide/assets')) return json(route, [])
    if (path.endsWith('/admin/settings/beta-policy')) return json(route, { rules: [] })
    if (path.endsWith('/admin/groups/all') || path.includes('/payment/providers')) {
      return json(route, [])
    }
    if (path.endsWith('/admin/proxies')) return json(route, { items: [] })
    if (path.endsWith('/admin/backups/s3-config')) {
      return json(route, {
        endpoint: '',
        region: 'auto',
        bucket: '',
        access_key_id: '',
        prefix: 'backups/',
        force_path_style: false,
      })
    }
    if (path.endsWith('/admin/backups/image-storage')) {
      return json(route, {
        config: {
          enabled: false,
          reuse_backup_s3: true,
          bucket: '',
          prefix: 'images/',
          public_base_url: '',
          presign_expiry_hours: 24,
          max_download_bytes: 0,
          endpoint: '',
          region: 'auto',
          access_key_id: '',
          force_path_style: false,
        },
        secret_configured: false,
      })
    }
    if (path.endsWith('/admin/backups/schedule')) {
      return json(route, { enabled: false, cron_expr: '0 2 * * *', retain_days: 30, retain_count: 10 })
    }
    if (path.endsWith('/admin/backups')) return json(route, { items: [] })
    if (path.endsWith('/admin/announcements')) {
      return json(route, { items: [], page: 1, page_size: 20, total: 0, pages: 0 })
    }
    if (path.endsWith('/personal-menu') || path.endsWith('/announcements') || path.endsWith('/subscriptions/active')) {
      return json(route, [])
    }
    return json(route, {})
  })
}

test('管理员可指定 SVIP 公告并预览独立的加群菜单', async ({ page }, info) => {
  await prepareAdminGuide(page)
  await page.goto('/admin/announcements')
  await page.getByRole('button', { name: '创建公告', exact: true }).first().click()
  const form = page.locator('#announcement-form')
  const audience = form.locator('input[name="announcement-audience"][value="svip"]')
  await audience.check()
  await expect(audience).toBeChecked()
  await expect(form.locator('input[name="announcement-targeting-mode"][value="all"]')).toBeChecked()
  await page.screenshot({ path: info.outputPath('svip-announcement.png'), animations: 'disabled' })
  await page.keyboard.press('Escape')
  await expect(form).toHaveCount(0)
  await page.getByRole('button', { name: '专属菜单', exact: true }).click()
  await page.getByRole('button', { name: '新增菜单项', exact: true }).click()
  const menu = page.locator('#personal-menu-form')
  await expect(menu.locator('[name="audience"]')).toHaveValue('svip')
  await menu.locator('[name="title"]').fill('会员交流群')
  await menu.locator('[name="copy_text"]').fill('123456')
  await menu.locator('summary').click()
  await expect(menu.locator('details')).toContainText('123456')
  await page.screenshot({ path: info.outputPath('svip-menu-editor.png'), animations: 'disabled' })
})

test('关闭价格页时仍可独立选择各分组的展示模型并保存', async ({ page }, testInfo) => {
  await prepareAdminGuide(page)
  const models = ['claude-fable-5', 'claude-fable-5-1', 'claude-opus-4-7', 'claude-sonnet-4-6']
  const settings = {
    model_plaza_enabled: false,
    model_plaza_visible_models: { '53': models.slice(0, 2) },
    table_default_page_size: 20,
    table_page_size_options: [10, 20, 50, 100]
  }
  const writes: unknown[] = []
  await page.route(url => url.pathname === '/api/v1/admin/settings', route => {
    if (route.request().method() === 'PUT') {
      const body = route.request().postDataJSON()
      writes.push(body)
      settings.model_plaza_visible_models = body.model_plaza_visible_models
    }
    return json(route, settings)
  })
  await page.route(url => url.pathname === '/api/v1/admin/settings/model-plaza-catalog', route => json(route, [
    { id: 53, name: 'Claude Kiro', models },
    { id: 54, name: 'Claude Max', models }
  ]))
  const box = page.locator('[data-test="plaza-visibility"]')
  const checkbox = (name: string) => box.getByRole('checkbox', { name, exact: true })
  const button = (name: string) => box.getByRole('button', { name, exact: true })
  async function openPicker() {
    await page.goto('/admin/settings')
    await page.locator('#settings-tab-features').click()
    await button('选择模型').click()
    await expect(box.getByRole('combobox')).toHaveValue('53')
  }
  await openPicker()
  await expect(checkbox(models[0])).toBeChecked()
  await expect(checkbox(models[2])).not.toBeChecked()
  await checkbox(models[0]).uncheck()
  await box.getByRole('searchbox').fill('opus')
  await button('全选搜索结果').click()
  await box.getByRole('combobox').selectOption('54')
  await expect(checkbox(models[0])).toBeChecked()
  await checkbox(models[0]).uncheck()
  await expect(button('仅展示勾选')).toHaveAttribute('aria-pressed', 'true')
  await button('清空本组').click()
  await expect(box).toContainText('保存后会从价格页隐藏')
  await button('自动展示全部').click()
  await expect(checkbox(models[0])).toBeChecked()
  await expect(box.getByRole('combobox')).toHaveValue('54')
  await box.getByRole('combobox').selectOption('53')
  await expect(box).toContainText('已选 2 / 4')
  await expect(checkbox(models[0])).not.toBeChecked()
  await expect(checkbox(models[1])).toBeChecked()
  await expect(checkbox(models[2])).toBeChecked()
  await box.evaluate(el => el.scrollIntoView({ block: 'center', behavior: 'instant' }))
  const top = (name: string) => button(name).evaluate(el => el.getBoundingClientRect().top)
  expect(await top('全选')).toBe(await top('清空本组'))
  expect(await box.evaluate(el => el.scrollWidth <= el.clientWidth)).toBeTruthy()
  await box.screenshot({ path: testInfo.outputPath('pricing-picker.png'), animations: 'disabled' })
  await page.locator('.settings-save-dock button').click()
  await expect.poll(() => writes.length).toBe(1)
  expect(writes[0]).toMatchObject({ model_plaza_enabled: false })
  expect(settings.model_plaza_visible_models).toEqual({ '53': [models[1], models[2]] })
  await openPicker()
  await expect(checkbox(models[0])).not.toBeChecked()
  await expect(checkbox(models[2])).toBeChecked()
})

test('内置模式在后台预览真实新版教程，空白自定义稿不能误发布', async ({ page }, testInfo) => {
  await prepareAdminGuide(page)
  const mutations: string[] = []
  await page.route(url => url.pathname === '/api/v1/admin/settings/guide', (route) => {
    if (route.request().method() !== 'GET') mutations.push(route.request().method())
    return json(route, bundledGuide)
  })
  await applyBundledGuideCsp(page)
  const errors: string[] = []
  page.on('pageerror', (error) => errors.push(error.message))
  page.on('console', (message) => {
    if (message.type() === 'error' && /content security policy|violates.*directive/i.test(message.text())) errors.push(message.text())
  })
  await page.goto('/admin/settings?tab=guide')

  const editor = page.locator('[data-test="guide-editor"]')
  const frame = page.frameLocator('[data-test="guide-bundled-preview"]')
  await expect(frame.locator('#overview.active')).toBeVisible()
  await expect(frame.locator('.page')).toHaveCount(15)
  await expect(editor.locator('[data-test="guide-chapter-list"]')).toHaveCount(0)
  await expect(editor.locator('[data-test="guide-markdown"]')).toHaveCount(0)
  await expect(editor.locator('[data-test="guide-save"]')).toHaveCount(0)
  await expect(editor.locator('[data-test="guide-chapter-import-bundled"]')).toHaveCount(0)

  await frame.locator('#search').fill('流式输出')
  await frame.locator('#search').press('Enter')
  await expect(frame.locator('#streaming.active')).toBeVisible()
  await expect(frame.locator('#streaming')).toContainText('response.completed')
  // Preview navigation must not turn the settings page into a guide deep link.
  await expect(page).toHaveURL(/\/admin\/settings\?tab=general#settings-guide$/)
  await frame.locator('#search').fill('Codex 桌面版与插件')
  await frame.locator('#search').press('Enter')
  await expect(frame.locator('#codex.active')).toBeVisible()
  await expect(frame.locator('#desktop-install')).toBeVisible()
  await expect(frame.locator('#codex-cc')).toBeVisible()
  await expect(frame.locator('#codex-cc')).toContainText('用 CC Switch 一键配置')
  await expect(frame.locator('#legacy-mode')).toBeHidden()
  await frame.locator('#codex-manual > summary').click()
  await expect(frame.locator('#legacy-mode')).toBeVisible()
  await expect(frame.locator('[data-code="codex-auth"]')).toBeVisible()
  await expect(frame.locator('[data-code="codex-auth"]')).toContainText('"OPENAI_API_KEY": "YOUR-API-KEY"')
  const gallery = frame.locator('#desktop-install .gallery').first()
  await gallery.locator('summary').click()
  // The embedded preview is shorter than the full-page guide. Scroll the lazy
  // image into this iframe's viewport, as a reader would, before checking it.
  await gallery.locator('img').scrollIntoViewIfNeeded()
  await expect.poll(() => gallery.locator('img').evaluate((image) => (image as HTMLImageElement).naturalWidth)).toBeGreaterThan(0)
  const previewLayout = await frame.locator('html').evaluate((html) => ({
    width: html.scrollWidth, viewport: html.clientWidth,
  }))
  expect(previewLayout.width).toBeLessThanOrEqual(previewLayout.viewport + 1)
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true)
  await page.screenshot({ path: testInfo.outputPath('admin-bundled-guide.png'), fullPage: true })

  await editor.locator('[data-test="guide-edit-custom"]').click()
  await expect(editor.locator('[data-test="guide-chapter-list"] li')).toHaveCount(1)
  await expect(editor.locator('[data-test="guide-markdown"]')).toHaveValue('')
  await expect(editor.locator('[data-test="guide-save"]')).toBeDisabled()
  await editor.locator('[data-test="guide-cancel-custom"]').click()
  await expect(frame.locator('#overview.active')).toBeVisible()
  await expect(editor.locator('[data-test="guide-save"]')).toHaveCount(0)
  expect(mutations).toEqual([])
  expect(errors).toEqual([])
})

test('内置模式保留历史自定义稿，仅在明确编辑时载入', async ({ page }) => {
  await prepareAdminGuide(page)
  const mutations: string[] = []
  await page.route(url => url.pathname === '/api/v1/admin/settings/guide', (route) => {
    if (route.request().method() !== 'GET') mutations.push(route.request().method())
    return json(route, { ...originalGuide, display_mode: 'bundled' })
  })
  await page.goto('/admin/settings?tab=guide')
  const editor = page.locator('[data-test="guide-editor"]')
  await expect(page.frameLocator('[data-test="guide-bundled-preview"]').locator('.page')).toHaveCount(15)
  await expect(editor.locator('[data-test="guide-markdown"]')).toHaveCount(0)
  await expect(editor.locator('[data-test="guide-save"]')).toHaveCount(0)

  await editor.locator('[data-test="guide-edit-custom"]').click()
  await expect(editor.locator('[data-test="guide-chapter-list"] li')).toHaveCount(2)
  await expect(editor.locator('[data-test="guide-markdown"]')).toHaveValue(originalChapters[0].content)
  await editor.locator('[data-test="guide-cancel-custom"]').click()
  await expect(editor.locator('[data-test="guide-bundled-preview"]')).toBeVisible()
  await editor.locator('[data-test="guide-edit-custom"]').click()
  await expect(editor.locator('[data-test="guide-markdown"]')).toHaveValue(originalChapters[0].content)
  await editor.locator('[data-test="guide-chapter-faq"]').click()
  await expect(editor.locator('[data-test="guide-markdown"]')).toHaveValue(originalChapters[1].content)
  expect(mutations).toEqual([])
})

test('管理员可以预览并发布使用教程', async ({ page }, testInfo) => {
  await prepareAdminGuide(page)
  await page.goto('/admin/settings')
  await page.waitForLoadState('networkidle')

  const closeNotifications = page.getByRole('button', { name: 'Close notification' })
  await closeNotifications.evaluateAll((buttons) => {
    buttons.forEach((button) => (button as HTMLButtonElement).click())
  })
  await expect(closeNotifications).toHaveCount(0)
  await expect(page.locator('#settings-tab-guide')).toHaveCount(0)
  await expect(page.locator('#settings-tab-general')).toHaveAttribute('aria-selected', 'true')
  await expect(page.locator('[data-test="guide-editor"]')).toHaveCount(0)
  await page.getByTestId('settings-guide-toggle').click()
  await expect(page.locator('[data-test="guide-editor"]')).toBeVisible()

  // The chapter list drives the editor: the first chapter opens by default and
  // the textarea holds only that chapter's body.
  await expect(page.locator('[data-test="guide-chapter-list"] li')).toHaveCount(2)
  await expect(page.locator('[data-test="guide-markdown"]')).toHaveValue(/管理员之前发布的内容/)
  await expect(page.locator('[data-test="guide-markdown"]')).not.toHaveValue(/这一章不应被改动/)

  await page.locator('[data-test="guide-chapter-faq"]').click()
  await expect(page.locator('[data-test="guide-markdown"]')).toHaveValue(/这一章不应被改动/)
  await page.locator('[data-test="guide-chapter-current"]').click()

  const updatedContent = '## 当前教程\n\n照着下面的步骤操作即可。\n\n<script>alert(1)</script>'
  await page.locator('[data-test="guide-markdown"]').fill(updatedContent)
  await page.getByTestId('settings-guide-toggle').click()
  await expect(page.locator('[data-test="guide-editor"]')).not.toBeVisible()
  await page.getByTestId('settings-guide-toggle').click()
  await expect(page.locator('[data-test="guide-markdown"]')).toHaveValue(updatedContent)
  await expect(page.locator('[data-test="guide-preview"]')).toContainText('照着下面的步骤操作即可。')
  // The preview covers every chapter, not just the edited one.
  await expect(page.locator('[data-test="guide-preview"]')).toContainText('这一章不应被改动。')
  await expect(page.locator('[data-test="guide-preview"] script')).toHaveCount(0)

  await page.locator('[data-test="guide-save"]').click()
  await expect(page.getByText('当前版本：第 4 版')).toBeVisible()
  await expect(page.getByText('教程已发布，刷新 /guide 即可看到')).toBeVisible()

  const layout = await page.evaluate(() => ({
    documentWidth: document.documentElement.scrollWidth,
    viewportWidth: document.documentElement.clientWidth,
  }))
  expect(layout.documentWidth).toBeLessThanOrEqual(layout.viewportWidth + 1)

  const screenshotDir = '/tmp/sub2api-guide-admin-screenshots'
  mkdirSync(screenshotDir, { recursive: true })
  await page.locator('[data-test="guide-editor"]').evaluate((element) => {
    element.scrollIntoView({ block: 'start' })
  })
  await page.screenshot({
    path: resolve(screenshotDir, `${testInfo.project.name}-viewport.png`),
  })
  await page.screenshot({
    path: resolve(screenshotDir, `${testInfo.project.name}.png`),
    fullPage: true,
  })
})

test('旧教程设置链接打开通用设置里的编辑器', async ({ page }) => {
  await prepareAdminGuide(page)
  await page.goto('/admin/settings?tab=guide&source=bookmark')
  await expect(page).toHaveURL(/\/admin\/settings\?tab=general&source=bookmark#settings-guide$/)
  await expect(page.locator('#settings-tab-guide')).toHaveCount(0)
  await expect(page.locator('#settings-tab-general')).toHaveAttribute('aria-selected', 'true')
  await expect(page.getByTestId('settings-guide-toggle')).toHaveAttribute('aria-expanded', 'true')
  await expect(page.getByTestId('settings-guide-toggle')).toBeInViewport()
  await expect(page.locator('[data-test="guide-editor"]')).toBeVisible()
  await expect(page.locator('[data-test="guide-markdown"]')).toHaveValue(/管理员之前发布的内容/)
  await page.reload()
  await expect(page.getByTestId('settings-guide-toggle')).toHaveAttribute('aria-expanded', 'true')
  await expect(page.locator('[data-test="guide-editor"]')).toBeVisible()
})

test('手动补单按用户 ID 搜索并在核实收款后才入账', async ({ page }, testInfo) => {
  await prepareAdminGuide(page, true)
  const recipient = { id: 7421, status: 'active', username: '示例用户', email: 'demo@example.test', balance: 20 }
  const input = { user_id: recipient.id, amount: 100, payment_type: 'bank_transfer' }
  const quote = { ...input, base_amount: 100, pay_base: 100, currency: 'CNY', fee_rate: 1.5, fee_amount: 1.5,
    pay_amount: 101.5, amount: 220, bonus_amount: 20, quote_id: 'verified-quote' }
  let submitted = 0
  let queries = 0
  let loads = 0
  await page.route(url => url.pathname === '/api/v1/admin/users', async route => {
    const args = new URL(route.request().url()).searchParams
    expect(args.get('identity_only')).toBe('true')
    expect(args.get('search')).toBe('7421')
    queries++
    return json(route, { items: [recipient], total: 1, page: 1, page_size: 10 })
  })
  await page.route(url => url.pathname === '/api/v1/admin/payment/orders', route => {
    loads++
    return json(route, { items: [], total: 0, page: 1, page_size: 20 })
  })
  await page.route(url => url.pathname === '/api/v1/admin/payment/orders/manual/quote', route => {
    expect(route.request().postDataJSON()).toEqual(input)
    return json(route, quote)
  })
  await page.route(url => url.pathname === '/api/v1/admin/payment/orders/manual', route => {
    submitted++
    expect(route.request().headers()['idempotency-key']).toBeTruthy()
    expect(route.request().postDataJSON()).toEqual({ ...input, payment_trade_no: '', quote_id: quote.quote_id })
    return json(route, { ...quote, id: 82, manual: true, status: 'COMPLETED' })
  })
  await page.goto('/admin/orders')
  await page.getByRole('button', { name: '手动补单' }).click()
  expect(queries).toBe(0)
  await page.locator('#manual-recipient').fill('7421')
  await page.locator('#manual-users [role=option]').filter({ hasText: recipient.email }).click()
  expect(queries).toBe(1)
  await page.locator('#manual-method').selectOption(input.payment_type)
  await page.locator('#manual-amount').fill('100')
  await page.getByRole('button', { name: '核对补单' }).click()
  await expect(page.getByText(/无法按外部流水查重/).first()).toBeVisible()
  await expect(page.getByText('$20.00 → $240.00')).toBeVisible()
  const confirm = page.getByRole('button', { name: '确认补单并入账' })
  await expect(confirm).toBeDisabled()
  await expect(page.getByText(/101\.50/).first()).toBeVisible()
  await expect(page.getByText(/220\.00/).first()).toBeVisible()
  expect(submitted).toBe(0)
  await page.screenshot({ path: testInfo.outputPath('manual-recharge.png') })
  await page.getByRole('checkbox', { name: /我已核实/ }).check()
  const before = loads
  await confirm.click()
  await expect(confirm).toHaveCount(0)
  await expect.poll(() => loads).toBeGreaterThan(before)
  expect(submitted).toBe(1)
})

test('付款看板隐藏全部金额后可单独显示一项并记住选择', async ({ page }, testInfo) => {
  await prepareAdminGuide(page, true)
  await page.route(url => url.pathname === '/api/v1/admin/payment/dashboard', route => json(route, {
    today_amount: { CNY: 126.25 }, total_amount: { CNY: 7200.75 }, avg_amount: { CNY: 80.01 },
    today_count: 3, total_count: 90,
    daily_series: [
      { date: '12-19', amount: { CNY: 244.50 }, count: 7 },
      { date: '12-20', amount: { CNY: 126.25 }, count: 3 }
    ],
    payment_methods: [{ type: 'alipay', amount: { CNY: 615.88 }, count: 8 }],
    top_users: { CNY: [{ user_id: 2, email: 'demo@example.test', amount: 265.85 }] }
  }))
  await page.goto('/admin/orders/dashboard')
  const today = page.getByRole('button', { name: /今日收入/ })
  const total = page.getByRole('button', { name: /总收入/ })
  await expect(today).toContainText('126.25')
  await page.getByRole('button', { name: '隐藏全部金额' }).click()
  await expect(page.locator('body')).not.toContainText(/126\.25|200\.75|80\.01|615\.88|265\.85/)
  await expect(page.getByRole('button', { name: /每日订单趋势/ })).toBeVisible()
  await expect(page.locator('canvas').first()).toBeVisible()
  await expect(page.getByText('90 订单', { exact: true })).toBeVisible()
  await today.click()
  await expect(today).toContainText('126.25')
  await expect(total).toContainText('••••••')
  await page.getByRole('button', { name: '7天', exact: true }).click()
  await expect(total).toContainText('••••••')
  await page.reload()
  await expect(today).toContainText('126.25')
  await expect(total).toContainText('••••••')
  await expect(page.locator('body')).not.toContainText(/80\.01|615\.88|265\.85/)
  await page.screenshot({ path: testInfo.outputPath('payment-visibility.png'), fullPage: true, animations: 'disabled' })
  await today.click()
  await page.getByRole('button', { name: '显示全部金额' }).click()
  await expect(total).toContainText('200.75')
  await expect(page.getByRole('button', { name: /每日收入/ })).toBeVisible()
  await expect(page.locator('body')).toContainText('615.88')
  await expect(page.locator('body')).toContainText('265.85')
})

// The existing desktop/mobile browser job also protects the lightweight result view.
test('animal test hides anomalous results and switches between visible animations', async ({ page }, testInfo) => {
  await prepareAdminGuide(page)
  await page.route(url => url.pathname === '/api/v1/pelican-tests/visibility', route => json(route, { visible: true }))
  await page.route(url => url.pathname === '/api/v1/pelican-tests', route => json(route, {
    items: [3, 2, 1].map(id => ({
      id, status: 'completed', model: 'gpt-6-astra', group_name: 'Test group', reasoning_effort: 'low',
      prompt: '创建一个HTML，内容是SVG绘制一个豆娘骑自行车的2D动画',
      created_at: `2026-11-09T0${id}:00:00Z`, duration_ms: 1000,
      html: `<html><body style="margin:0"><svg id="drawing-${id}" viewBox="0 0 400 300" xmlns="http://www.w3.org/2000/svg"><rect width="400" height="300" fill="#bce9f4"/><circle cx="130" cy="210" r="40" fill="none" stroke="#35695b" stroke-width="5"/><circle cx="280" cy="210" r="40" fill="none" stroke="#35695b" stroke-width="5"/><path d="M130 210 L180 145 L230 210 Z M180 145 L280 210" fill="none" stroke="#d87642" stroke-width="6"/><ellipse cx="195" cy="100" rx="40" ry="12" fill="#7aa868"/></svg></body></html>`,
      visual_judgement: { state: id === 3 ? 'anomalous' : 'passed', score: id === 3 ? 20 : 88, threshold: 70,
        reason: '只在详情中出现的完整评分说明', judge_model: 'fixture-vision', sample_count: 3 }
    })), total: 3, page: 1, page_size: 33
  }))
  await page.route(url => url.pathname === '/setup/status', route => json(route, { needs_setup: false }))
  await page.goto('/pelican-test')
  await expect(page).toHaveURL(/\/pelican-test$/)
  await expect(page.locator('iframe')).toHaveCount(1)
  await expect(page.locator('iframe[data-preview-state="active"]')).toHaveAttribute('srcdoc', /drawing-2/)
  await expect(page.getByRole('button', { name: /11-09/ })).toHaveCount(2)
  await expect(page.getByRole('button', { name: /11-09.*(11:00|异常)/ })).toHaveCount(0)
  await expect(page.locator('[data-testid="pelican-ribbon"]')).toHaveText('通过')
  await expect(page.getByText('只在详情中出现的完整评分说明')).not.toBeVisible()
  await expect(page.locator('pre').filter({ hasText: '豆娘' })).not.toBeVisible()
  await expect(page.locator('[data-testid="pelican-details"]')).not.toHaveAttribute('open', '')
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true)
  await page.screenshot({ path: testInfo.outputPath('animal-single-preview.png'), fullPage: true })
  await page.getByRole('button', { name: /11-09 09:00.*通过/ }).click()
  await expect(page.locator('iframe[data-preview-state="active"]')).toHaveAttribute('srcdoc', /drawing-1/)
  await expect(page.locator('iframe')).toHaveCount(1)
  await page.getByText('评分与测试详情', { exact: true }).click()
  await expect(page.getByText('只在详情中出现的完整评分说明')).toBeVisible()
})
