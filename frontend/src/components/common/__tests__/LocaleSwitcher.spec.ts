import { flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import LocaleSwitcher from '../LocaleSwitcher.vue'

const { setLocale } = vi.hoisted(() => ({ setLocale: vi.fn() }))

vi.mock('@/i18n', () => ({
  setLocale,
  availableLocales: [
    { code: 'en', name: 'English', flag: '🇺🇸' },
    { code: 'zh', name: '中文', flag: '🇨🇳' }
  ]
}))

vi.mock('vue-i18n', () => ({ useI18n: () => ({ locale: { value: 'zh' } }) }))

const reload = vi.fn()

const mountSwitcher = (preservePageTop = false) =>
  // Assert the dropdown state without racing its CSS leave animation.
  mount(LocaleSwitcher, { props: { preservePageTop }, global: { stubs: { Icon: true, Transition: true } } })

const choose = async (wrapper: ReturnType<typeof mountSwitcher>, name: string) => {
  await wrapper.get('button').trigger('click')
  const option = wrapper.findAll('button').find((button) => button.text().includes(name))
  await option!.trigger('click')
  await flushPromises()
}

describe('LocaleSwitcher', () => {
  beforeEach(() => {
    setLocale.mockReset().mockResolvedValue(undefined)
    reload.mockReset()
    vi.stubGlobal('location', { ...window.location, reload })
  })

  afterEach(() => {
    vi.unstubAllGlobals()
  })

  it('closes the dropdown without reloading the page after a language change', async () => {
    const wrapper = mountSwitcher()

    await choose(wrapper, 'English')

    expect(setLocale).toHaveBeenCalledWith('en')
    expect(reload).not.toHaveBeenCalled()
    expect(wrapper.findAll('button')).toHaveLength(1)
  })

  it('does nothing when the current language is chosen again', async () => {
    const wrapper = mountSwitcher()

    await choose(wrapper, '中文')

    expect(setLocale).not.toHaveBeenCalled()
    expect(reload).not.toHaveBeenCalled()
    expect(wrapper.findAll('button')).toHaveLength(1)
  })
  it.each([
    { landing: true, start: 0, end: 65, expected: 1 },
    { landing: false, start: 0, end: 65, expected: 0 },
    { landing: true, start: 52, end: 65, expected: 0 },
    { landing: true, start: 0, end: 400, expected: 0 }
  ])('handles focus scrolling before locale selection: %o', async ({ landing, start, end, expected }) => {
    const scroll = vi.fn()
    vi.stubGlobal('scrollTo', scroll)
    vi.stubGlobal('scrollY', start)
    const wrapper = mountSwitcher(landing)
    await wrapper.get('button').trigger('click')
    vi.stubGlobal('scrollY', 65)
    setLocale.mockImplementationOnce(async () => { vi.stubGlobal('scrollY', end) })
    await wrapper.findAll('button').find(button => button.text().includes('English'))!.trigger('click')
    await flushPromises()
    expect(scroll).toHaveBeenCalledTimes(expected)
    if (expected) expect(scroll).toHaveBeenCalledWith({ top: 0, behavior: 'instant' })
    wrapper.unmount()
  })
})
