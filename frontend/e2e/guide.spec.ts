import { expect, test, type Page, type Route } from '@playwright/test'
import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'

const publicSettings = {
  registration_enabled: true,
  email_verify_enabled: false,
  force_email_on_third_party_signup: false,
  registration_email_suffix_whitelist: [],
  password_reset_enabled: true,
  invitation_code_enabled: false,
  turnstile_enabled: false,
  turnstile_site_key: '',
  aliyun_captcha_enabled: false,
  aliyun_captcha_scene_id: '',
  aliyun_captcha_prefix: '',
  aliyun_captcha_region: 'cn',
  site_name: 'AIFXO',
  site_logo: '',
  site_subtitle: '',
  api_base_url: 'https://api.aifxo.com',
  contact_info: '',
  doc_url: '',
  home_content: '',
  compact_home_enabled: false,
  hide_ccs_import_button: false,
  payment_enabled: false,
  risk_control_enabled: false,
  table_default_page_size: 20,
  table_page_size_options: [10, 20, 50],
  custom_menu_items: [],
  custom_endpoints: [],
  linuxdo_oauth_enabled: false,
  wechat_oauth_enabled: false,
  oidc_oauth_enabled: false,
  oidc_oauth_provider_name: 'OIDC',
  github_oauth_enabled: false,
  google_oauth_enabled: false,
  backend_mode_enabled: true,
  version: 'e2e',
  balance_low_notify_enabled: false,
  account_quota_notify_enabled: false,
  balance_low_notify_threshold: 0,
  channel_monitor_enabled: false,
  channel_monitor_default_interval_seconds: 60,
  available_channels_enabled: false,
  model_plaza_enabled: false,
  model_plaza_require_auth: false,
  plugin_management_enabled: false,
  service_quota_enabled: false,
  affiliate_enabled: false,
}

function json(route: Route, body: unknown) {
  return route.fulfill({
    status: 200,
    contentType: 'application/json',
    body: JSON.stringify(body),
  })
}

async function changeLanguage(page: Page, lang: 'en' | 'zh') {
  const header = page.locator('header')
  await header.getByTitle(lang === 'en' ? '中文' : 'English', { exact: true }).click()
  await header.getByRole('button', { name: lang === 'en' ? /English/ : /中文/ }).click()
  await expect(page.locator('html')).toHaveAttribute('lang', lang)
}

async function preparePublicGuide(page: Page, backendMode = true, pricing = false) {
  await page.addInitScript((settings) => {
    localStorage.clear()
    localStorage.setItem('theme', 'light')
    Object.defineProperty(window, '__APP_CONFIG__', {
      configurable: true,
      writable: true,
      value: settings,
    })
  }, { ...publicSettings, backend_mode_enabled: backendMode, model_plaza_enabled: pricing })

  await page.route('**/setup/status**', (route) => json(route, {
    code: 0,
    message: 'ok',
    data: { needs_setup: false, step: 'complete' },
  }))
  await page.route('**/api/v1/settings/guide**', (route) => json(route, {
    code: 0,
    message: 'ok',
    data: {
      content: '',
      chapters: [],
      version: 0,
      updated_at: '',
      has_custom_content: false,
      display_mode: 'bundled',
    },
  }))
}

// Exercise the built entry using the server's production script policy, with
// the exact same-origin embedding exception used for this document only.
const configSource = readFileSync(resolve(process.cwd(), '../backend/internal/config/config.go'), 'utf8')
const defaultPolicy = configSource.match(/const DefaultCSPPolicy = "([^"]+)"/)?.[1]
if (!defaultPolicy) throw new Error('DefaultCSPPolicy was not found')
const guidePolicy = defaultPolicy.replace('__CSP_NONCE__', "'nonce-guide-browser-check'")
  .replace("frame-ancestors 'none'", "frame-ancestors 'self'")

async function applyGuideCsp(page: Page) {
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

test('public guide workflow under production CSP', async ({ context, page }, testInfo) => {
  const errors: string[] = []
  page.on('pageerror', (error) => errors.push(error.message))
  page.on('console', (message) => {
    if (message.type() === 'error' && /content security policy|violates.*directive/i.test(message.text())) errors.push(message.text())
  })
  await context.grantPermissions(['clipboard-read', 'clipboard-write'])
  await preparePublicGuide(page)
  await applyGuideCsp(page)
  await page.goto('/guide')

  const frame = page.frameLocator('[data-test="aifxo-guide-frame"]')
  await expect(frame.locator('#overview.active')).toBeVisible()
  await expect(frame.locator('.page')).toHaveCount(15)
  await expect(frame.locator('script:not([src])')).toHaveCount(0)
  await expect(frame.locator('body')).not.toContainText('本地预览')
  await expect(frame.locator('body')).not.toContainText('HTML 预览版')
  await expect(frame.locator('a[href*="127.0.0.1"], a[href*="localhost"]')).toHaveCount(0)

  // Search works within the isolated page and updates the shareable /guide hash.
  await frame.locator('#search').fill('流式输出')
  await frame.locator('#search').press('Enter')
  await expect(frame.locator('#streaming.active')).toBeVisible()
  await expect(page).toHaveURL(/#streaming$/)
  await expect(frame.locator('#streaming')).toContainText('response.completed')
  await expect(frame.locator('#streaming')).toContainText('[DONE]')

  // The default flow ends with a usage check. File instructions are opt-in.
  await page.evaluate(() => { window.location.hash = '#codex' })
  await expect(frame.locator('#codex.active')).toBeVisible()
  await expect(frame.locator('#codex > h2')).toHaveText([
    '1. 安装客户端', '2. 用 CC Switch 一键配置', '3. 重启 Codex 并验证'
  ])
  await expect(frame.locator('#codex')).toContainText('Codex CLI (HTTP)')
  await expect(frame.locator('#codex-manual > summary')).toBeVisible()
  await expect(frame.locator('#codex-config')).not.toBeVisible()
  await expect(frame.locator('#toc a[href="#codex-config"]')).toHaveCount(0)
  await frame.locator('#codex-manual > summary').click()
  await expect(frame.locator('#codex-config')).toBeVisible()
  await expect(frame.locator('#toc a[href="#codex-config"]')).toHaveCount(1)
  await frame.locator('#codex-manual > summary').click()
  await expect(frame.locator('#codex-auth-file')).not.toBeVisible()

  // Deep links from the parent page reveal hidden panels and preserve file guidance.
  await page.evaluate(() => { window.location.hash = '#codex-auth-file' })
  await expect(frame.locator('#codex.active')).toBeVisible()
  await expect(frame.locator('#codex-auth-file')).toBeVisible()
  await expect(frame.locator('#legacy-mode')).toBeVisible()
  await expect(frame.locator('#desktop-install')).toBeVisible()
  const auth = frame.locator('[data-code="codex-auth"]')
  await expect(auth).toContainText('"OPENAI_API_KEY": "YOUR-API-KEY"')
  await expect(auth).not.toContainText('auth_mode')
  await auth.getByRole('button', { name: '复制代码' }).click()
  await expect.poll(() => page.evaluate(() => navigator.clipboard.readText()))
    .toBe('{\n  "OPENAI_API_KEY": "YOUR-API-KEY"\n}')

  // The gallery loads one selected image only after expansion.
  const gallery = frame.locator('#desktop-install .gallery').first()
  await expect(gallery.locator('img')).not.toHaveAttribute('src')
  await gallery.locator('summary').click()
  await expect.poll(() => gallery.locator('img').evaluate((image) => (image as HTMLImageElement).naturalWidth)).toBeGreaterThan(0)
  const firstImage = await gallery.locator('img').getAttribute('src')
  await gallery.getByRole('button', { name: '下一张截图' }).click()
  await expect(gallery.locator('img')).not.toHaveAttribute('src', firstImage || '')
  await gallery.getByRole('button', { name: '放大当前截图' }).click()
  await expect(frame.locator('dialog')).toBeVisible()
  await frame.getByRole('button', { name: '关闭预览' }).click()
  await expect(frame.locator('dialog')).not.toBeVisible()

  await page.evaluate(() => { window.location.hash = '#tools' })
  await expect(frame.locator('#tools.active')).toBeVisible()
  await expect(frame.locator('#tools-switch-panel')).toBeVisible()
  await expect(frame.locator('#tools-aifxo-panel')).not.toBeVisible()
  await frame.getByRole('tab', { name: 'AIFXO 配置工具', exact: true }).click()
  await expect(frame.locator('#tools-aifxo-panel')).toBeVisible()
  await expect(frame.locator('.download-row a')).toHaveAttribute('href',
    'https://github.com/Gnsvip/sub2api-czc/releases/download/czc-v2026.11.15.4/AIFXO-Config-1.2.0-Windows-x64.zip')
  await frame.getByRole('tab', { name: 'CC Switch', exact: true }).click()
  await expect(frame.locator('#tools-switch-panel')).toBeVisible()
  await expect(frame.locator('#tools-aifxo-panel')).not.toBeVisible()

  if (testInfo.project.name === 'mobile-390x844') {
    await frame.getByRole('button', { name: '展开目录' }).click()
    await expect(frame.locator('.menu')).toHaveAttribute('aria-expanded', 'true')
    await frame.locator('.sidebar a[href="#usage"]').click()
    await expect(frame.locator('.menu')).toHaveAttribute('aria-expanded', 'false')
    await expect(page).toHaveURL(/#usage$/)
  } else {
    await expect(frame.locator('.sidebar')).toBeVisible()
  }

  // Every page fits a narrow viewport, and only one article is active.
  const ids = await frame.locator('.page').evaluateAll((pages) => pages.map((item) => item.id))
  for (const id of ids) {
    await page.evaluate((hash) => { window.location.hash = hash }, `#${id}`)
    await expect(frame.locator(`#${id}.active`)).toBeVisible()
    await expect(frame.locator('.page.active')).toHaveCount(1)
    const layout = await frame.locator('html').evaluate((html) => ({
      documentWidth: html.scrollWidth, viewportWidth: html.clientWidth,
    }))
    expect(layout.documentWidth, id).toBeLessThanOrEqual(layout.viewportWidth + 1)
  }
  const links = await frame.locator('a[href^="https://"]').evaluateAll((anchors) => anchors.map((anchor) => ({
    target: anchor.getAttribute('target'), rel: anchor.getAttribute('rel'),
  })))
  for (const link of links) {
    expect(link.target).toBe('_blank')
    expect(link.rel).toContain('noopener')
  }
  expect(errors).toEqual([])
  await page.evaluate(() => { window.location.hash = '#overview' })
  await expect(frame.locator('#overview.active')).toBeVisible()
  await page.screenshot({ path: testInfo.outputPath(`guide-${testInfo.project.name}-viewport.png`) })
})

test('legacy chapter links still open the corresponding modern section', async ({ page }) => {
  await preparePublicGuide(page)
  await applyGuideCsp(page)
  await page.goto('/guide#recharge')
  const frame = page.frameLocator('[data-test="aifxo-guide-frame"]')
  await expect(frame.locator('#start.active')).toBeVisible()
})

test('landing page uses the local guide, loads one scene at a time and respects reduced motion', async ({ page }, info) => {
  await preparePublicGuide(page, false)
  await page.route('**/settings/public**', route => json(route, {
    code: 0, data: { ...publicSettings, backend_mode_enabled: false }
  }))
  const models: string[] = []
  const engines: string[] = []
  page.on('request', req => { if (/home-three|characterScene/.test(req.url())) engines.push(req.url()) })
  page.on('request', req => { if (req.url().includes('.glb')) models.push(req.url()) })
  await page.emulateMedia({ reducedMotion: 'reduce' })
  await page.goto('/home')
  await expect(page.locator('.landing h1')).toContainText('全球顶级大模型')
  await expect(page.locator('.landing .access a[href="/login"]')).toHaveText('登录')
  await expect(page.locator('.landing .access a[href="/register"]')).toHaveText('注册')
  await expect(page.locator('.landing .start[href="/register"]')).toContainText('立即注册')
  await expect(page.locator('.landing .buttons a[href="/guide"]')).toBeVisible()
  await expect(page.locator('a[href*="model-plaza"]')).toHaveCount(0)
  // CI uses software WebGL. Leave time for the full sequence of screenshots and
  // trace collection, while keeping the per-model readiness deadlines below.
  info.setTimeout(160000)
  await expect(page.locator('.features article')).toHaveCount(4)
  await expect(page.locator('.features')).toContainText('多账号自动切换')
  const lamp = page.locator('.copy .eyebrow')
  await expect(lamp).toBeVisible()
  await expect(lamp).toHaveText('欢迎使用 aifxo.com API')
  await expect(page.locator('.landing header')).not.toContainText('aifxo.com')
  await expect(page.locator('#quick .address code')).toHaveText('https://api.aifxo.com')
  await expect(page.locator('.benefits li')).toHaveText(['¥1 = $1 计价', '按量计费', '余额永不过期', '多账号自动切换'])
  const faq = page.locator('#help details')
  await expect(faq).toHaveCount(7)
  await expect(page.locator('#help summary')).toHaveText([
    '价格是怎么计算的？', '使用会影响我自己的账号吗？', '和直接使用官方有什么区别？', '余额会过期吗？',
    '在哪里创建 API 密钥？', '接入地址需要加 /v1 吗？', '为什么有些模型无法使用？'
  ])
  const menu = page.locator('.landing header nav')
  await expect(menu.getByRole('link', { name: '快速接入' })).toHaveAttribute('href', '#quick')
  await expect(menu.getByRole('link', { name: '接入教程' })).toHaveAttribute('href', '/guide')
  await expect(menu.getByRole('link', { name: '联系方式' })).toHaveAttribute('href', '/guide#support')
  expect(await menu.evaluate(el => new Set([...el.children].map(child => child.getBoundingClientRect().top)).size)).toBe(1)
  await page.screenshot({ path: info.outputPath('home-welcome.png'), animations: 'disabled' })
  await faq.first().locator('summary').click()
  await expect(faq.first().locator('p')).toBeVisible()
  await expect(faq.first()).toContainText('0.25')
  await faq.first().locator('summary').click()
  expect(await lamp.evaluate(el => getComputedStyle(el, '::before').animationName)).toBe('none')
  const stage = page.locator('.showcase')
  await stage.scrollIntoViewIfNeeded()
  await expect(stage.locator('.figure img')).toBeVisible()
  const figure = stage.locator('.figure')
  const love = stage.locator('.love')
  const speech = stage.locator('.speech')
  if (info.project.use.hasTouch) await figure.tap()
  else await figure.click()
  await expect(love).toContainText('+1')
  await expect(speech).toContainText('用户点了我')
  await figure.click({ clickCount: 2, delay: 30 })
  await expect(love).toContainText('+3')
  await expect(speech).toContainText('排除手滑')
  await expect(love).toHaveCount(0)
  await figure.press('Enter')
  await expect(love).toContainText('+1')
  await stage.locator('.next').click()
  await expect(stage).toHaveAttribute('data-character', 'gpt')
  await expect(love).toHaveCount(0)
  await stage.locator('.prev').click()
  await expect(stage).toHaveAttribute('data-character', 'deepseek')
  for (const [name, pad] of [['DeepSeek', 0.054], ['Claude', 0.043], ['Gemini', 0.055], ['ChatGPT', 0.034]] as const) {
    await stage.getByText(name, { exact: true }).click()
    const poster = stage.locator('.figure img[alt="' + name + '"]')
    await expect(poster).toBeVisible()
    await expect.poll(() => poster.evaluate((el, inset) => {
      const img = el.getBoundingClientRect()
      const shadow = document.querySelector('.foot-shadow')!.getBoundingClientRect()
      return Math.abs(img.bottom - img.height * inset - (shadow.y + shadow.height / 2))
    }, pad)).toBeLessThan(1.5)
    if (name === 'Claude') {
      await page.screenshot({ path: info.outputPath('home-claude-poster.png') })
      const canvas = await stage.locator('canvas').elementHandle()
      await changeLanguage(page, 'en')
      await expect(page.locator('.landing h1')).toContainText('leading AI models')
      await expect(menu.getByRole('link', { name: 'Setup guide' })).toHaveAttribute('href', '/guide')
      await expect(menu.getByRole('link', { name: 'Contact' })).toBeInViewport({ ratio: 1 })
      await page.screenshot({ path: info.outputPath('home-english.png'), animations: 'disabled' })
      await expect(menu.getByRole('link', { name: 'Contact' })).toBeInViewport({ ratio: 1 })
      await expect(stage).toHaveAttribute('data-character', 'claude')
      await changeLanguage(page, 'zh')
      await expect(menu.getByRole('link', { name: '联系方式' })).toBeInViewport({ ratio: 1 })
      await expect(stage).toHaveAttribute('data-character', 'claude')
      expect(await canvas!.evaluate(el => el.isConnected)).toBe(true)
    }
  }
  expect(models).toHaveLength(0)
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBeTruthy()
  await page.screenshot({ path: info.outputPath('home-still.png') })
  const gpu = await page.evaluate(() => !!document.createElement('canvas').getContext('webgl2'))
  if (!gpu) {
    info.annotations.push({ type: 'fallback', description: 'WebGL2 unavailable, poster verified' })
    return
  }
  await page.emulateMedia({ reducedMotion: 'no-preference' })
  await page.waitForTimeout(800)
  expect(models).toEqual([])
  expect(engines).toEqual([])
  await figure.click()
  await expect(stage.locator('canvas.ready')).toHaveCount(1, { timeout: 15000 })
  await expect(stage.locator('.figure img')).toHaveCount(0)
  expect(await lamp.evaluate(el => getComputedStyle(el, '::before').animationName)).not.toBe('none')
  expect(await stage.locator('canvas').evaluate(el => parseFloat(getComputedStyle(el).transitionDuration))).toBeGreaterThan(0)
  expect(models).toHaveLength(1)
  expect(models[0]).toContain('gpt')
  await page.screenshot({ path: info.outputPath('home-3d.png') })
  for (const [name, id] of [['DeepSeek', 'deepseek'], ['Claude', 'claude'], ['Gemini', 'gemini']] as const) {
    await stage.getByText(name, { exact: true }).click()
    await expect(stage).toHaveAttribute('data-character', id)
    await expect(stage.locator('canvas.ready')).toHaveCount(1, { timeout: 15000 })
    await expect(stage.locator('.figure img')).toHaveCount(0)
    await page.screenshot({ path: info.outputPath('home-' + id + '.png') })
  }
  expect(models).toHaveLength(4)
  for (const name of ['DeepSeek', 'Claude', 'ChatGPT']) await stage.getByText(name, { exact: true }).click()
  // Software WebGL can stall the locator's last backoff poll. Check each
  // rendered frame within the same five seconds, then verify the loaded scene.
  await page.waitForFunction(
    () => document.querySelector('.showcase')?.getAttribute('data-character') === 'gpt',
    undefined, { polling: 'raf', timeout: 5000 }
  )
  await expect(stage.locator('canvas.ready')).toHaveCount(1, { timeout: 15000 })
  await expect(stage).toHaveAttribute('data-character', 'gpt')
  await expect(stage.locator('.figure img')).toHaveCount(0)
  // On phones the preceding clicks can leave only the character selector
  // visible. Let Playwright scroll and hit-test the figure before pressing.
  await figure.scrollIntoViewIfNeeded()
  await figure.hover()
  const box = (await figure.boundingBox())!
  const cx = box.x + box.width / 2
  const cy = box.y + box.height / 2
  await page.mouse.down()
  await expect(figure).toHaveClass(/holding/)
  await page.mouse.move(cx - 60, cy)
  await page.mouse.move(cx + 60, cy)
  await page.mouse.up()
  await expect(figure).not.toHaveClass(/holding/)
  await expect(stage).toHaveAttribute('data-character', 'gpt')
  await expect(love).toHaveCount(0)
  const requests = models.length
  // Pointer triples are covered above. Send the keyboard-equivalent activations
  // in one browser task so software WebGL cannot stall between input commands
  // past the 450 ms boost threshold.
  await figure.evaluate((button: HTMLButtonElement) => {
    for (let i = 0; i < 3; i++) button.click()
  })
  await expect(love).toContainText('+3')
  await expect(speech).toContainText('翅膀张开')
  await page.screenshot({ path: info.outputPath('home-switched.png') })
  expect(models).toHaveLength(requests)
})

test('price cards show one group in CNY and stay off the homepage', async ({ page }, info) => {
  await preparePublicGuide(page, false, true)
  await page.route('**/settings/public**', route => json(route, {
    code: 0, data: { ...publicSettings, backend_mode_enabled: false, model_plaza_enabled: true }
  }))
  const prices = { input_price: 4e-6, output_price: 20e-6, cache_write_price: 5e-6, cache_read_price: 0.2e-6 }
  const groups = ['Claude Kiro', 'Claude Max', 'Claude Max Plus'].map((name, i) => ({
    name, id: i + 1, platform: 'anthropic', description: '按分组选择适合的模型。',
    rate_multiplier: [0.4, 1.1, 1.2][i], subscription_type: 'standard',
    models: ['opus', 'sonnet', 'haiku'].map(model => ({
      name: model + '-' + (i + 1), platform: 'anthropic',
      pricing: { ...prices, billing_mode: 'token', intervals: [] }, official_pricing: prices
    }))
  }))
  await page.route('**/api/v1/model-plaza*', route => json(route, { code: 0, data: { description: '', groups } }))
  await page.goto('/home')
  await expect(page.locator('.features article')).toHaveCount(4)
  await expect(page.locator('a[href*="model-plaza"]')).toHaveCount(0)
  await page.goto('/model-plaza')
  const table = page.locator('.yuan-table')
  await expect(page.locator('.price-group')).toHaveCount(3)
  await expect(table.locator('tbody tr')).toHaveCount(3)
  await expect(table).toContainText('¥1.6')
  await expect(table).toContainText('¥28')
  await expect(table).toContainText('省 94%')
  await expect(table).toContainText('¥0.08')
  await expect(page.locator('.price-group').first()).toContainText('0.6 折')
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBeTruthy()
  await page.screenshot({ path: info.outputPath('home-prices.png') })
  await page.locator('.price-group').nth(1).click()
  await expect(table).toContainText('opus-2')
  await expect(table).not.toContainText('opus-1')
  await page.getByRole('button', { name: '官方参考价', exact: true }).click()
  await expect(table).toContainText('¥28')
  await expect(table).not.toContainText('¥4.4')
  await expect(table.locator('.savings')).toHaveCount(0)
})

test('public contact link opens the full support chapter in place without a dialog', async ({ page }, info) => {
  await preparePublicGuide(page, false)
  await page.route('**/settings/public**', route => json(route, {
    code: 0, data: { ...publicSettings, backend_mode_enabled: false }
  }))
  await page.emulateMedia({ reducedMotion: 'reduce' })
  await page.goto('/home')
  await page.locator('.landing header nav').getByRole('link', { name: '联系方式' }).click()
  await expect(page).toHaveURL(/\/guide#support$/)
  await expect(page.getByRole('dialog')).toHaveCount(0)
  const support = page.frameLocator('[data-test="aifxo-guide-frame"]').locator('#support.active')
  await expect(support.locator('h1')).toBeVisible()
  await expect(support.getByRole('button', { name: '复制 QQ' })).toBeVisible()
  await expect(support.getByRole('button', { name: '复制群号' })).toBeVisible()
  await expect(support.locator('[data-code="support"]')).toContainText('客户端')
  await expect.poll(() => support.locator('#support-qr').evaluate(el => (el as HTMLImageElement).naturalWidth)).toBeGreaterThan(0)
  await page.screenshot({ path: info.outputPath('home-contact.png'), animations: 'disabled' })
})

test('white label keeps local contact and guide links isolated across guest and console pages', async ({ page }, info) => {
  info.setTimeout(60000)
  const site = {
    ...publicSettings, backend_mode_enabled: false, white_label_enabled: true,
    site_name: '独立站', site_logo: '/logo.svg', api_base_url: 'https://tenant.invalid/bridge',
  }
  const requests: string[] = []
  const errors: string[] = []
  page.on('pageerror', error => errors.push(error.message))
  page.on('request', request => {
    if (/aifxo|\/guide-content(?:[/?]|$)/i.test(request.url())) requests.push(request.url())
  })
  await page.addInitScript(settings => {
    const example = new URLSearchParams(location.search).get('example')
    localStorage.setItem('sub2api_locale', 'zh')
    Object.defineProperty(window, '__APP_CONFIG__', {
      configurable: true, writable: true, value: {
        ...settings,
        white_label_custom_guide: example === 'published',
        doc_url: example === 'external' ? 'https://docs.tenant.invalid/start' : '',
        contact_info: example === 'external' ? 'help@tenant.invalid' : '',
      },
    })
  }, site)
  const user = { id: 71, username: 'preview', email: 'preview@example.test', role: 'user', balance: 20, status: 'active' }
  let published = false
  await page.route('**/setup/status**', route => json(route, { code: 0, data: { needs_setup: false, step: 'complete' } }))
  await page.route('**/api/v1/**', route => {
    const path = new URL(route.request().url()).pathname.slice('/api/v1/'.length)
    const data: Record<string, unknown> = {
      'settings/public': site,
      'auth/me': { ...user, run_mode: 'standard' }, 'announcements': [], 'personal-menu': [], 'subscriptions/active': [],
      'user/cc-switch/installers': { disabled: true }, 'usage/stats': {}, 'groups/available': [],
      'pelican-tests/visibility': { visible: false }, 'keys': { items: [], total: 0 },
      'settings/guide': published
        ? { display_mode: 'custom', version: 1, updated_at: '2026-12-20T00:00:00Z', has_custom_content: true,
            chapters: [{ slug: 'first', title: '本站接入', content: '## 本站接入\n\n请使用独立站的 API 地址。' }] }
        : { display_mode: 'disabled', version: 0, updated_at: '', has_custom_content: false, chapters: [] },
    }
    return json(route, { code: 0, data: data[path] ?? {} })
  })
  const checkBrand = async () => {
    await expect(page.locator('body')).not.toContainText(/aifxo|1038539305|806012241/i)
    await expect(page.locator('iframe[src*="guide-content"],a[href*="aifxo" i],a[href="/guide#support"]')).toHaveCount(0)
  }
  await page.goto('/home')
  await expect(page.locator('.landing .brand')).toHaveText(site.site_name)
  await expect(page.locator('#quick .address code')).toHaveText(site.api_base_url)
  await expect(page.locator('a[href="/guide"],a[href="#contact"]')).toHaveCount(0)
  await checkBrand()
  await page.goto('/guide#support')
  await expect(page.getByText('本站教程暂不可用。')).toBeVisible()
  await checkBrand()
  await page.goto('/home?example=external')
  await expect(page.locator('#contact')).toContainText('help@tenant.invalid')
  await expect(page.locator('.landing .buttons a[href="https://docs.tenant.invalid/start"]')).toBeVisible()
  await checkBrand()
  await page.screenshot({ path: info.outputPath('white-label-home.png'), animations: 'disabled' })
  published = true
  await page.goto('/guide?example=published')
  await expect(page.locator('[data-test="guide-content"]')).toContainText('请使用独立站的 API 地址。')
  await expect(page.locator('header a[href="/home"]')).toContainText(site.site_name)
  await checkBrand()
  for (const path of ['/login', '/register']) {
    await page.goto(path)
    await expect(page.locator('.entry-form form')).toBeVisible()
    await expect(page.locator('h1')).toHaveText(site.site_name)
    await checkBrand()
  }
  await page.addInitScript(account => {
    localStorage.setItem('auth_token', 'browser-test-token')
    localStorage.setItem('auth_user', JSON.stringify(account))
    localStorage.setItem('user_guide_71_user_v4_interactive', 'true')
  }, user)
  await page.goto('/connect')
  await expect(page.locator('.console-guide')).toBeVisible()
  await expect(page.locator('.console-guide a[href="/guide"]')).toHaveCount(0)
  await expect(page.locator('.console-guide details code')).toHaveText(site.api_base_url)
  await checkBrand()
  await page.goto('/keys')
  await expect(page.locator('.sidebar-brand')).toHaveText(site.site_name)
  await expect(page.locator('main')).toBeVisible()
  await checkBrand()
  expect(requests).toEqual([])
  expect(errors).toEqual([])
})

test('login and signup place their only switch directly under the primary action before OAuth', async ({ page }, info) => {
  await preparePublicGuide(page, false)
  await page.route('**/settings/public**', route => json(route, {
    code: 0, data: { ...publicSettings, backend_mode_enabled: false, registration_enabled: true, github_oauth_enabled: true }
  }))
  await page.goto('/login')
  const card = page.locator('.entry-form')
  await expect(card.locator('h2')).toHaveText('欢迎回来')
  await expect(card.locator('form')).toContainText('GitHub')
  await expect(page.locator('a[href="/register"]')).toHaveCount(1)
  const signup = card.locator('form button[type="submit"] + nav a[href="/register"]')
  await expect(signup).toHaveText(/还没注册？\s*立即注册/)
  await expect(card.locator('form nav ~ div')).toContainText(['GitHub'])
  await page.screenshot({ path: info.outputPath('login-switch.png'), fullPage: true, animations: 'disabled' })
  await signup.click()
  await expect(page).toHaveURL(/\/register$/)
  await expect(card.locator('h2')).toHaveText('注册')
  await expect(card.locator('form')).toBeVisible()
  await expect(card).toContainText('GitHub')
  await expect(page.locator('a[href="/login"]')).toHaveCount(1)
  const signin = card.locator('form + nav a[href="/login"]')
  await expect(signin).toHaveText(/已经注册？\s*去登录/)
  await expect(card.locator('form + nav ~ div')).toContainText(['GitHub'])
  await page.screenshot({ path: info.outputPath('register-switch.png'), fullPage: true, animations: 'disabled' })
  await signin.click()
  await expect(page).toHaveURL(/\/login$/)
})

test('admin dashboard cards follow the selected model usage interval', async ({ page }, info) => {
  const settings = { ...publicSettings, site_name: 'Example', site_logo: '/logo.svg', backend_mode_enabled: false }
  const user = { id: 1, username: 'admin', email: 'admin@example.test', role: 'admin', status: 'active', balance: 0, concurrency: 10 }
  await page.addInitScript(({ settings, user }) => {
    localStorage.setItem('auth_token', 'browser-test-token')
    localStorage.setItem('auth_user', JSON.stringify(user))
    localStorage.setItem('admin_guide_1_admin_v4_interactive', 'true')
    localStorage.setItem('sub2api_locale', 'zh')
    Object.defineProperty(window, '__APP_CONFIG__', { value: settings, writable: true, configurable: true })
  }, { settings, user })
  await page.route('**/*', route => {
    const { hostname, pathname, searchParams } = new URL(route.request().url())
    if (hostname !== '127.0.0.1' && hostname !== 'localhost') return route.abort()
    const ok = (data: unknown) => json(route, { code: 0, data })
    if (pathname.endsWith('/setup/status')) return ok({ needs_setup: false })
    if (!pathname.startsWith('/api/v1/')) return route.continue()
    if (pathname.endsWith('/auth/me')) return ok({ ...user, run_mode: 'standard' })
    if (pathname.endsWith('/settings/public') || pathname.endsWith('/admin/settings')) return ok(settings)
    if (pathname.endsWith('/dashboard/snapshot-v2')) {
      // The calendar-day and all-time numbers must never supply an interval card.
      const stats = { total_api_keys: 56, active_api_keys: 52, total_accounts: 20, normal_accounts: 18,
        total_requests: 3750, today_requests: 11, total_users: 150, today_new_users: 3, active_users: 27,
        today_tokens: 321, today_actual_cost: 1, today_account_cost: 2, today_cost: 3,
        total_tokens: 120_000_000, total_actual_cost: 81, total_account_cost: 137, total_cost: 280,
        rpm: 5, tpm: 10000, average_duration_ms: 1400 }
      const interval = (unit: 'time' | 'date') =>
        Date.parse(searchParams.get('end_' + unit) || '') - Date.parse(searchParams.get('start_' + unit) || '')
      const days = interval('time') === 86_400_000 ? 1 : interval('date') === 6 * 86_400_000 ? 7 : 0
      const models = interval('date') === 0 ? [
        { model: 'alpha', requests: 15, total_tokens: 1_250_000, actual_cost: 2, account_cost: 3, cost: 4 }
      ] : [
        { model: 'alpha', requests: 17 * days, total_tokens: 2_000_000 * days, actual_cost: 2 * days, account_cost: 4 * days, cost: 6 * days },
        { model: 'beta', requests: 25 * days, total_tokens: 1_500_000 * days, actual_cost: 3 * days, account_cost: 5 * days, cost: 7 * days }
      ]
      return ok({ stats: searchParams.get('include_stats') === 'true' ? stats : undefined, models, trend: [] })
    }
    if (pathname.endsWith('/users-ranking')) return ok({ ranking: [], total_requests: 12, total_tokens: 444 })
    if (pathname.endsWith('/users-trend')) return ok({ trend: [] })
    return ok([])
  })
  await page.goto('/admin/dashboard')
  const picker = page.locator('main .date-picker-trigger')
  const tokens = page.getByTestId('range-tokens')
  const requests = page.getByTestId('range-requests')
  await expect(picker).toHaveText('今天')
  await expect(tokens.locator('p')).toHaveText(['今日 Token', '1.25M', '$2.00 / $3.00 / $4.00'])
  await expect(requests.locator('p').first()).toHaveText('今日请求')
  await expect(requests.locator('p').nth(1)).toHaveText('15')
  await page.screenshot({ path: info.outputPath('dashboard-today.png'), fullPage: true, animations: 'disabled' })
  await picker.click()
  const panel = page.locator('.date-picker-dropdown')
  const apply = panel.getByRole('button', { name: '应用' })
  await panel.getByRole('button', { name: '近24小时' }).click()
  await apply.click()
  await expect(picker).toHaveText('近24小时')
  await expect(tokens.locator('p')).toHaveText(['近24小时 Token', '3.50M', '$5.00 / $9.00 / $13.00'])
  await expect(requests.locator('p').first()).toHaveText('近24小时请求')
  await expect(requests.locator('p').nth(1)).toHaveText('42')
  await page.screenshot({ path: info.outputPath('dashboard-24h.png'), fullPage: true, animations: 'disabled' })
  await picker.click()
  await panel.getByRole('button', { name: '近 7 天' }).click()
  if (page.viewportSize()!.width < 640) {
    await expect(panel).toBeInViewport({ ratio: 1 })
    await expect(apply).toBeInViewport({ ratio: 1 })
    expect(await panel.evaluate(el => el.scrollWidth <= el.clientWidth)).toBe(true)
    await page.screenshot({ path: info.outputPath('dashboard-date-picker.png'), animations: 'disabled' })
  }
  await apply.click()
  await expect(panel).toBeHidden()
  await expect(picker).toHaveText('近 7 天')
  await expect(tokens.locator('p')).toHaveText(['近 7 天 Token', '24.50M', '$35.00 / $63.00 / $91.00'])
  await expect(requests.locator('p').first()).toHaveText('近 7 天请求')
  await expect(requests.locator('p').nth(1)).toHaveText('294')
  await page.screenshot({ path: info.outputPath('dashboard-7d.png'), fullPage: true, animations: 'disabled' })
})

test('CC Switch prefers the authenticated local installer and only falls back on transfer failures', async ({ page }) => {
  const settings = { ...publicSettings, site_name: 'Example', backend_mode_enabled: false, white_label_enabled: true }
  const user = { id: 71, username: 'preview', email: 'preview@example.test', role: 'user', balance: 20, status: 'active' }
  await page.addInitScript(({ settings, user }) => {
    localStorage.setItem('auth_token', 'browser-test-token')
    localStorage.setItem('auth_user', JSON.stringify(user))
    localStorage.setItem('user_guide_71_user_v4_interactive', 'true')
    localStorage.setItem('sub2api_locale', 'zh')
    Object.defineProperty(window, '__APP_CONFIG__', { value: settings, writable: true, configurable: true })
  }, { settings, user })
  const filename = 'CC-Switch-v5.2.3-Windows.msi'
  const official = `https://dl.ccswitch.io/v5.2.3/${filename}`
  const body = 'synthetic installer'
  let mode = 'ready'
  let ready!: () => void
  const pending = new Promise<void>(resolve => { ready = resolve })
  let localRequests = 0
  let remoteRequests = 0
  await page.route('**/*', async route => {
    const request = route.request()
    const { hostname, pathname, searchParams } = new URL(request.url())
    if (request.url() === official) {
      remoteRequests++
      expect(request.headers().authorization).toBeUndefined()
      expect(request.headers().referer).toBeUndefined()
      return route.fulfill({ status: 200, contentType: 'application/x-msi', body })
    }
    if (hostname !== '127.0.0.1' && hostname !== 'localhost') return route.abort()
    if (pathname.endsWith('/setup/status')) return json(route, { code: 0, data: { needs_setup: false } })
    if (!pathname.startsWith('/api/v1/')) return route.continue()
    if (pathname.endsWith('/user/cc-switch/download/windows-x64')) {
      localRequests++
      expect(request.headers().authorization).toBe('Bearer browser-test-token')
      expect(searchParams.get('version')).toBe('5.2.3')
      expect(request.url()).not.toContain('browser-test-token')
      if (mode === 'ready') await pending
      if (mode === 'offline') return route.abort('connectionreset')
      if (mode === 'missing') return route.fulfill({ status: 404 })
      if (mode === 'disabled') return route.fulfill({ status: 409 })
      return route.fulfill({ status: 200, contentType: 'application/octet-stream', body: mode === 'short' ? 'partial' : body })
    }
    const data: Record<string, unknown> = {
      'settings/public': settings, 'auth/me': { ...user, run_mode: 'standard' },
      'announcements': [], 'personal-menu': [], 'subscriptions/active': [], 'pelican-tests/visibility': { visible: false },
      'user/cc-switch/installers': { version: '', downloads: {}, local: { 'windows-x64': { version: '5.2.3', size: body.length } } },
    }
    return json(route, { code: 0, data: data[pathname.slice('/api/v1/'.length)] ?? {} })
  })
  await page.goto('/connect')
  const system = page.getByRole('combobox', { name: '选择电脑系统' })
  await system.selectOption('windows-x64')
  const button = page.getByTestId('cc-switch-download')
  await expect(page.getByText('本站 v5.2.3', { exact: true })).toBeVisible()
  await expect(page.getByRole('link', { name: 'GitHub 备用下载' })).toHaveAttribute(
    'href', `https://github.com/farion1231/cc-switch/releases/download/v5.2.3/${filename}`
  )
  await button.click()
  await expect(button).toBeDisabled()
  await expect(button).toContainText('下载中')
  await expect(system).toBeDisabled()
  const saved = page.waitForEvent('download')
  ready()
  const file = await saved
  expect(file.suggestedFilename()).toBe(filename)
  expect(file.url()).toMatch(/^blob:/)
  expect(await file.failure()).toBeNull()
  expect(localRequests).toBe(1)
  expect(remoteRequests).toBe(0)
  for (const failure of ['short', 'missing', 'offline']) {
    mode = failure
    const [fallback] = await Promise.all([page.waitForEvent('download'), button.click()])
    expect(fallback.url()).toBe(official)
    expect(await fallback.failure()).toBeNull()
  }
  mode = 'disabled'
  await button.click()
  await expect(button).toHaveCount(0)
  await expect(page.getByRole('link', { name: 'GitHub 备用下载' })).toHaveCount(0)
  expect(localRequests).toBe(5)
  expect(remoteRequests).toBe(3)
})

test('专属菜单只在授权时显示，取消资格后无法从原地址读取', async ({ page }, info) => {
  const settings = { ...publicSettings, backend_mode_enabled: false, subscription_enabled: false }
  const user = { id: 71, email: 'preview@example.test', role: 'user', status: 'active', is_vip: true, balance: 0 }
  const entry = { id: 12, title: '会员交流群', icon: 'users', audience: 'svip', mode: 'page' }
  let opened = 0
  await page.addInitScript(({ settings, user }) => {
    localStorage.setItem('auth_token', 'browser-test-token')
    localStorage.setItem('auth_user', JSON.stringify(user))
    localStorage.setItem('sub2api_locale', 'zh')
    localStorage.setItem('user_guide_71_user_v4_interactive', 'true')
    Object.defineProperty(window, '__APP_CONFIG__', { value: settings, configurable: true, writable: true })
  }, { settings, user })
  await page.route('**/*', route => {
    const { hostname, pathname } = new URL(route.request().url())
    if (hostname !== '127.0.0.1' && hostname !== 'localhost') return route.abort()
    const ok = (data: unknown) => json(route, { code: 0, data })
    if (pathname.endsWith('/setup/status')) return ok({ needs_setup: false })
    if (!pathname.startsWith('/api/v1/')) return route.continue()
    if (pathname.endsWith('/settings/public')) return ok(settings)
    if (pathname.endsWith('/auth/me')) return ok({ ...user, run_mode: 'standard' })
    if (pathname.endsWith('/personal-menu')) return ok(user.is_vip ? [entry] : [])
    if (pathname.endsWith('/personal-menu/12')) {
      opened++
      return ok({ ...entry, content: '**仅限会员**', copy_text: '123456', image_data: '', url: '' })
    }
    if (pathname.endsWith('/pelican-tests/visibility')) return ok({ visible: false })
    return ok([])
  })
  await page.goto('/announcements')
  if (page.viewportSize()!.width < 1024) await page.getByRole('button', { name: '切换菜单' }).click()
  const link = page.locator('.self-nav a[href="/personal-menu/12"]')
  await expect(link).toContainText('SVIP')
  await link.scrollIntoViewIfNeeded()
  await page.screenshot({ path: info.outputPath('svip-sidebar.png'), animations: 'disabled' })
  expect(opened).toBe(0)
  await link.click()
  await expect(page.locator('main strong')).toHaveText('仅限会员')
  await expect(page.locator('main')).toContainText('123456')
  expect(opened).toBe(1)
  user.is_vip = false
  await page.reload()
  await expect(page.locator('main')).toContainText('该内容已下架或你无权查看。')
  await expect(link).toHaveCount(0)
  await expect(page.locator('body')).not.toContainText('123456')
  expect(opened).toBe(1)
})

test('console switches between single pages and retains appearance and read states', async ({ page, context }, info) => {
  await context.grantPermissions(['clipboard-read', 'clipboard-write'])
  const settings = { ...publicSettings, site_name: 'Example', site_logo: '/logo.svg', backend_mode_enabled: false, payment_enabled: true,
    channel_monitor_enabled: true, model_plaza_enabled: true, affiliate_enabled: true, subscription_enabled: false }
  const user = { id: 71, username: 'preview', email: 'preview@example.test', role: 'user', balance: 120, concurrency: 20, status: 'active', avatar_url: '/logo.svg' }
  await page.addInitScript(({ settings, user }) => {
    localStorage.setItem('auth_token', 'browser-test-token')
    localStorage.setItem('auth_user', JSON.stringify(user))
    localStorage.setItem('user_guide_71_user_v4_interactive', 'true')
    localStorage.setItem('sub2api_locale', 'zh')
    Object.defineProperty(window, '__APP_CONFIG__', { value: settings, writable: true, configurable: true })
  }, { settings, user })
  let reads = 0
  const installer = 'https://dl.ccswitch.io/v4.0.65/CC-Switch-v4.0.65-Windows.msi'
  const github = 'https://github.com/farion1231/cc-switch/releases/download/v4.0.65'
  const backupInstaller = github + '/CC-Switch-v4.0.65-Windows.msi'
  const latestInstaller = 'https://github.com/farion1231/cc-switch/releases/download/v5.2.4/CC-Switch-v5.2.4-Windows.msi'
  const latestArmInstaller = latestInstaller.replace('Windows.msi', 'Windows-arm64.msi')
  const customInstaller = 'https://downloads.example.org/cc-switch.msi'
  let downloadMode: 'auto' | 'custom' | 'hidden' = 'auto'
  let mirrorUnavailable = false
  const downloads: string[] = []
  await page.route('**/*', route => {
    const { hostname, pathname } = new URL(route.request().url())
    if ([installer, backupInstaller, latestInstaller, customInstaller].includes(route.request().url())) {
      downloads.push(route.request().url())
      const headers = route.request().headers()
      expect(headers.authorization).toBeUndefined()
      expect(headers.referer).toBeUndefined()
      // Mirror the official MSI response without downloading or executing a binary.
      return route.fulfill({ status: 200, contentType: 'application/x-msi', body: 'synthetic installer' })
    }
    if (hostname !== '127.0.0.1' && hostname !== 'localhost') return route.abort()
    if (pathname.endsWith('/setup/status')) return json(route, { code: 0, data: { needs_setup: false } })
    if (!pathname.startsWith('/api/v1/')) return route.continue()
    if (pathname.endsWith('/announcements/8/read')) reads++
    const data: Record<string, unknown> = {
      'auth/me': { ...user, run_mode: 'standard' }, 'settings/public': settings,
      'personal-menu': [],
      'announcements': [{ id: 8, title: '测试公告', content: '**演示内容**', created_at: '2026-12-18T12:01:00Z' }],
      'user/security-records': { items: [{ model: 'demo', excerpt: '脱敏摘要', created_at: '2026-12-18T12:01:00Z' }], has_more: false },
      'pelican-tests/visibility': { visible: true }, 'subscriptions/active': [],
      'usage/stats': { total_actual_cost: 5.49 }, 'keys': { items: [], total: 0 }, 'groups/available': []
    }
    if (pathname.endsWith('/user/cc-switch/installers')) {
      if (downloadMode !== 'auto') {
        return json(route, { code: 0, data: {
          version: '', downloads: {},
          ...(downloadMode === 'hidden' ? { disabled: true } : { custom_url: customInstaller })
        } })
      }
      return json(route, { code: 0, data: {
        version: mirrorUnavailable ? '' : '4.0.65',
        downloads: mirrorUnavailable ? {} : {
          'windows-x64': installer,
          macos: 'https://dl.ccswitch.io/v4.0.65/CC-Switch-v4.0.65-macOS.dmg',
          'linux-x64': 'https://dl.ccswitch.io/v4.0.65/CC-Switch-v4.0.65-Linux-x86_64.AppImage'
        },
        github: { version: '5.2.4', downloads: { 'windows-x64': latestInstaller, 'windows-arm64': latestArmInstaller } }
      } })
    }
    return json(route, { code: 0, data: data[pathname.slice('/api/v1/'.length)] ?? {} })
  })
  const nav = page.locator('.self-nav')
  async function go(path: string) {
    if (page.viewportSize()!.width < 1024) await page.getByRole('button', { name: '切换菜单' }).click()
    await nav.locator('a[href="' + path + '"]').click()
    await expect(page).toHaveURL(new RegExp(path + '$'))
    await expect(nav.locator('.sidebar-link-active')).toHaveCount(1)
    await expect(nav.locator('.sidebar-link-active')).toHaveAttribute('href', path)
  }
  await page.goto('/security-records')
  await expect(page.locator('.sidebar-brand')).toHaveText('Example')
  const logo = page.locator('.sidebar-brand img')
  await expect(logo).toHaveAttribute('src', '/logo.svg')
  await expect(logo).toHaveCSS('border-radius', '8px')
  await expect(logo).toHaveCSS('object-fit', 'contain')
  const avatar = page.getByRole('button', { name: '用户菜单' }).locator('div:has(img)')
  await expect(avatar).toHaveCSS('overflow', 'hidden')
  await expect(avatar).toHaveCSS('border-radius', /^(?:9999px|50%)$/)
  await expect(avatar.locator('img')).toHaveCSS('object-fit', 'cover')
  await expect(nav.locator('section h2')).toHaveText(['API 服务', '充值与订单', '接入与检测', '个人中心'])
  await expect(nav.locator('[data-group=billing] a')).toHaveText(['在线充值', '兑换码', '我的订单'])
  await expect(nav.locator('[data-group=access] a')).toHaveText(['接入教程', '渠道状态', '鹈鹕测试'])
  await page.locator('main summary').click()
  await expect(page.locator('main')).toContainText('脱敏摘要')
  await go('/connect')
  await expect(page.locator('main details')).toHaveCount(1)
  await expect(page.getByText('使用 CC Switch 4.0.64 及以上版本，请先在「应用」中启用 Codex。', { exact: true })).toHaveClass(/text-amber-700/)
  const example = page.getByRole('button', { name: '查看示意图', exact: true })
  const exampleImage = page.locator('main figure img')
  await expect(example).toHaveAttribute('aria-expanded', 'false')
  await expect(exampleImage).toHaveCount(0)
  await example.click()
  await expect.poll(() => exampleImage.evaluate((image) => (image as HTMLImageElement).naturalWidth)).toBeGreaterThan(0)
  await expect(page.locator('main figcaption')).toContainText('打开 Codex 右侧的开关')
  await expect.poll(() => page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true)
  await page.screenshot({ path: info.outputPath('console-cc-enable-codex.png'), animations: 'disabled' })
  await page.getByRole('button', { name: '收起示意图', exact: true }).click()
  await expect(exampleImage).toHaveCount(0)
  const system = page.getByRole('combobox', { name: '选择电脑系统' })
  const link = page.getByTestId('cc-switch-download')
  const backupLink = page.getByRole('link', { name: 'GitHub 备用下载' })
  if (page.viewportSize()!.width < 1024) {
    await expect(system).toHaveValue('')
    await expect(page.getByRole('button', { name: '下载安装包' })).toBeDisabled()
    await expect(backupLink).toHaveCount(0)
  } else {
    await expect(system).not.toHaveValue('')
    await expect(link).toBeVisible()
  }
  // Only GitHub has Windows ARM64. Show its latest asset once.
  await system.selectOption('windows-arm64')
  await expect(link).toHaveAttribute('href', latestArmInstaller)
  await expect(link).toHaveText('从 GitHub 下载')
  await expect(backupLink).toHaveCount(0)
  await system.selectOption('linux-arm64')
  await expect(link).toHaveAttribute('href', github + '/CC-Switch-v4.0.65-Linux-arm64.AppImage')
  await expect(backupLink).toHaveCount(0)
  await system.selectOption('macos')
  await expect(link).toHaveAttribute('href', 'https://dl.ccswitch.io/v4.0.65/CC-Switch-v4.0.65-macOS.dmg')
  await expect(backupLink).toHaveAttribute('href', github + '/CC-Switch-v4.0.65-macOS.dmg')
  await system.selectOption('windows-x64')
  await expect(link).toHaveAttribute('href', installer)
  await expect(backupLink).toHaveAttribute('href', backupInstaller)
  await expect(link).not.toHaveAttribute('target', '_blank')
  expect(downloads).toHaveLength(0)
  await expect(page.locator('main')).not.toContainText('脱敏摘要')
  await page.screenshot({ path: info.outputPath('console-guide.png'), animations: 'disabled' })
  const help = page.getByRole('button', { name: '下载被拦截？' })
  const panel = page.locator('#cc-switch-download-help')
  await expect(help).toHaveAttribute('aria-expanded', 'false')
  await expect(panel).toBeHidden()
  await help.click()
  await expect(help).toHaveAttribute('aria-expanded', 'true')
  await expect(panel).toBeVisible()
  await expect(panel).toContainText('标准保护')
  await expect(panel.locator('p')).toHaveCount(2)
  await expect(panel.locator('p').first()).toHaveClass(/text-amber-700/)
  await expect(panel.locator('p').last()).not.toHaveClass(/text-amber-700/)
  await expect(panel.locator('code')).toHaveText('chrome://settings/security')
  await expect(panel.locator('a')).toHaveCount(0)
  await expect.poll(() => page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true)
  await page.screenshot({ path: info.outputPath('console-download-help.png'), animations: 'disabled' })
  await panel.getByRole('button', { name: '复制地址' }).click()
  await expect.poll(() => page.evaluate(() => navigator.clipboard.readText())).toBe('chrome://settings/security')
  await help.click()
  await expect(panel).toBeHidden()
  expect(downloads).toHaveLength(0)
  const [file] = await Promise.all([page.waitForEvent('download', { timeout: 5000 }), link.click()])
  expect(file.suggestedFilename()).toBe('CC-Switch-v4.0.65-Windows.msi')
  expect(await file.failure()).toBeNull()
  expect(downloads).toEqual([installer])
  const [backupFile] = await Promise.all([page.waitForEvent('download', { timeout: 5000 }), backupLink.click()])
  expect(backupFile.suggestedFilename()).toBe(file.suggestedFilename())
  expect(await backupFile.failure()).toBeNull()
  expect(downloads).toEqual([installer, backupInstaller])
  await expect(page).toHaveURL(/\/connect$/)
  expect(context.pages()).toHaveLength(1)
  await page.locator('main').getByRole('button', { name: '返回' }).click()
  await expect(page).toHaveURL(/\/security-records$/)
  mirrorUnavailable = true
  await go('/connect')
  await system.selectOption('windows-x64')
  await expect(link).toHaveAttribute('href', latestInstaller)
  await expect(backupLink).toHaveCount(0)
  const [latestFile] = await Promise.all([page.waitForEvent('download', { timeout: 5000 }), link.click()])
  expect(latestFile.suggestedFilename()).toBe('CC-Switch-v5.2.4-Windows.msi')
  expect(await latestFile.failure()).toBeNull()
  expect(downloads).toEqual([installer, backupInstaller, latestInstaller])
  await go('/security-records')
  downloadMode = 'custom'
  await go('/connect')
  await expect(link).toHaveAttribute('href', customInstaller)
  await expect(link).toHaveText('下载安装包')
  await expect(system).toHaveCount(0)
  await expect(backupLink).toHaveCount(0)
  await page.screenshot({ path: info.outputPath('console-download-custom.png'), animations: 'disabled' })
  const [customFile] = await Promise.all([page.waitForEvent('download', { timeout: 5000 }), link.click()])
  expect(await customFile.failure()).toBeNull()
  expect(downloads).toEqual([installer, backupInstaller, latestInstaller, customInstaller])

  await go('/security-records')
  downloadMode = 'hidden'
  const [disabledResponse] = await Promise.all([
    page.waitForResponse(response => new URL(response.url()).pathname.endsWith('/user/cc-switch/installers')),
    go('/connect')
  ])
  expect((await disabledResponse.json()).data.disabled).toBe(true)
  await expect(page.locator('main')).toContainText('导入到 CCS')
  await expect(page.locator('main [download]')).toHaveCount(0)
  await expect(help).toHaveCount(0)
  await expect(system).toHaveCount(0)
  await page.screenshot({ path: info.outputPath('console-download-hidden.png'), animations: 'disabled' })
  downloadMode = 'auto'
  await page.locator('main a[href="/keys"]').click()
  await expect(page).toHaveURL(/\/keys$/)
  await expect(page.locator('.console-guide')).toHaveCount(0)
  const bell = page.locator('header').getByRole('button', { name: '公告', exact: true })
  const dialog = page.getByRole('dialog', { name: '公告', exact: true })
  await bell.click()
  await expect(dialog).toContainText('测试公告')
  await expect(page).toHaveURL(/\/keys$/)
  await page.screenshot({ path: info.outputPath('announcement-dialog.png'), animations: 'disabled' })
  await page.keyboard.press('Escape')
  await expect(dialog).toHaveCount(0)
  expect(reads).toBe(0)
  await go('/announcements')
  await page.locator('main summary').click()
  await expect(page.locator('main strong')).toHaveText('演示内容')
  await expect.poll(() => reads).toBe(1)
  await bell.click()
  await expect(dialog).toContainText('测试公告')
  await expect(dialog.getByRole('button', { name: '全部已读' })).toHaveCount(0)
  await page.keyboard.press('Escape')
  await expect(dialog).toHaveCount(0)
  await expect(page).toHaveURL(/\/announcements$/)
  await page.getByRole('button', { name: '外观与主题' }).click()
  await page.locator('[data-accent-choice=blue]').click()
  await page.locator('[data-mode=dark]').click()
  await page.keyboard.press('Escape')
  await expect(page.locator('[data-test=appearance]')).toHaveCount(0)
  await go('/connect')
  await expect(page.locator('html')).toHaveClass(/dark/)
  await expect(page.locator('html')).toHaveAttribute('data-accent', 'blue')
  const mobile = page.viewportSize()!.width < 1024
  if (mobile) await page.getByRole('button', { name: '切换菜单' }).click()
  const quickTheme = page.locator('aside [data-test=sidebar-theme]')
  const collapse = page.locator('aside [data-test=toggle-sidebar]')
  await expect(quickTheme).toHaveAccessibleName('浅色模式')
  await quickTheme.click()
  await expect(quickTheme).toHaveAccessibleName('深色模式')
  await expect(page.locator('html')).not.toHaveClass(/dark/)
  await expect(page.locator('html')).toHaveAttribute('data-accent', 'blue')
  await expect(collapse).toBeInViewport()
  await page.screenshot({ path: info.outputPath('sidebar-controls.png'), animations: 'disabled' })
  await collapse.click()
  if (mobile) {
    await expect(page.locator('aside.sidebar')).not.toBeInViewport()
  } else {
    const sidebar = page.locator('aside.sidebar')
    const summary = sidebar.locator('[data-test=sidebar-usage]')
    const labels = sidebar.locator('.sidebar-brand-title, .self-nav h2, .self-nav .truncate, .sidebar-controls .sidebar-label')
    await expect(collapse).toHaveAccessibleName('展开')
    await expect(sidebar).toHaveCSS('width', '72px')
    await expect(labels).toHaveCount(0)
    await expect(summary).toHaveCount(0)
    await expect(logo).toBeVisible()
    await expect(logo).toHaveCSS('border-radius', '8px')
    await page.screenshot({ path: info.outputPath('sidebar-collapsed.png') })

    // Pause the real width transition at a reproducible intermediate frame.
    // Playwright's normal screenshot mode can otherwise skip it entirely.
    const intermediate = await collapse.evaluate(async button => {
      const panel = button.closest('aside')!
      button.click()
      await Promise.resolve()
      const content = panel.nextElementSibling!
      const resize = panel.getAnimations().find(a => a instanceof CSSTransition && a.transitionProperty === 'width')
      const offset = content.getAnimations().find(a => a instanceof CSSTransition && a.transitionProperty === 'margin-left')
      if (!resize || !offset) throw new Error('Missing sidebar or layout transition')
      for (const animation of [resize, offset]) {
        animation.pause()
        animation.currentTime = Number(animation.effect!.getTiming().duration) * 0.3
      }
      return { width: panel.getBoundingClientRect().width, offset: content.getBoundingClientRect().left }
    })
    expect(intermediate.width).toBeGreaterThan(72)
    expect(intermediate.width).toBeLessThan(256)
    expect(Math.abs(intermediate.width - intermediate.offset)).toBeLessThan(1)
    await expect(labels).toHaveCount(0)
    await expect(summary).toHaveCount(0)
    await expect(collapse).toBeInViewport()
    await page.screenshot({ path: info.outputPath('sidebar-expanding.png'), animations: 'allow' })
    await sidebar.evaluate(panel => {
      for (const el of [panel, panel.nextElementSibling!]) el.getAnimations().forEach(a => a.play())
    })
    await expect(sidebar).toHaveCSS('width', '256px')
    await expect(sidebar.locator('.sidebar-brand-title')).toHaveText('Example')
    await expect(summary).toBeVisible()
    await expect(collapse).toHaveAccessibleName('收起')

    // Reverse direction several times before any one transition can finish.
    const errors = await collapse.evaluate(async button => {
      const panel = button.closest('aside')!
      const squeezed: number[] = []
      for (let i = 0; i < 6; i++) {
        button.click()
        for (let frame = 0; frame < 3; frame++) {
          await new Promise<void>(resolve => requestAnimationFrame(() => resolve()))
          const width = panel.getBoundingClientRect().width
          if (width < 255 && panel.querySelector('[data-test=sidebar-usage], .self-nav h2')) squeezed.push(width)
        }
      }
      return squeezed
    })
    expect(errors).toEqual([])
    await expect(sidebar).toHaveCSS('width', '256px')
    await expect(summary).toBeVisible()
    await expect(sidebar.locator('.self-nav h2')).toHaveCount(4)
    await page.screenshot({ path: info.outputPath('sidebar-expanded.png'), animations: 'disabled' })

    await page.emulateMedia({ reducedMotion: 'reduce' })
    await collapse.click()
    await expect(sidebar).toHaveCSS('width', '72px')
    await page.setViewportSize({ width: 390, height: 844 })
    await page.getByRole('button', { name: '切换菜单' }).click()
    await expect(sidebar).toHaveCSS('width', '256px')
    await expect(summary).toBeInViewport()
    await page.setViewportSize({ width: 1440, height: 900 })
    await expect(sidebar).toHaveCSS('width', '72px')
    await expect(labels).toHaveCount(0)
    await collapse.click()
    await expect(summary).toBeVisible()
    await expect(sidebar).toHaveCSS('width', '256px')
  }
  await page.getByRole('button', { name: '外观与主题' }).click()
  await expect(page.locator('[data-mode=light]')).toHaveAttribute('aria-pressed', 'true')
  await expect(page.locator('[data-accent-choice=blue]')).toHaveAttribute('aria-pressed', 'true')
  await page.keyboard.press('Escape')
  expect(context.pages()).toHaveLength(1)
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
})

test('dashboard prices and redemption keep tiered rows and long histories compact', async ({ page }, info) => {
  const settings = {
    ...publicSettings, backend_mode_enabled: false, model_plaza_enabled: true, payment_enabled: true,
    custom_menu_items: [
      { id: 'link', label: '链动', url: 'https://wzyp.cn/shop/test', visibility: 'user', sort_order: 1 },
      { id: 'cloud', label: '云猫', url: 'https://catfk.com/shop/test', visibility: 'user', sort_order: 2 }
    ]
  }
  const user = { id: 71, username: 'preview', email: 'preview@example.test', role: 'user', balance: 120, concurrency: 20, status: 'active' }
  await page.addInitScript(({ settings, user }) => {
    localStorage.setItem('auth_token', 'browser-test-token')
    localStorage.setItem('auth_user', JSON.stringify(user))
    localStorage.setItem('user_guide_71_user_v4_interactive', 'true')
    localStorage.setItem('sub2api_locale', 'zh')
    localStorage.setItem('theme', 'light')
    Object.defineProperty(window, '__APP_CONFIG__', { value: settings, writable: true, configurable: true })
  }, { settings, user })
  const tier = { min_tokens: 0, max_tokens: 272000, input_price: 15e-6, output_price: 75e-6, cache_write_price: 18.75e-6, cache_write_1h_price: 37.5e-6, cache_read_price: 1.5e-6 }
  const prices = { ...tier, intervals: [tier, { ...tier, min_tokens: 272000, max_tokens: null, input_price: 30e-6, output_price: 112.5e-6, cache_read_price: 3e-6 }] }
  const gptModels = ['gpt-6-astra', 'gpt-6.2-astra', 'gpt-6.3-astra']
  const groups = [
    { name: 'GPT-Pro', models: gptModels },
    { name: 'GPT-Pro Fast', models: gptModels },
    { name: 'Gemini 全系列', models: ['gemini-3-pro'] },
    { name: '生图专用', models: ['gpt-image-2'] },
    { name: 'Claude Kiro', models: ['claude-fable-5'] }
  ].map(({ name, models }, i) => ({
    id: i + 1, name, description: '示例分组', platform: 'openai', rate_multiplier: 0.25,
    models: models.map(name => ({ name, platform: 'openai', pricing: { ...prices, billing_mode: 'token' }, official_pricing: prices }))
  }))
  const items = Array.from({ length: 20 }, (_, id) => ({
    id: id + 1, type: 'balance', value: 10, code: 'SAMPLE-0' + id, used_at: '2026-12-20T03:00:00Z'
  }))
  let dailyRequests = 0
  let redemptionPosts = 0
  await page.route('**/*', route => {
    const { hostname, pathname } = new URL(route.request().url())
    if (hostname === 'wzyp.cn' || hostname === 'catfk.com') {
      return route.fulfill({ contentType: 'text/html; charset=utf-8', body: '<h3>AIFXO · 测试商店</h3><p>商品列表</p>' })
    }
    if (hostname !== '127.0.0.1' && hostname !== 'localhost') return route.abort()
    if (pathname.endsWith('/setup/status')) return json(route, { code: 0, data: { needs_setup: false } })
    if (!pathname.startsWith('/api/v1/')) return route.continue()
    if (pathname === '/api/v1/usage/stats' && new URL(route.request().url()).searchParams.get('period') === 'today') {
      dailyRequests++
      return json(route, { code: 0, data: { total_cost: 20, total_actual_cost: 3.456 } })
    }
    if (pathname.startsWith('/api/v1/redeem') && route.request().method() === 'POST') redemptionPosts++
    const english = route.request().headers()['accept-language'] === 'en'
    const data: Record<string, unknown> = {
      'auth/me': { ...user, run_mode: 'standard' }, 'settings/public': settings,
      'model-plaza': { description: '', groups: english
        ? groups.map(group => group.id === 3 ? { ...group, name: 'Gemini family' } : group)
        : groups },
      'redeem/history': { items, total: 64 },
      'announcements': [], 'personal-menu': [], 'subscriptions/active': []
    }
    return json(route, { code: 0, data: data[pathname.slice('/api/v1/'.length)] ?? {} })
  })
  const desktop = page.viewportSize()!.width >= 1280
  await page.goto('/model-plaza?embedded=1')
  const chatgpt = page.getByRole('button', { name: 'ChatGPT', exact: true })
  await expect(chatgpt).toHaveAttribute('aria-pressed', 'true')
  await expect(page.getByRole('group').filter({ has: chatgpt }).getByRole('button')).toHaveText(['ChatGPT', 'Claude', 'Gemini', '生图'])
  await expect(page.locator('.price-group')).toHaveCount(2)
  const row = page.locator('.yuan-table tbody tr').first()
  await expect(row.locator('td')).toHaveCount(5)
  await expect(row.locator('strong').first()).toHaveText('¥3.75')
  if (desktop) await expect.poll(() => row.evaluate(el => el.clientHeight)).toBeLessThan(100)
  await page.screenshot({ path: info.outputPath('prices-chatgpt.png'), animations: 'disabled' })
  await page.getByRole('button', { name: '>272K', exact: true }).click()
  await expect(row.locator('strong').first()).toHaveText('¥7.5')
  await page.getByRole('button', { name: 'Gemini', exact: true }).click()
  await expect(page.locator('.price-group')).toHaveText(/Gemini 全系列/)
  const summary = page.locator('[data-test="sidebar-usage"]')
  const mobile = page.viewportSize()!.width < 1024
  if (mobile) {
    await expect(summary).toHaveCount(0)
    await page.getByRole('button', { name: '切换菜单' }).click()
  }
  await expect(summary.locator('dd')).toHaveText(['$120.00', '$3.46'])
  await expect(summary.getByRole('link', { name: '充值' })).toHaveAttribute('href', '/purchase')
  await expect(summary.getByRole('link', { name: '用量' })).toHaveAttribute('href', '/usage')
  await page.screenshot({ path: info.outputPath('sidebar-usage.png'), animations: 'disabled' })
  if (mobile) {
    await page.locator('.fixed.inset-0.z-30').click({ position: { x: 310, y: 170 } })
  } else {
    await page.getByRole('button', { name: '收起', exact: true }).click()
    await expect(summary).toHaveCount(0)
    await page.getByRole('button', { name: '展开', exact: true }).click()
    await expect(summary.locator('dd')).toHaveText(['$120.00', '$3.46'])
  }
  await changeLanguage(page, 'en')
  await expect(page.locator('.price-group')).toContainText('Gemini family')
  if (!mobile) await expect(summary).toContainText('Used today')
  await changeLanguage(page, 'zh')
  await expect(page.locator('.price-group')).toContainText('Gemini 全系列')
  expect(dailyRequests).toBe(1)

  await page.goto('/redeem')
  const area = page.locator('.redeem-with-shop')
  await expect(area.locator('.activity-scroll')).toContainText('SAMPLE-0')
  const about = area.locator('summary')
  const positionOK = () => area.evaluate(root => {
    const rect = (selector: string) => root.querySelector(selector)!.getBoundingClientRect()
    const shop = rect('.redeem-shop')
    const activity = rect('.activity-scroll').top
    const help = rect('details')
    const box = root.querySelector('.activity-scroll')!
    const history = box.parentElement!.getBoundingClientRect()
    if (window.innerWidth < 1280) return shop.y >= help.bottom && history.y >= shop.bottom
    return history.right <= shop.x && Math.abs(history.bottom - shop.bottom) < 2 &&
      history.y >= help.bottom && history.y - help.bottom <= 20 && activity < shop.bottom &&
      box.scrollHeight > box.clientHeight && rect('iframe').height > 450
  })
  await expect.poll(positionOK).toBe(true)
  await page.screenshot({ path: info.outputPath('redeem-layout.png'), animations: 'disabled' })
  await about.click()
  await expect(area.locator('details')).toHaveAttribute('open', '')
  await area.locator('#code').fill('UNSENT-CODE')
  await changeLanguage(page, 'en')
  await expect(area.locator('#code')).toHaveValue('UNSENT-CODE')
  await expect(area.locator('details')).toHaveAttribute('open', '')
  await changeLanguage(page, 'zh')
  expect(redemptionPosts).toBe(0)
  await expect.poll(positionOK).toBe(true)
  await expect.poll(() => page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true)
})
