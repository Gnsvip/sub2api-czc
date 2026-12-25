// Serve the production dist and fixture APIs locally. No live account or model calls.
import { chromium } from '@playwright/test'
import { createServer } from 'node:http'
import { readFileSync, writeFileSync, existsSync, mkdirSync, readdirSync } from 'node:fs'
import { extname, join } from 'node:path'
import { brotliCompressSync, constants } from 'node:zlib'
import { once } from 'node:events'

const root = '../backend/internal/web/dist'
const reference = process.env.PROFILE_REVISION === 'reference'
const out = 'load-profile'
mkdirSync(out, { recursive: true })
const config = { site_name: 'Sub2API', registration_enabled: true, backend_mode_enabled: false,
  version: 'test', custom_menu_items: [], channel_monitor_enabled: false, subscription_enabled: false }
const user = { id: 1, role: 'admin', email: 'admin@example.test', username: 'admin',
  concurrency: 5, balance: 1, status: 'active', run_mode: 'standard', allowed_groups: null }
const mock = (path) => {
  if (path.endsWith('/auth/me')) return user
  if (path.endsWith('/settings/public')) return config
  if (path.endsWith('/setup/status')) return { needs_setup: false }
  if (path.includes('compliance')) return { required: false }
  if (path.endsWith('/dashboard/snapshot-v2')) return { stats: { total_api_keys: 1234, active_api_keys: 2,
    total_accounts: 3, today_requests: 44, average_duration_ms: 300 }, models: [], trend: [] }
  if (path.endsWith('/users-trend')) return { trend: [] }
  if (path.endsWith('/users-ranking')) return { ranking: [] }
  if (/\/(admin\/(users|accounts)|usage|keys)$/.test(path)) return { items: [], total: 0, page: 1, page_size: 20, pages: 1 }
  if (path.endsWith('/usage/stats') || path.endsWith('/usage/dashboard/stats')) return {
    total_api_keys: 1234, total_requests: 20, today_requests: 1, total_tokens: 400, today_tokens: 10,
    total_cost: 1, today_cost: 1, total_actual_cost: 1, today_actual_cost: 1, average_duration_ms: 340, rpm: 1, tpm: 1
  }
  if (path.endsWith('/admin/settings')) return config
  return []
}
const policy = readFileSync('../backend/internal/config/config.go', 'utf8')
  .match(/const DefaultCSPPolicy = "([^"]+)"/)[1].replace('__CSP_NONCE__', "'nonce-load-test'")
const index = readFileSync(join(root, 'index.html'), 'utf8').replace('</head>',
  '<script nonce="load-test">window.__APP_CONFIG__=' + JSON.stringify(config) + '</script></head>')
const mime = { '.js': 'text/javascript', '.css': 'text/css', '.svg': 'image/svg+xml',
  '.webmanifest': 'application/manifest+json', '.webp': 'image/webp', '.avif': 'image/avif', '.glb': 'model/gltf-binary' }
const files = new Map()
for (const file of readdirSync(root, { recursive: true })) {
  const type = mime[extname(file)]
  if (!type) continue
  const path = join(root, file)
  const raw = readFileSync(path)
  const br = existsSync(path + '.br') ? readFileSync(path + '.br') : undefined
  // Same Brotli level on both revisions for a normalized, already-compressed origin comparison.
  const normalized = /\.(js|css|svg)$/.test(file)
    ? brotliCompressSync(raw, { params: { [constants.BROTLI_PARAM_QUALITY]: 6 } }) : raw
  files.set('/' + file, { type, raw, br, normalized })
}
let normalized = false
const server = createServer((req, res) => {
  const path = new URL(req.url, 'http://localhost').pathname
  const asset = files.get(path)
  if (asset) {
    const encoded = normalized ? asset.normalized : asset.br
    res.setHeader('Content-Type', asset.type)
    if (encoded && encoded !== asset.raw) res.setHeader('Content-Encoding', 'br')
    if (path.startsWith('/assets/')) res.setHeader('Cache-Control', 'public, max-age=31536000, immutable')
    res.end(encoded || asset.raw)
  } else if (path.startsWith('/api/') || path === '/setup/status') {
    res.setHeader('Content-Type', 'application/json')
    res.setHeader('Cache-Control', 'no-store')
    const data = path.endsWith('/auth/me') && req.headers.authorization?.endsWith('test-user')
      ? { ...user, role: 'user' } : mock(path)
    res.end(JSON.stringify({ code: 0, data, message: 'ok' }))
  } else if (!extname(path)) {
    res.setHeader('Content-Type', 'text/html; charset=utf-8')
    res.setHeader('Cache-Control', 'no-cache')
    res.setHeader('Content-Security-Policy', policy)
    res.end(index)
  } else {
    res.writeHead(404).end()
  }
})
server.listen(0, '127.0.0.1')
await once(server, 'listening')
const origin = 'http://127.0.0.1:' + server.address().port
const browser = await chromium.launch({ args: ['--enable-unsafe-swiftshader'] })
const results = []
const listApi = /^\/api\/v1\/admin\/(users|accounts|usage|user-attributes|groups|proxies)(\/|$)/
const adminViews = ['UsersView', 'AccountsView', 'UsageView']
const userViews = ['KeysView', 'UsageView']
function checkDashboard(paths, admin, errors) {
  for (const view of admin ? adminViews : userViews) {
    if (!paths.some(p => p.includes('/' + view + '-') && p.endsWith('.js'))) errors.push('Missing ' + view)
  }
  if (paths.some(p => listApi.test(p) || /^\/api\/v1\/keys(\/|$)/.test(p))) errors.push('List API before navigation')
  // The user dashboard already displays the five most recent requests.
  if (!admin && paths.filter(p => p === '/api/v1/usage').length !== 1) errors.push('Unexpected usage count')
}
async function visit(admin, latency, compare = false) {
  normalized = compare
  const context = await browser.newContext({ locale: 'zh-CN', viewport: { width: 1440, height: 900 } })
  const page = await context.newPage()
  const cdp = await context.newCDPSession(page)
  await cdp.send('Network.enable')
  await cdp.send('Network.emulateNetworkConditions', { offline: false, latency,
    downloadThroughput: latency ? 1250000 : -1, uploadThroughput: latency ? 625000 : -1 })
  await page.addInitScript(({ admin, user }) => {
    localStorage.setItem('sub2api_locale', 'zh')
    if (admin) {
      localStorage.setItem('auth_token', 'browser-test-token')
      localStorage.setItem('auth_user', JSON.stringify(user))
      localStorage.setItem('admin_guide_1_admin_v4_interactive', 'true')
    }
    performance.setResourceTimingBufferSize(2000)
    new PerformanceObserver(list => {
      for (const entry of list.getEntries()) {
        window.lastPaint = Math.round(entry.startTime)
        window.largest = entry.element?.tagName
      }
    }).observe({ type: 'largest-contentful-paint', buffered: true })
    const tick = () => {
      const el = document.querySelector(admin ? '.card .text-xl' : '.landing h1')
      if (el?.getBoundingClientRect().height && (admin ? el.textContent.includes('1234') : !el.textContent.includes('home.stage'))) {
        window.readyAt = Math.round(performance.now())
      } else requestAnimationFrame(tick)
    }
    requestAnimationFrame(tick)
  }, { admin, user })
  const errors = []
  page.on('pageerror', error => errors.push(error.message))
  page.on('console', msg => { if (msg.type() === 'error') errors.push(msg.text()) })
  page.on('response', response => { if (response.status() >= 400) errors.push(response.url()) })
  const path = admin ? '/admin/dashboard' : '/home'
  for (const warm of latency === 250 && !compare ? [false, true] : [false]) {
    const id = [admin ? 'admin' : 'home', latency, compare ? 'br' : warm ? 'warm' : 'cold'].join('-')
    await page.goto(origin + path)
    await page.waitForFunction(() => window.readyAt, null, { timeout: 20000 }).catch(() => errors.push('No content'))
    await page.waitForTimeout(latency ? 6500 : 2800)
    const result = await page.evaluate(() => {
      const nav = performance.getEntriesByType('navigation')[0]
      return {
        fcp: Math.round(performance.getEntriesByName('first-contentful-paint')[0]?.startTime || 0),
        lcp: window.lastPaint, largest: window.largest, ready: window.readyAt, load: Math.round(nav.loadEventEnd),
        waterfall: [nav, ...performance.getEntriesByType('resource')].map(r => ({
          path: new URL(r.name).pathname, start: Math.round(r.startTime), end: Math.round(r.responseEnd),
          body: r.transferSize ? r.encodedBodySize : 0, raw: r.decodedBodySize, transfer: r.transferSize
        }))
      }
    })
    const sum = pattern => result.waterfall.filter(r => pattern.test(r.path)).reduce((n, r) => n + r.body, 0)
    const forbidden = admin ? /\.glb|home-three|vendor-(airwallex|stripe|markdown|xlsx)/ :
      /\.glb|characterScene|home-three|vendor-(airwallex|stripe|chart|markdown)|console-admin|lang-\w+-(user|staff|admin|auth)/
    for (const resource of result.waterfall) {
      if (!reference && forbidden.test(resource.path)) errors.push('Unexpected ' + resource.path)
      if (!reference && admin && /\/(AccountsView|UsersView|UsageView)-|lang-\w+-admin/.test(resource.path)
        && resource.start < result.ready) errors.push('Preload before dashboard cards: ' + resource.path)
    }
    if (!reference && admin && !warm) checkDashboard(result.waterfall.map(r => r.path), true, errors)
    const row = { id, ...result, requests: result.waterfall.filter(r => r.transfer).length,
      bytes: sum(/./), js: sum(/\.js$/), css: sum(/\.css$/), glb: sum(/\.glb$/), errors: errors.splice(0) }
    results.push(row)
    console.log({ ...row, waterfall: undefined })
    writeFileSync(out + '/metrics.json', JSON.stringify(results, null, 2))
    if (!warm && latency === 250) await page.screenshot({ path: out + '/' + id + '.png' })
  }
  await context.close()
}

async function navigationChecks(file) {
  const checks = []
  const userChecks = []
  for (const mode of ['guest', 'user', 'admin', 'admin-hover']) {
    const hover = mode === 'admin-hover'
    const role = hover ? 'admin' : mode
    const page = await browser.newPage({ locale: 'zh-CN', viewport: { width: 1440, height: 900 } })
    const errors = []
    const requests = []
    page.on('pageerror', error => errors.push(error.message))
    page.on('console', msg => { if (msg.type() === 'error') errors.push(msg.text()) })
    page.on('request', req => requests.push(new URL(req.url()).pathname))
    await page.addInitScript(({ role, user }) => {
      localStorage.setItem('sub2api_locale', 'zh')
      if (role !== 'guest') {
        localStorage.setItem('auth_token', 'test-' + role)
        localStorage.setItem('auth_user', JSON.stringify({ ...user, role }))
        localStorage.setItem(role + '_guide_1_' + role + '_v4_interactive', 'true')
      }
    }, { role, user })
    const cdp = await page.context().newCDPSession(page)
    await cdp.send('Network.enable')
    await cdp.send('Network.emulateNetworkConditions', { offline: false, latency: 250,
      downloadThroughput: 1250000, uploadThroughput: 625000 })
    const routes = role === 'admin'
      ? [['/admin/dashboard', 'main .card .text-xl'], ['/admin/users', '[data-test="filter-settings"]'],
          ['/admin/accounts', 'main input'], ['/admin/usage', '[data-testid="usage-detail-tab"]'], ['/admin/dashboard', 'main .card .text-xl']]
      : role === 'guest' ? [['/login', 'input[type="password"]'], ['/register', 'input[type="password"]']]
        : [['/dashboard', 'main .card .text-xl'], ['/keys', 'main input'], ['/usage', '[data-testid="usage-column-settings"]']]
    // After returning to the dashboard, repeat the same direct clicks with loaded chunks.
    if (mode === 'admin') routes.push(...routes.slice(1))
    for (const [path, selector] of routes) {
      const rows = role === 'user' && path !== '/dashboard' ? userChecks : checks
      let start = Date.now()
      const from = requests.length
      try {
        if (!from || role === 'guest') await page.goto(origin + path)
        else {
          const link = page.locator('a[href="' + path + '"]').first()
          if (hover) {
            await link.hover({ timeout: 5000 })
            await page.waitForTimeout(350)
            const duringHover = requests.slice(from)
            if (!reference && duringHover.some(p => listApi.test(p))) {
              errors.push('Navigation API ran before click on ' + path)
            }
            if (!reference && path === '/admin/users' && !requests.some(p => p.includes('/UsersView-'))) {
              errors.push('Missing user management module before click')
            }
            start = Date.now()
          }
          await link.click({ timeout: 5000 })
        }
        await page.waitForURL(origin + path, { timeout: 10000 })
        await page.locator(selector).first().waitFor({ timeout: 10000 })
        const ready = Date.now() - start
        await page.waitForTimeout(1100)
        const keys = await page.evaluate(() => document.body.innerText.match(/\b(?:nav|admin|auth|usage|dashboard|common|profile|keys|payment)\.[a-zA-Z.]+/g))
        if (keys) errors.push(...keys)
        if (!reference && role !== 'admin' && requests.some(url => /lang-\w+-(staff|admin)|console-admin-api/.test(url))) errors.push('Admin resources')
        if (!reference && role === 'user' && requests.filter(url => url.endsWith('/auth/me')).length !== 1) errors.push('Duplicate profile request')
        if (!reference && !from && role !== 'guest') checkDashboard(requests, role === 'admin', errors)
        rows.push({ path, ready, hover, requests: requests.slice(from), errors: errors.splice(0) })
      } catch (error) {
        rows.push({ path, hover, requests: requests.slice(from), errors: [...errors, error.message] })
        break
      }
    }
    await page.close()
  }
  checks.push(...userChecks)
  writeFileSync(out + '/' + file, JSON.stringify(checks, null, 2))
  if (checks.some(x => x.errors.length)) process.exitCode = 1
}
try {
  for (const latency of [250, 0]) for (const admin of [false, true]) await visit(admin, latency)
  for (const latency of [200, 300]) await visit(false, latency)
  for (const admin of [false, true]) await visit(admin, 250, true)
  if (results.some(x => !x.ready || !x.fcp || !x.lcp || x.errors.length)) process.exitCode = 1
  normalized = false
  // Use independent contexts for every pass. Preserve the first trace and
  // both repeats so a single fast or slow Playwright click cannot hide jitter.
  for (const file of ['navigation.json', 'navigation-2.json', 'navigation-3.json']) {
    await navigationChecks(file)
  }
} finally {
  await browser.close()
  server.close()
}
