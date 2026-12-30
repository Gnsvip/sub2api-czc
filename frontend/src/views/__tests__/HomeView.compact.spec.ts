import { beforeEach, describe, expect, it, vi } from 'vitest'
import { mount, RouterLinkStub } from '@vue/test-utils'

import HomeView from '../HomeView.vue'
import CharacterStage from '@/components/home/CharacterStage.vue'
import { CharacterCombo, CharacterMotion, fullTurn } from '@/components/home/characterMotion'
import { dialogue, scripts } from '@/components/home/characterLines'

const { appStore, authStore } = vi.hoisted(() => ({
  appStore: {
    cachedPublicSettings: {} as Record<string, unknown>,
    siteName: 'Fallback site',
    siteLogo: '',
    docUrl: '',
    get whiteLabelEnabled() { return this.cachedPublicSettings.white_label_enabled === true },
    get whiteLabelCustomGuide() { return this.cachedPublicSettings.white_label_custom_guide === true },
    get contactInfo() { return String(this.cachedPublicSettings.contact_info ?? '') },
    publicSettingsLoaded: true,
    backendModeEnabled: false,
    fetchPublicSettings: vi.fn(),
  },
  authStore: {
    isAuthenticated: false,
    isAdmin: false,
    user: null as { email?: string } | null,
    checkAuth: vi.fn(),
  },
}))

vi.mock('@/stores', () => ({
  useAppStore: () => appStore,
  useAuthStore: () => authStore,
}))

vi.mock('@/stores/app', () => ({
  useAppStore: () => appStore,
}))

vi.mock('vue-i18n', async (importOriginal) => {
  const actual = await importOriginal<typeof import('vue-i18n')>()
  return {
    ...actual,
    useI18n: () => ({ t: (key: string) => key, locale: 'zh' }),
  }
})

function mountHome(settings: Record<string, unknown> = {}) {
  appStore.cachedPublicSettings = {
    site_name: 'Test site',
    site_subtitle: 'Test subtitle',
    ...settings,
  }

  return mount(HomeView, {
    global: {
      stubs: {
        RouterLink: RouterLinkStub,
        LocaleSwitcher: { template: '<div data-testid="locale-switcher" />' },
        Icon: { template: '<span data-testid="icon" />' },
      },
    },
  })
}

function compactDestination(wrapper: ReturnType<typeof mountHome>) {
  return wrapper.get('[data-testid="compact-home"]').findComponent(RouterLinkStub).props('to')
}

function modelPlazaDestination(wrapper: ReturnType<typeof mountHome>) {
  return wrapper
    .findAllComponents(RouterLinkStub)
    .find((link) => link.props('to') === '/model-plaza')
    ?.props('to')
}

describe('Home character interactions', () => {
  it('keeps slow hearts separate from spin boosts and resets at 1.5 seconds', () => {
    const combo = new CharacterCombo()
    expect(combo.tap(0)).toMatchObject({ count: 1, fast: false, speak: true })
    expect(combo.tap(1499)).toMatchObject({ count: 2, fast: false })
    expect(combo.tap(2999)).toMatchObject({ count: 1, fast: false })
    expect(combo.tap(3449)).toMatchObject({ count: 2, fast: true })
    expect(combo.tap(3500)).toMatchObject({ count: 3, triple: true, speak: true })
    combo.tap(3600)
    combo.tap(3700)
    expect(combo.tap(3800)).toMatchObject({ count: 6, dizzy: true, speak: true })
    combo.reset()
    expect(combo.tap(3801)).toMatchObject({ count: 1, fast: false })
  })

  it('caps rapid boosts, allows either drag direction and settles facing front', () => {
    const spin = new CharacterMotion()
    spin.boost()
    const initial = spin.speed
    spin.advance(0.1)
    spin.boost()
    expect(spin.speed).toBeGreaterThan(initial)
    for (let i = 0; i < 100; i++) spin.boost()
    expect(spin.speed).toBeCloseTo(fullTurn * 2.5)
    for (let i = 0; i < 180; i++) spin.advance(1 / 30)
    expect(spin.mode).toBe('idle')
    spin.hold(0)
    for (let i = 0; i < 60; i++) spin.advance(1 / 30)
    expect(spin.angle).toBeCloseTo(fullTurn * 0.3)
    spin.drag(0.5, 2100)
    expect(spin.speed).toBeGreaterThan(0)
    spin.drag(-0.8, 2150)
    expect(spin.speed).toBeLessThan(0)
    spin.release(2160)
    expect(spin.advance(1 / 30)).toBeLessThan(fullTurn * 0.3 - 0.3)
    for (let i = 0; i < 180; i++) spin.advance(1 / 30)
    expect(spin).toMatchObject({ mode: 'idle', angle: 0, speed: 0 })
  })

  it('pairs localized lines and shuffles without immediate repeats', () => {
    for (const script of Object.values(scripts)) {
      const lines = [script.hello, ...script.taps, ...script.triples, script.dizzy, script.twenty, script.hundred]
      for (const lang of [0, 1]) {
        expect(new Set(lines.map(line => line[lang].trim()).filter(Boolean)).size).toBe(21)
      }
      const deck = dialogue(script)
      for (const draw of [deck.tap, deck.triple]) {
        let previous = draw()
        for (let i = 0; i < 36; i++) {
          const next = draw()
          expect(next).not.toBe(previous)
          previous = next
        }
      }
    }
  })

  it('shows keyboard feedback and milestones, then clears the streak', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'performance'] })
    const wrapper = mount(CharacterStage)
    try {
      const button = wrapper.get('.figure')
      for (let i = 1; i <= 100; i++) {
        await button.trigger('click')
        if (i === 20) {
          expect(wrapper.get('.speech').text()).toBe(scripts.deepseek.twenty[0])
          expect(wrapper.find('.love .extra').exists()).toBe(true)
        }
        if (i === 50) expect(wrapper.get('.love').classes()).toContain('gold')
      }
      expect(wrapper.get('.love').text()).toContain('+100')
      expect(wrapper.findAll('.love i')).toHaveLength(12)
      expect(wrapper.get('.speech').text()).toBe(scripts.deepseek.hundred[0])
      await vi.advanceTimersByTimeAsync(1500)
      expect(wrapper.find('.love').exists()).toBe(false)
      await button.trigger('click')
      expect(wrapper.get('.love').text()).toContain('+1')
    } finally {
      wrapper.unmount()
      vi.useRealTimers()
    }
  })
})

describe('HomeView compact mode', () => {
  beforeEach(() => {
    authStore.isAuthenticated = false
    authStore.isAdmin = false
    authStore.user = null
    authStore.checkAuth.mockClear()
    appStore.publicSettingsLoaded = true
    appStore.backendModeEnabled = false
    appStore.fetchPublicSettings.mockClear()
    localStorage.clear()
    vi.spyOn(window, 'matchMedia').mockReturnValue({ matches: false } as MediaQueryList)
  })

  it('renders custom HTML ahead of compact mode', () => {
    const wrapper = mountHome({
      compact_home_enabled: true,
      home_content: '<section id="custom-home">Custom home</section>',
    })

    expect(wrapper.get('#custom-home').text()).toBe('Custom home')
    expect(wrapper.find('[data-testid="compact-home"]').exists()).toBe(false)
  })

  it('renders custom URL content ahead of compact mode', () => {
    const wrapper = mountHome({
      compact_home_enabled: true,
      home_content: ' https://example.com/home ',
    })

    expect(wrapper.get('iframe').attributes('src')).toBe('https://example.com/home')
    expect(wrapper.find('[data-testid="compact-home"]').exists()).toBe(false)
  })

  it('treats whitespace-only custom content as empty and selects compact mode', () => {
    const wrapper = mountHome({ compact_home_enabled: true, home_content: ' \n\t ' })

    expect(wrapper.get('[data-testid="compact-home"]').text()).toContain('Test site')
  })

  it.each([undefined, false])('selects the default home when compact mode is %s', (enabled) => {
    const settings = enabled === undefined ? {} : { compact_home_enabled: enabled }
    const wrapper = mountHome(settings)

    expect(wrapper.find('[data-testid="compact-home"]').exists()).toBe(false)
    expect(wrapper.find('.terminal-container').exists()).toBe(true)
  })

  it.each([false, true])('links directly to the support chapter even with separate docs (compact: %s)', (compact) => {
    const wrapper = mountHome({ compact_home_enabled: compact, contact_info: '', doc_url: 'https://docs.example.com/setup' })
    const header = wrapper.get('header')
    expect(header.find('a[href="https://docs.example.com/setup"]').exists()).toBe(true)
    expect(header.findAll('a[href="/guide#support"]')).toHaveLength(1)
    expect(header.find('button[aria-haspopup="dialog"]').exists()).toBe(false)
    wrapper.unmount()
  })

  it.each([false, true])('does not advertise a bundled guide or contact while white-labelled (compact: %s)', (compact) => {
    const wrapper = mountHome({ compact_home_enabled: compact, white_label_enabled: true })
    expect(wrapper.find('a[href*="/guide"], a[href="#contact"], #contact').exists()).toBe(false)
    expect(wrapper.find('a[href=""]').exists()).toBe(false)
    expect(wrapper.text()).not.toContain('home.stage.creditRate')
    expect(wrapper.text()).not.toContain('home.stage.noExpiry')
    expect(wrapper.text()).not.toContain('home.stage.pricingAnswer')
    wrapper.unmount()
  })

  it.each([false, true])('offers the local contact and configured guide in white-label mode (compact: %s)', (compact) => {
    const wrapper = mountHome({
      compact_home_enabled: compact,
      white_label_enabled: true,
      white_label_custom_guide: true,
      contact_info: 'help@example.test <b>Support</b>',
      doc_url: 'https://docs.example.test/help',
      api_base_url: 'https://api.example.test/v1',
    })
    const header = wrapper.get('header')
    expect(header.find('a[href="#contact"]').exists()).toBe(true)
    expect(header.find('a[href="https://docs.example.test/help"]').exists()).toBe(true)
    expect(wrapper.get('#contact').text()).toContain('help@example.test <b>Support</b>')
    expect(wrapper.find('#contact b').exists()).toBe(false)
    expect(wrapper.find('a[href*="/guide"]').exists()).toBe(false)
    if (!compact) expect(wrapper.get('.terminal-container pre').text()).toContain('https://api.example.test')
    wrapper.unmount()
  })

  it('links to published site chapters only after public settings are ready', () => {
    const settings = { white_label_enabled: true, white_label_custom_guide: true }
    appStore.publicSettingsLoaded = false
    const loading = mountHome(settings)
    expect(loading.find('a[href*="/guide"]').exists()).toBe(false)
    loading.unmount()
    appStore.publicSettingsLoaded = true
    const ready = mountHome(settings)
    expect(ready.find('header a[href="/guide"]').exists()).toBe(true)
    expect(ready.find('a[href="/guide#support"]').exists()).toBe(false)
    ready.unmount()
  })

  it('links unauthenticated visitors to login', () => {
    expect(compactDestination(mountHome({ compact_home_enabled: true }))).toBe('/login')
  })

  it.each([false, true])('offers direct registration and keeps login (compact: %s)', (compact) => {
    const wrapper = mountHome({ compact_home_enabled: compact, registration_enabled: true })
    const header = wrapper.get('header').findAllComponents(RouterLinkStub)
    expect(header.map(link => link.props('to'))).toEqual(compact ? ['/login'] : ['/login', '/register'])
    expect(header[0].text()).toBe('home.login')
    if (!compact) expect(header[1].text()).toBe('auth.signUp')
    const primary = wrapper.get('main').getComponent(RouterLinkStub)
    expect(primary.props('to')).toBe('/register')
    expect(primary.text()).toContain('home.registerNow')
    expect(appStore.fetchPublicSettings).not.toHaveBeenCalled()
  })

  it.each([
    { enabled: false, loaded: true, backend: false },
    { enabled: true, loaded: false, backend: false },
    { enabled: true, loaded: true, backend: true },
  ])('hides registration unless explicitly available: %o', ({ enabled, loaded, backend }) => {
    appStore.publicSettingsLoaded = loaded
    appStore.backendModeEnabled = backend
    const wrapper = mountHome({ registration_enabled: enabled })
    expect(wrapper.findAllComponents(RouterLinkStub).map(link => link.props('to'))).toEqual(['/login', '/login'])
    expect(wrapper.get('main').getComponent(RouterLinkStub).text()).toContain('home.login')
  })

  it.each([false, true])('keeps both dashboard links after sign-in (admin: %s)', (admin) => {
    authStore.isAuthenticated = true
    authStore.isAdmin = admin
    const wrapper = mountHome({ registration_enabled: true })
    const path = admin ? '/admin/dashboard' : '/dashboard'
    expect(wrapper.findAllComponents(RouterLinkStub).map(link => link.props('to'))).toEqual([path, path])
    expect(wrapper.get('main').getComponent(RouterLinkStub).text()).toContain('home.goToDashboard')
  })

  it('links authenticated users to their dashboard', () => {
    authStore.isAuthenticated = true

    expect(compactDestination(mountHome({ compact_home_enabled: true }))).toBe('/dashboard')
  })

  it('links administrators to the admin dashboard', () => {
    authStore.isAuthenticated = true
    authStore.isAdmin = true

    const wrapper = mountHome({ compact_home_enabled: true })
    expect(compactDestination(wrapper)).toBe('/admin/dashboard')
    // The application restores the session before initial navigation.
    expect(authStore.checkAuth).not.toHaveBeenCalled()
    expect(appStore.fetchPublicSettings).not.toHaveBeenCalled()
  })

  it('keeps the compact homepage free of pricing links even with public pricing', () => {
    const wrapper = mountHome({
      compact_home_enabled: true,
      model_plaza_enabled: true,
      model_plaza_require_auth: false,
    })

    expect(modelPlazaDestination(wrapper)).toBeUndefined()
  })

  it('hides the model plaza link from anonymous visitors when sign-in is required', () => {
    const wrapper = mountHome({
      compact_home_enabled: true,
      model_plaza_enabled: true,
      model_plaza_require_auth: true,
    })

    expect(modelPlazaDestination(wrapper)).toBeUndefined()
  })

  it('keeps pricing in the dashboard for signed-in users', () => {
    authStore.isAuthenticated = true

    const wrapper = mountHome({
      compact_home_enabled: true,
      model_plaza_enabled: true,
      model_plaza_require_auth: true,
    })

    expect(modelPlazaDestination(wrapper)).toBeUndefined()
  })

  it('keeps pricing off the default home header even with public pricing', () => {
    const wrapper = mountHome({
      model_plaza_enabled: true,
      model_plaza_require_auth: false,
    })

    expect(modelPlazaDestination(wrapper)).toBeUndefined()
  })

  it('hides the model plaza link when the feature is disabled', () => {
    const wrapper = mountHome({
      compact_home_enabled: true,
      model_plaza_enabled: false,
      model_plaza_require_auth: false,
    })

    expect(modelPlazaDestination(wrapper)).toBeUndefined()
  })
})
