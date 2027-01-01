import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount, RouterLinkStub } from '@vue/test-utils'
import { nextTick, reactive } from 'vue'
import AppSidebar from '../AppSidebar.vue'
import type { PersonalMenuEntry } from '@/api/personalMenu'

const auth = reactive({ isAdmin: true, isSimpleMode: true })
const personalMenu = reactive<{ entries: PersonalMenuEntry[] }>({ entries: [] })
const app = reactive({
  siteName: 'Demo',
  siteLogo: '',
  sidebarCollapsed: false,
  sidebarScrollTop: 0,
  publicSettingsLoaded: true,
  cachedPublicSettings: {
    available_channels_enabled: true,
    channel_monitor_enabled: true
  }
})

vi.mock('@/stores/announcements', () => ({ useAnnouncementStore: () => ({ unreadCount: 1 }) }))
vi.mock('@/stores/personalMenu', () => ({ usePersonalMenuStore: () => personalMenu }))
vi.mock('@/components/common/PersonalMenuPanel.vue', () => ({ default: { template: '<span />' } }))
vi.mock('@/stores/app', () => ({ useAppStore: () => app }))
vi.mock('@/stores', () => ({
  useAppStore: () => app,
  useAuthStore: () => auth,
  useOnboardingStore: () => ({}),
  useAdminSettingsStore: () => ({ customMenuItems: [], fetch: vi.fn() })
}))
vi.mock('vue-router', () => ({
  useRoute: () => ({ path: '/admin/channels/monitor' }),
  useRouter: () => ({})
}))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))
vi.mock('@/i18n', () => ({ preloadRouteLocale: vi.fn().mockResolvedValue([]) }))
vi.mock('@/stores/pelican', () => ({ usePelicanStore: () => ({ visible: false, refresh: vi.fn(async () => false) }) }))
vi.mock('../SidebarUsageSummary.vue', () => ({ default: { template: '<span />' } }))
vi.mock('@/components/common/VersionBadge.vue', () => ({ default: { template: '<span />' } }))

enableAutoUnmount(afterEach)

function renderLinks() {
  const wrapper = mount(AppSidebar, { global: { stubs: { RouterLink: RouterLinkStub } } })
  return () => wrapper.findAllComponents(RouterLinkStub).map((link) => link.props('to'))
}

describe('channel navigation', () => {
  beforeEach(() => {
    personalMenu.entries = []
    auth.isAdmin = true
    auth.isSimpleMode = true
    app.cachedPublicSettings = { available_channels_enabled: true, channel_monitor_enabled: true }
    vi.stubGlobal('matchMedia', (query: string) => ({ matches: query === '(min-width: 1024px)', addListener: vi.fn(), removeListener: vi.fn() }))
  })

  afterEach(() => {
    vi.unstubAllGlobals()
  })

  it.each([true, false])('honors both public switches independently in simple mode (admin=%s)', async (isAdmin) => {
    auth.isAdmin = isAdmin
    const links = renderLinks()
    expect(links()).toContain('/available-channels')
    expect(links()).toContain('/monitor')
    expect(links().includes('/admin/channels/monitor')).toBe(isAdmin)
    expect(links()).not.toContain('/admin/channels/pricing')
    expect(links()).not.toContain('/subscriptions')

    app.cachedPublicSettings.channel_monitor_enabled = false
    await nextTick()
    expect(links()).toContain('/available-channels')
    expect(links()).not.toContain('/monitor')
    expect(links()).not.toContain('/admin/channels/monitor')

    app.cachedPublicSettings = { available_channels_enabled: false, channel_monitor_enabled: true }
    await nextTick()
    expect(links()).not.toContain('/available-channels')
    expect(links()).toContain('/monitor')
    expect(links().includes('/admin/channels/monitor')).toBe(isAdmin)
  })

  it('orders groups, keeps billing together and uses only the configured brand', async () => {
    auth.isAdmin = false
    auth.isSimpleMode = false
    app.siteName = ''
    const wrapper = mount(AppSidebar, { global: { stubs: { RouterLink: RouterLinkStub } } })
    expect(wrapper.findAll('[data-group]').map(group => group.attributes('data-group')))
      .toEqual(['dashboard', 'api', 'billing', 'access', 'personal'])
    const paths = (group: string) => wrapper.get(`[data-group="${group}"]`).findAllComponents(RouterLinkStub).map(link => link.props('to'))
    expect(paths('billing')).toEqual(['/purchase', '/redeem', '/orders', '/subscriptions'])
    expect(paths('access')).toEqual(['/connect', '/available-channels', '/monitor'])
    expect(paths('personal')).toEqual(['/profile', '/security-records', '/announcements'])
    const brand = wrapper.get('.sidebar-brand')
    expect(brand.text()).toBe('Sub2API')
    expect(brand.find('img').exists()).toBe(false)
    app.siteName = 'Demo'
    app.siteLogo = '/custom.png'
    await nextTick()
    expect(brand.text()).toBe('Demo')
    expect(brand.get('img').attributes('src')).toBe('/custom.png')
    app.sidebarCollapsed = true
    await nextTick()
    expect(brand.text()).toBe('')
    expect(brand.get('img').attributes('src')).toBe('/custom.png')
    app.sidebarCollapsed = false
    await flushPromises()
    expect(brand.text()).toBe('Demo')
    await brand.get('img').trigger('error')
    expect(brand.find('img').exists()).toBe(false)
    expect(brand.text()).toBe('Demo')
    app.siteLogo = '/new.png'
    await nextTick()
    expect(brand.get('img').attributes('src')).toBe('/new.png')
    app.siteLogo = ''
    await nextTick()
    expect(brand.text()).toBe('Demo')
  })

  it('keeps one copy of each link in the full admin sidebar', () => {
    auth.isSimpleMode = false
    const links = renderLinks()
    for (const path of ['/available-channels', '/monitor', '/admin/channels/monitor', '/admin/channels/pricing']) {
      expect(links().filter((link) => link === path)).toHaveLength(1)
    }
  })

  it('keeps member entries under announcements and closes their dialog after revocation', async () => {
    auth.isAdmin = false
    app.sidebarCollapsed = false
    personalMenu.entries = [
      { id: 7, title: 'Member guide', mode: 'page', icon: 'book', audience: 'all' },
      { id: 8, title: 'Private group', mode: 'popup', icon: 'users', audience: 'svip' }
    ]
    const wrapper = mount(AppSidebar, { global: { stubs: { RouterLink: RouterLinkStub, teleport: true } } })
    const personal = wrapper.get('[data-group="personal"]')
    expect(personal.findAllComponents(RouterLinkStub).map(link => link.props('to')).slice(-2))
      .toEqual(['/announcements', '/personal-menu/7'])
    const group = personal.get('button[aria-label="Private group"]')
    expect(group.find('[data-testid="vip-badge"]').exists()).toBe(true)
    await group.trigger('click')
    expect(wrapper.get('[role="dialog"]').text()).toContain('Private group')
    personalMenu.entries = []
    await nextTick()
    expect(wrapper.find('[role="dialog"]').exists()).toBe(false)
    expect(personal.text()).not.toContain('Private group')
  })
})
