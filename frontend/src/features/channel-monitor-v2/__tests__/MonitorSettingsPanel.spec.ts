import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import Select from '@/components/common/Select.vue'
import MonitorSettingsPanel from '../MonitorSettingsPanel.vue'
import { CONCRETE_PLATFORM_OPTIONS } from '@/constants/platforms'
import type { MonitorConfig } from '@/api/channelMonitorV2'

const mocks = vi.hoisted(() => ({
  getConfig: vi.fn(),
  getIdleProbes: vi.fn(),
  updateConfig: vi.fn(),
  groups: vi.fn(),
  showError: vi.fn(),
  showSuccess: vi.fn(),
}))
vi.mock('@/api/channelMonitorV2', () => ({
  getConfig: mocks.getConfig,
  getIdleProbes: mocks.getIdleProbes,
  updateConfig: mocks.updateConfig,
  MONITOR_ERROR_CATEGORIES: ['authentication', 'network'],
}))
vi.mock('@/api/admin', () => ({ adminAPI: { groups: { getAllIncludingInactive: mocks.groups } } }))
vi.mock('@/stores/app', () => ({ useAppStore: () => ({
  cachedPublicSettings: { channel_monitor_enabled: true },
  showError: mocks.showError,
  showSuccess: mocks.showSuccess,
}) }))
vi.mock('@/utils/featureFlags', () => ({
  getChannelMonitorMode: () => 'v2',
  isChannelMonitorV2Mode: () => true,
}))
vi.mock('vue-i18n', async () => ({
  ...await vi.importActual<typeof import('vue-i18n')>('vue-i18n'),
  useI18n: () => ({ t: (key: string) => key, te: () => false }),
}))

function config(): MonitorConfig {
  return {
    version: 2,
    enabled: true,
    refresh_interval_seconds: 60,
    platforms: [
      { platform: 'openai', enabled: false, models: ['gpt-4'] },
      { platform: 'custom-provider', enabled: true, models: ['custom-model'] },
    ],
    group_ids: [42],
    ignored_error_categories: [],
    health_thresholds: {
      minimum_sample: 70, warning_error_rate: 0.1, critical_error_rate: 0.3,
      target_ttft_ms: 1500, warning_ttft_ms: 2000, critical_ttft_ms: 5000,
      warning_cache_rate: 0.7, critical_cache_rate: 0.4,
      error_weight: 0.5, ttft_weight: 0.3, cache_weight: 0.2,
    },
  }
}

async function panel(value = config()) {
  mocks.getConfig.mockResolvedValue(value)
  const wrapper = mount(MonitorSettingsPanel, { global: { stubs: { RouterLink: true, teleport: true } } })
  await flushPromises()
  return wrapper
}

function button(wrapper: Awaited<ReturnType<typeof panel>>, key: string) {
  return wrapper.findAll('button').find((item) => item.text() === 'channelMonitorV2.settings.' + key)!
}

async function add(wrapper: Awaited<ReturnType<typeof panel>>, platform: string) {
  wrapper.findComponent(Select).vm.$emit('update:modelValue', platform)
  await flushPromises()
  await button(wrapper, 'addPlatform').trigger('click')
}

beforeEach(() => {
  vi.clearAllMocks()
  mocks.groups.mockResolvedValue([])
  mocks.updateConfig.mockImplementation(async (value) => JSON.parse(JSON.stringify(value)))
})

describe('MonitorSettingsPanel platform configuration', () => {
  it('loads ordered attempts only on demand without editing probe settings', async () => {
    const value = config()
    value.platforms[0].enabled = true
    value.idle_probes = { enabled: true, interval_minutes: 5, failure_threshold: 2, targets: [{ group_id: 42, model: 'gpt-5.4' }] }
    mocks.getIdleProbes.mockResolvedValue([{
      slot: '2026-08-01T00:00:00Z', checked_at: '2026-08-01T00:00:02Z',
      model: 'gpt-5.4', status: 'healthy', duration_ms: 1300, consecutive_failures: 0,
      attempts: [
        { account_id: 18, model: 'gpt-5.4', duration_ms: 10, reason: 'dns_error', cooldown_until: '2026-08-01T00:30:02Z' },
        { account_id: 21, model: 'gpt-5.4', status_code: 503, duration_ms: 90, reason: 'no_channel' },
        { account_id: 24, model: 'gpt-5.4', status_code: 200, duration_ms: 1200 },
      ],
    }])
    const wrapper = await panel(value)
    expect(mocks.getIdleProbes).not.toHaveBeenCalled()
    await button(wrapper, 'probeHistory').trigger('click')
    await flushPromises()
    expect(mocks.getIdleProbes).toHaveBeenCalledWith(42, undefined)
    expect(wrapper.text()).toContain('channelMonitorV2.settings.probeRecovered')
    expect(wrapper.text()).toMatch(/#18.*probeNoStatus.*10 ms.*dns_error.*probeCooldown/)
    expect(wrapper.find('time[datetime="2026-08-01T00:30:02Z"]').exists()).toBe(true)
    expect(wrapper.text()).toMatch(/#21.*HTTP 503.*90 ms.*no_channel.*#24.*HTTP 200.*1200 ms/)
    await button(wrapper, 'probeHistory').trigger('click')
    expect(wrapper.text()).not.toContain('HTTP 503')
    expect(button(wrapper, 'save').attributes('disabled')).toBeDefined()
  })

  it('requires an explicit target and separate media permission within the monitored scope', async () => {
    const value = config()
    value.platforms[0].enabled = true
    value.idle_probes = { enabled: true, interval_minutes: 5, failure_threshold: 2, targets: [] }
    mocks.groups.mockResolvedValue([42, 43].map(id => ({
      id, name: 'Group', platform: 'openai', status: 'active', allow_image_generation: true,
    })))
    const wrapper = await panel(value)
    const picker = wrapper.findAllComponents(Select).find(s => s.props('placeholder') === 'channelMonitorV2.settings.probeGroup')!
    expect(picker.props('options')).toEqual([{ value: 42, label: 'Group · #42' }])
    picker.vm.$emit('update:modelValue', 42)
    await flushPromises()
    await button(wrapper, 'addProbe').trigger('click')
    expect(button(wrapper, 'save').attributes('disabled')).toBeDefined()
    const model = wrapper.get('input[placeholder="channelMonitorV2.settings.probeModel"]')
    await model.setValue('gpt-image-2')
    expect(button(wrapper, 'save').attributes('disabled')).toBeDefined()
    await wrapper.get('input[aria-label="channelMonitorV2.settings.probeMedia"]').setValue(true)
    expect(button(wrapper, 'save').attributes('disabled')).toBeUndefined()
    await model.setValue('gpt-5.4')
    await button(wrapper, 'save').trigger('click')
    await flushPromises()
    expect(mocks.updateConfig.mock.calls[0][0].idle_probes.targets)
      .toEqual([{ group_id: 42, model: 'gpt-5.4', allow_media: false }])
  })

  it('adds a missing provider and saves its models without changing existing settings', async () => {
    const original = config()
    const wrapper = await panel(original)
    expect(button(wrapper, 'save').attributes('disabled')).toBeDefined()
    expect(wrapper.findComponent(Select).props('options')).not.toContainEqual(expect.objectContaining({ value: 'openai' }))

    await wrapper.findComponent(Select).find('button').trigger('click')
    const option = wrapper.findAll('[role="option"]').find((item) => item.text() === 'DeepSeek')!
    await option.trigger('click')
    await button(wrapper, 'addPlatform').trigger('click')
    expect(button(wrapper, 'addPlatform').attributes('disabled')).toBeDefined()
    expect(wrapper.findComponent(Select).props('options')).not.toContainEqual(
      expect.objectContaining({ value: 'deepseek' })
    )
    const models = wrapper.findAll('input[type="text"]').at(-1)!
    await models.setValue(' deepseek-chat, deepseek-reasoner, deepseek-chat ')
    await button(wrapper, 'save').trigger('click')
    await flushPromises()

    expect(mocks.updateConfig).toHaveBeenCalledWith({
      ...original,
      platforms: [...original.platforms, {
        platform: 'deepseek', enabled: true, models: ['deepseek-chat', 'deepseek-reasoner'],
      }],
    })
    expect(button(wrapper, 'save').attributes('disabled')).toBeDefined()
    expect(original.platforms).toHaveLength(2)

    const persisted = mocks.updateConfig.mock.results[0].value
    wrapper.unmount()
    const reloaded = await panel(await persisted)
    expect((reloaded.findAll('input[type="text"]').at(-1)!.element as HTMLInputElement).value).toBe('deepseek-chat, deepseek-reasoner')
    expect(reloaded.findComponent(Select).props('options')).not.toContainEqual(
      expect.objectContaining({ value: 'deepseek' })
    )
    reloaded.unmount()
  })

  it('can start with no configured platforms and rejects duplicate additions', async () => {
    const wrapper = await panel({ ...config(), platforms: [] })
    expect(button(wrapper, 'addPlatform').attributes('disabled')).toBeDefined()
    await add(wrapper, 'kimi')
    await add(wrapper, 'kimi')
    await button(wrapper, 'save').trigger('click')
    await flushPromises()
    expect(mocks.updateConfig.mock.calls[0][0].platforms).toEqual([
      { platform: 'kimi', enabled: true, models: [] },
    ])
    wrapper.unmount()
  })

  it('restores the server config and available options when saving fails', async () => {
    const wrapper = await panel()
    mocks.updateConfig.mockRejectedValueOnce(new Error('save failed'))
    await add(wrapper, 'minimax')
    await button(wrapper, 'save').trigger('click')
    await flushPromises()
    expect(mocks.showError).toHaveBeenCalledOnce()
    expect(wrapper.findComponent(Select).props('options')).toContainEqual(
      expect.objectContaining({ value: 'minimax' })
    )
    expect(wrapper.findAll('input[type="text"]')).toHaveLength(2)
    expect(button(wrapper, 'save').attributes('disabled')).toBeDefined()
    wrapper.unmount()
  })

  it('hides the add control after every supported platform is configured', async () => {
    const wrapper = await panel({
      ...config(),
      platforms: CONCRETE_PLATFORM_OPTIONS.map(({ value }) => ({ platform: value, enabled: true, models: [] })),
    })
    expect(wrapper.findComponent(Select).exists()).toBe(false)
    expect(button(wrapper, 'addPlatform')).toBeUndefined()
    wrapper.unmount()
  })
})
