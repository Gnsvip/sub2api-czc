import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import CodexLongSessionSettings from './CodexLongSessionSettings.vue'

const { get, put, getAll } = vi.hoisted(() => ({ get: vi.fn(), put: vi.fn(), getAll: vi.fn() }))
vi.mock('@/api/client', () => ({ apiClient: { get, put } }))
vi.mock('@/api', async () => ({
  adminAPI: { settings: (await import('@/api/admin/settings')).settingsAPI, groups: { getAll } }
}))
vi.mock('vue-i18n', async () => ({
  ...await vi.importActual<typeof import('vue-i18n')>('vue-i18n'),
  useI18n: () => ({ t: (key: string) => key })
}))

const url = '/admin/settings/codex-long-session'
const defaults = {
  mode: 'smart', stats_mib: 10, soft_mib: 60, hard_mib: 96, recovery_mib: 128,
  history_images_enabled: true, history_images_mib: 80, forward_budget_mib: 512
}
const admissionCounts = {
  recovery_admitted: 19, recovery_busy: 7, early_413: 11,
  forward_busy: 6, forward_global_busy: 5, forward_user_busy: 1,
  forward_queue_depth: 4, forward_waited: 15, forward_admitted_after_wait: 8,
  forward_wait_timeout: 2, forward_wait_canceled: 1, forward_queue_full: 3
}
let wrapper: VueWrapper
const el = (id: string) => wrapper.get('[data-testid="' + id + '"]')
const globalField = (key: string) => el('policy-global').get('[data-testid="' + key + '"]')

beforeEach(() => {
  vi.resetAllMocks()
  get.mockResolvedValue({ data: { global: { ...defaults }, groups: {} } })
  getAll.mockResolvedValue([{ id: 8, name: 'OpenAI #8', platform: 'openai' }, { id: 7, name: 'Other', platform: 'gemini' }])
  put.mockImplementation(async (_url, body) => ({ data: JSON.parse(JSON.stringify(body)) }))
})
afterEach(() => wrapper?.unmount())

describe('Codex long session settings', () => {
  it('keeps the pending long session policy separate from first-token updates', async () => {
    const { settingsAPI } = await import('@/api/admin/settings')
    wrapper = mount(CodexLongSessionSettings)
    await flushPromises()
    await globalField('mode').setValue('observe')
    const timeout = {
      enabled: true, action: 'none' as const, temp_unsched_minutes: 5, threshold_count: 3,
      threshold_window_minutes: 10, first_token: { timeout_seconds: 80, group_timeout_seconds: {}, retry_enabled: false }
    }
    await settingsAPI.updateStreamTimeoutSettings(timeout)
    expect(put).toHaveBeenNthCalledWith(1, '/admin/settings/stream-timeout', timeout)
    await el('save-policy').trigger('click')
    await flushPromises()
    expect(put).toHaveBeenNthCalledWith(2, url, { global: { ...defaults, mode: 'observe' }, groups: {} })
    expect(put).toHaveBeenCalledTimes(2)
  })

  it('saves a separate group policy and removes it to restore inheritance', async () => {
    wrapper = mount(CodexLongSessionSettings)
    await flushPromises()
    expect(get).toHaveBeenCalledWith(url)
    expect((globalField('mode').element as HTMLSelectElement).value).toBe('smart')
    expect(globalField('history_images_enabled').attributes('aria-checked')).toBe('true')
    expect((globalField('history_images_mib').element as HTMLInputElement).value).toBe('80')
    expect(getAll).toHaveBeenCalledWith('openai')
    expect(el('group-select').text()).not.toContain('Other')
    expect(el('save-policy').attributes('type')).toBe('button')
    expect(el('save-policy').attributes('disabled')).toBeDefined()
    await globalField('mode').setValue('observe')
    await el('group-select').setValue('8')
    await el('add-group').trigger('click')
    expect(el('group-select').text()).not.toContain('OpenAI #8')
    await el('policy-8').get('[data-testid="mode"]').setValue('smart')
    await el('policy-8').get('[data-testid="hard_mib"]').setValue('85')
    await el('save-policy').trigger('click')
    await flushPromises()
    expect(put).toHaveBeenCalledWith(url, {
      global: { ...defaults, mode: 'observe' },
      groups: { '8': { ...defaults, mode: 'smart', hard_mib: 85 } }
    })
    expect(wrapper.get('[role="status"]').exists()).toBe(true)
    await el('restore-default').trigger('click')
    await el('save-policy').trigger('click')
    await flushPromises()
    expect(put).toHaveBeenLastCalledWith(url, { global: { ...defaults, mode: 'observe' }, groups: {} })
  })

  it('validates integer bounds, rejects inverted thresholds and accepts equality', async () => {
    wrapper = mount(CodexLongSessionSettings)
    await flushPromises()
    expect(globalField('recovery_mib').attributes('max')).toBe('128')
    expect(globalField('hard_mib').attributes('max')).toBe('96')
    for (const [field, value] of [
      ['stats_mib', '0'], ['soft_mib', '9'], ['hard_mib', '19'], ['recovery_mib', '49'],
      ['recovery_mib', '129'], ['hard_mib', '97'], ['hard_mib', '84.5'], ['soft_mib', '']
    ] as const) {
      await globalField(field).setValue(value)
      expect(wrapper.get('[role="alert"]').exists()).toBe(true)
      expect(el('save-policy').attributes('disabled')).toBeDefined()
      await globalField(field).setValue(String(defaults[field]))
    }
    await globalField('soft_mib').setValue('96')
    for (const size of ['96', '97', '128']) {
      await globalField('recovery_mib').setValue(size)
      expect(el('save-policy').attributes('disabled')).toBeUndefined()
    }
    await el('save-policy').trigger('click')
    await flushPromises()
    expect(put).toHaveBeenCalledTimes(1)
  })

  it('preserves pre-upgrade overrides without activating new features', async () => {
    const legacy = { mode: 'smart', stats_mib: 10, soft_mib: 20, hard_mib: 50, recovery_mib: 96 }
    get.mockResolvedValueOnce({ data: { global: legacy, groups: { '8': { ...legacy, hard_mib: 28 } } } })
    wrapper = mount(CodexLongSessionSettings)
    await flushPromises()
    expect(el('save-policy').attributes('disabled')).toBeDefined()
    expect(globalField('history_images_enabled').attributes('aria-checked')).toBe('false')
    expect(globalField('forward_budget_auto').attributes('aria-checked')).toBe('false')
    expect((globalField('forward_budget_mib').element as HTMLInputElement).value).toBe('0')
    await el('policy-8').get('[data-testid="history_images_enabled"]').trigger('click')
    await el('save-policy').trigger('click')
    await flushPromises()
    expect(put).toHaveBeenCalledWith(url, {
      global: { ...legacy, history_images_enabled: false, history_images_mib: 0, forward_budget_mib: 0 },
      groups: { '8': { ...legacy, hard_mib: 28, history_images_enabled: true, history_images_mib: 28, forward_budget_mib: 0 } }
    })
  })

  it('initializes resizing at 80 MiB within the edited limits and keeps a saved threshold', async () => {
    const legacy = { mode: 'smart', stats_mib: 10, soft_mib: 20, hard_mib: 50, recovery_mib: 96 }
    get.mockResolvedValueOnce({ data: { global: legacy, groups: { '8': { ...legacy, history_images_mib: 40 } } } })
    wrapper = mount(CodexLongSessionSettings)
    await flushPromises()
    await globalField('hard_mib').setValue('96')
    await globalField('history_images_enabled').trigger('click')
    expect((globalField('history_images_mib').element as HTMLInputElement).value).toBe('80')
    await el('policy-8').get('[data-testid="history_images_enabled"]').trigger('click')
    expect((el('policy-8').get('[data-testid="history_images_mib"]').element as HTMLInputElement).value).toBe('40')
  })

  it('copies the current resizing and forwarding options into independent group overrides', async () => {
    wrapper = mount(CodexLongSessionSettings)
    await flushPromises()
    await globalField('history_images_mib').setValue('38')
    await globalField('forward_budget_mib').setValue('256')
    await el('group-select').setValue('8')
    await el('add-group').trigger('click')
    await el('policy-8').get('[data-testid="history_images_mib"]').setValue('72')
    await el('policy-8').get('[data-testid="forward_budget_mib"]').setValue('0')
    await el('save-policy').trigger('click')
    await flushPromises()
    expect(put).toHaveBeenCalledWith(url, {
      global: { ...defaults, history_images_enabled: true, history_images_mib: 38, forward_budget_mib: 256 },
      groups: { '8': { ...defaults, history_images_enabled: true, history_images_mib: 72, forward_budget_mib: 0 } }
    })
  })

  it('keeps manual budgets when toggling automatic mode independently per group', async () => {
    get.mockResolvedValueOnce({ data: { global: { ...defaults, forward_budget_auto: false }, groups: {} } })
    wrapper = mount(CodexLongSessionSettings)
    await flushPromises()
    await globalField('forward_budget_mib').setValue('256')
    await globalField('forward_budget_auto').trigger('click')
    expect(globalField('forward_budget_mib').attributes('disabled')).toBeDefined()
    await el('group-select').setValue('8')
    await el('add-group').trigger('click')
    const group = el('policy-8')
    expect(group.get('[data-testid="forward_budget_auto"]').attributes('aria-checked')).toBe('true')
    await group.get('[data-testid="forward_budget_auto"]').trigger('click')
    expect(group.get('[data-testid="forward_budget_mib"]').attributes('disabled')).toBeUndefined()
    await el('save-policy').trigger('click')
    await flushPromises()
    const manual = { ...defaults, forward_budget_mib: 256 }
    expect(put).toHaveBeenCalledWith(url, {
      global: { ...manual, forward_budget_auto: true }, groups: { '8': manual }
    })
    await globalField('forward_budget_auto').trigger('click')
    expect((globalField('forward_budget_mib').element as HTMLInputElement).value).toBe('256')
    await el('save-policy').trigger('click')
    await flushPromises()
    expect(put).toHaveBeenLastCalledWith(url, { global: manual, groups: { '8': manual } })
  })

  it('loads automatic mode without a manual budget and preserves zero on save', async () => {
    const automatic = { ...defaults, forward_budget_auto: true, forward_budget_mib: undefined }
    get.mockResolvedValueOnce({ data: { global: automatic, groups: {} } })
    wrapper = mount(CodexLongSessionSettings)
    await flushPromises()
    expect(globalField('forward_budget_auto').attributes('aria-checked')).toBe('true')
    await globalField('soft_mib').setValue('62')
    await el('save-policy').trigger('click')
    await flushPromises()
    expect(put).toHaveBeenCalledWith(url, {
      global: { ...automatic, soft_mib: 62, forward_budget_mib: 0 }, groups: {}
    })
  })

  it('checks resize boundaries while enabled and rejects invalid memory budgets', async () => {
    wrapper = mount(CodexLongSessionSettings)
    await flushPromises()
    for (const size of ['9', '97', '10.5', '']) {
      await globalField('history_images_mib').setValue(size)
      expect(globalField('history_images_mib').attributes('aria-invalid')).toBe('true')
      expect(el('save-policy').attributes('disabled')).toBeDefined()
    }
    await globalField('history_images_mib').setValue('10')
    expect(el('save-policy').attributes('disabled')).toBeUndefined()
    for (const size of ['-1', '1', '31', '32.5', '65537', '']) {
      await globalField('forward_budget_mib').setValue(size)
      expect(globalField('forward_budget_mib').attributes('aria-invalid')).toBe('true')
      expect(globalField('forward_budget_auto').attributes('disabled')).toBeDefined()
      expect(el('save-policy').attributes('disabled')).toBeDefined()
    }
    for (const size of ['0', '32', '65536']) {
      await globalField('forward_budget_mib').setValue(size)
      expect(el('save-policy').attributes('disabled')).toBeUndefined()
    }
    await globalField('history_images_mib').setValue('')
    await globalField('history_images_enabled').trigger('click')
    await el('save-policy').trigger('click')
    await flushPromises()
    expect(put).toHaveBeenCalledWith(url, {
      global: { ...defaults, history_images_enabled: false, forward_budget_mib: 65536 }, groups: {}
    })
  })

  it('does not overwrite failed reads, preserves unavailable groups and allows retrying a failed save', async () => {
    get.mockRejectedValueOnce(new Error('offline'))
    wrapper = mount(CodexLongSessionSettings)
    await flushPromises()
    expect(wrapper.find('[data-testid="save-policy"]').exists()).toBe(false)
    get.mockResolvedValueOnce({ data: { global: { ...defaults, mode: 'off' }, groups: { '99': { ...defaults } } } })
    await wrapper.get('button').trigger('click')
    await flushPromises()
    expect(el('policy-99').text()).toContain('#99')
    expect((globalField('mode').element as HTMLSelectElement).value).toBe('off')
    await globalField('mode').setValue('smart')
    put.mockRejectedValueOnce(new Error('save failed'))
    await el('save-policy').trigger('click')
    await flushPromises()
    expect(wrapper.get('[role="alert"]').exists()).toBe(true)
    await el('save-policy').trigger('click')
    await flushPromises()
    expect(put).toHaveBeenLastCalledWith(url, { global: { ...defaults, mode: 'smart' }, groups: { '99': defaults } })
  })

  it('only loads metrics on demand and does not misreport unavailable size comparisons', async () => {
    wrapper = mount(CodexLongSessionSettings)
    await flushPromises()
    expect(get).toHaveBeenCalledTimes(1)
    get.mockResolvedValueOnce({ data: {
      compact_success: 3, compact_failed: 1, compact_attempts: 5, compact_pairs: 0,
      compact_after_bytes: 0, raw_bytes: 1048576, avg_first_ms: 223.7, first_samples: 2,
      avg_queue_ms: 0, queue_samples: 0, failures: { canceled: 1 },
      history_images_reduced: 5, history_images_saved_bytes: 2097152, forward_busy: 2, forward_too_large: 1
    } })
    const details = el('codex-metrics')
    ;(details.element as HTMLDetailsElement).open = true
    await details.trigger('toggle')
    await flushPromises()
    expect(get).toHaveBeenLastCalledWith(url + '/metrics')
    expect(el('raw_bytes').text()).toBe('1 MB')
    expect(el('avg_first_ms').text()).toBe('223.7 ms · n=2')
    expect(el('avg_queue_ms').text()).toBe('—')
    expect(el('compact_rate').text()).toBe('75.0%')
    expect(el('compact_after_bytes').text()).toBe('—')
    expect(el('history_images_reduced').text()).toBe('5')
    expect(el('history_images_saved_bytes').text()).toBe('2 MB')
    expect(el('forward_busy').text()).toBe('2')
    expect(el('forward_auto_mib').text()).toBe('—')
    expect(el('forward_inflight_bytes').text()).toBe('—')
    expect(el('forward_available_bytes').text()).toBe('—')
    for (const key of Object.keys(admissionCounts)) {
      if (key !== 'forward_busy') expect(el(key).text()).toBe('—')
    }
    expect(el('forward_too_large').text()).toBe('1')
    expect(details.text()).toContain('admin.settings.codexLongSession.reasons.canceled')
    await details.trigger('toggle')
    expect(get).toHaveBeenCalledTimes(2)
    expect(put).not.toHaveBeenCalled()
  })

  it('separates oversized request recovery from forwarding and shows zeroes on refresh', async () => {
    wrapper = mount(CodexLongSessionSettings)
    await flushPromises()
    get.mockResolvedValueOnce({ data: {
      forward_auto_mib: 768, forward_inflight_bytes: 64 * 1048576, forward_available_bytes: 704 * 1048576,
      ...admissionCounts
    } })
    const details = el('codex-metrics')
    ;(details.element as HTMLDetailsElement).open = true
    await details.trigger('toggle')
    await flushPromises()
    expect(el('forward_auto_mib').text()).toBe('768 MiB')
    expect(el('forward_inflight_bytes').text()).toBe('64 MiB')
    expect(el('forward_available_bytes').text()).toBe('704 MiB')
    const recovery = el('recovery_admitted').element.closest('section')
    expect(recovery?.textContent).toContain('admin.settings.codexLongSession.recoveryHint')
    expect(recovery?.querySelector('[data-testid="forward_waited"]')).toBeNull()
    for (const [key, count] of Object.entries(admissionCounts)) {
      expect(el(key).text()).toBe(String(count))
    }
    get.mockResolvedValueOnce({ data: {
      forward_auto_mib: 0, forward_inflight_bytes: 0, forward_available_bytes: 0,
      ...Object.fromEntries(Object.keys(admissionCounts).map(key => [key, 0]))
    } })
    await details.get('button').trigger('click')
    await flushPromises()
    expect(el('forward_auto_mib').text()).toBe('admin.settings.codexLongSession.autoPaused')
    expect(el('forward_inflight_bytes').text()).toBe('0 MiB')
    expect(el('forward_available_bytes').text()).toBe('0 MiB')
    for (const key of Object.keys(admissionCounts)) expect(el(key).text()).toBe('0')
  })
})
