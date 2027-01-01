import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { personalMenuAPI, type PersonalMenuEntry, type PersonalMenuDetail } from '@/api/personalMenu'
import { usePersonalMenuStore } from '@/stores/personalMenu'
import PersonalMenuPanel from '../PersonalMenuPanel.vue'
import PersonalMenuContent from '../PersonalMenuContent.vue'

const { copy, showError } = vi.hoisted(() => ({ copy: vi.fn(), showError: vi.fn() }))
vi.mock('@/api/client', () => ({ apiClient: {} }))
vi.mock('@/stores/auth', () => ({ useAuthStore: () => ({ isAuthenticated: true }) }))
vi.mock('@/stores/app', () => ({ useAppStore: () => ({ showError }) }))
vi.mock('@/composables/useClipboard', () => ({ useClipboard: () => ({ copied: false, copyToClipboard: copy }) }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))

const entry: PersonalMenuEntry = { id: 5, mode: 'page', audience: 'svip', title: 'Private group', icon: 'users' }
const detail: PersonalMenuDetail = { ...entry, content: 'Welcome', image_data: '', copy_text: 'group-code', url: '' }

enableAutoUnmount(afterEach)
beforeEach(() => {
  setActivePinia(createPinia())
  vi.clearAllMocks()
})
afterEach(() => vi.restoreAllMocks())

describe('personal menu permissions', () => {
  it('clears the sidebar on malformed responses and allows an immediate retry', async () => {
    vi.spyOn(personalMenuAPI, 'list').mockResolvedValueOnce([entry])
      .mockResolvedValueOnce({} as PersonalMenuEntry[]).mockResolvedValueOnce([])
    const menu = usePersonalMenuStore()
    await menu.fetchMenu()
    expect(menu.entries).toHaveLength(1)
    await menu.fetchMenu(true)
    expect(menu.entries).toEqual([])
    expect(menu.failed).toBe(true)
    await menu.fetchMenu()
    expect(menu.loaded).toBe(true)
    expect(menu.failed).toBe(false)
  })

  it('discards late list results from a previous session', async () => {
    let finish!: (items: PersonalMenuEntry[]) => void
    const list = vi.spyOn(personalMenuAPI, 'list')
      .mockReturnValueOnce(new Promise(resolve => { finish = resolve }))
      .mockResolvedValueOnce([])
    const store = usePersonalMenuStore()
    const oldFetch = store.fetchMenu()
    store.clear()
    await store.fetchMenu()
    finish([entry])
    await oldFetch
    await store.fetchMenu()
    expect(list).toHaveBeenCalledTimes(2)
    expect(store.entries).toEqual([])
  })

  it('prevents a direct URL from rendering a hidden item or a late detail after revocation', async () => {
    vi.spyOn(personalMenuAPI, 'list').mockResolvedValueOnce([]).mockResolvedValueOnce([entry]).mockResolvedValueOnce([])
    let finish!: (item: PersonalMenuDetail) => void
    const get = vi.spyOn(personalMenuAPI, 'get').mockReturnValueOnce(new Promise(resolve => { finish = resolve }))
    const store = usePersonalMenuStore()
    await store.fetchMenu()
    const wrapper = mount(PersonalMenuPanel, { props: { itemId: entry.id } })
    expect(get).not.toHaveBeenCalled()
    expect(wrapper.text()).toContain('personalMenu.unavailable')
    await store.fetchMenu(true)
    await flushPromises()
    expect(get).toHaveBeenCalledWith(entry.id)
    await store.fetchMenu(true)
    finish(detail)
    await flushPromises()
    expect(wrapper.text()).toContain('personalMenu.unavailable')
    expect(wrapper.text()).not.toContain(detail.copy_text)
  })

  it('rechecks each popup open and removes the entry if it was disabled between clicks', async () => {
    vi.spyOn(personalMenuAPI, 'list').mockResolvedValue([{ ...entry, mode: 'popup' }])
    const get = vi.spyOn(personalMenuAPI, 'get')
      .mockResolvedValueOnce({ ...detail, mode: 'popup' }).mockRejectedValueOnce({ status: 404 })
    const store = usePersonalMenuStore()
    await store.fetchMenu()
    const props = { itemId: entry.id, popup: true }
    const first = mount(PersonalMenuPanel, { props })
    await flushPromises()
    await first.get('button').trigger('click')
    expect(copy).toHaveBeenCalledWith(detail.copy_text)
    first.unmount()
    const second = mount(PersonalMenuPanel, { props })
    await flushPromises()
    expect(get).toHaveBeenCalledTimes(2)
    expect(store.entries).toEqual([])
    expect(showError).toHaveBeenCalledWith('personalMenu.unavailable')
    expect(second.text()).not.toContain(detail.copy_text)
  })

  it('limits links to HTTPS, blocks remote embeds, and never adds account information', async () => {
    const item = {
      ...detail,
      content: '**Hello** ![out](https://example.com/img) [bad](http://example.com/) <script>alert(1)</script>',
      image_data: 'data:image/png;base64,YQ==',
      url: 'https://example.com/join?code=abc'
    }
    const wrapper = mount(PersonalMenuContent, { props: { item } })
    expect(wrapper.get('strong').text()).toBe('Hello')
    expect(wrapper.find('script').exists()).toBe(false)
    expect(wrapper.findAll('img').map(image => image.attributes('src'))).toEqual([item.image_data])
    expect(wrapper.findAll('a[href]').map(link => link.attributes('href'))).toEqual([item.url])
    expect(wrapper.get('a[href]').attributes('rel')).toBe('noopener noreferrer')
    await wrapper.setProps({ preview: true })
    expect(wrapper.find('a[href]').exists()).toBe(false)
    await wrapper.setProps({ preview: false, item: { ...item, image_data: 'https://example.com/code', url: 'javascript:alert(1)' } })
    expect(wrapper.find('img, a[href]').exists()).toBe(false)
  })
})
