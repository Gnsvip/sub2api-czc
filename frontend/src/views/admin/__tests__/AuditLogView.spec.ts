import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import AuditLogView from '../AuditLogView.vue'

const { list, get } = vi.hoisted(() => ({ list: vi.fn(), get: vi.fn() }))
vi.mock('@/api/admin', () => ({ adminAPI: { audit: { list, get } } }))
vi.mock('@/api', () => ({ totpAPI: {} }))
vi.mock('@/stores', () => ({ useAppStore: () => ({ showError: vi.fn() }) }))
vi.mock('@/components/layout/AppLayout.vue', () => ({ default: { template: '<div><slot /></div>' } }))
vi.mock('vue-i18n', async () => {
  const { default: zh } = await import('@/i18n/locales/zh/admin/audit')
  const lookup = (key: string) => key.split('.').reduce<any>((v, part) => v?.[part], { admin: zh })
  return {
    useI18n: () => ({
      te: (key: string) => typeof lookup(key) === 'string',
      t: (key: string, params?: { seconds: number }) =>
        (lookup(key) || key).replace('{seconds}', String(params?.seconds))
    })
  }
})

const entry = {
  id: 1, created_at: '2027-01-01T00:00:00Z', status_code: 429, method: 'POST',
  path: '/api/v1/auth/send-verify-code', request_id: 'req-1', actor_email: 'private@example.org',
  request_body: '{"code":"private-code"}', credential_masked: 'private-credential', user_agent: 'private-agent',
  extra: {
    registration_stage: 'send_code', registration_reason: 'VERIFY_CODE_TOO_FREQUENT',
    masked_email: 'a***z@example.org', retry_after: 47, query: 'private-query'
  }
}

function mountView() {
  return mount(AuditLogView, {
    global: {
      stubs: {
        Icon: true, Select: true, ConfirmDialog: true,
        Pagination: { template: '<button class="next" @click="$emit(\'update:page\', 2)" />' },
        BaseDialog: { props: ['show'], template: '<section v-if="show" class="dialog"><slot /></section>' }
      }
    }
  })
}

describe('AuditLogView registration failures', () => {
  beforeEach(() => {
    list.mockReset().mockResolvedValue({ items: [entry], total: 25 })
    get.mockReset().mockResolvedValue(entry)
  })
  afterEach(() => vi.restoreAllMocks())

  it('uses the server filter for searches and pagination and resets to the ordinary audit list', async () => {
    const wrapper = mountView()
    await flushPromises()
    expect(list.mock.calls[0][0].registration_failed).toBeUndefined()
    await wrapper.get('.next').trigger('click')
    await flushPromises()
    await wrapper.get('button[aria-pressed]').trigger('click')
    await flushPromises()
    expect(list).toHaveBeenLastCalledWith(expect.objectContaining({ page: 1, registration_failed: true }))
    expect(wrapper.text()).not.toContain('全部清理')
    const search = wrapper.get('input[placeholder*="请求 ID"]')
    await search.setValue('req-1')
    await search.trigger('keyup.enter')
    await flushPromises()
    await wrapper.get('.next').trigger('click')
    await flushPromises()
    expect(list).toHaveBeenLastCalledWith(expect.objectContaining({ page: 2, registration_failed: true, q: 'req-1' }))
    await wrapper.get('.btn-secondary').trigger('click')
    await flushPromises()
    expect(list.mock.calls.at(-1)?.[0].registration_failed).toBeUndefined()
    expect(wrapper.text()).toContain('全部清理')
    wrapper.unmount()
  })

  it.each([true, false])('displays only masked registration diagnostics on desktop=%s', async desktop => {
    const media = window.matchMedia('(min-width: 768px)')
    vi.spyOn(window, 'matchMedia').mockReturnValue({ ...media, matches: desktop })
    const wrapper = mountView()
    await flushPromises()
    expect(wrapper.html()).not.toContain('private')
    await wrapper.get('button[aria-pressed]').trigger('click')
    await flushPromises()
    const row = wrapper.get(desktop ? 'tbody tr' : '[data-field="action"]')
    expect(row.text()).toContain('发送验证码')
    expect(row.text()).toContain('验证码发送过于频繁')
    expect(row.text()).toContain('47 秒')
    expect(wrapper.text()).toContain('req-1')
    expect(wrapper.text()).toContain('a***z@example.org')
    await wrapper.findAll('button').find(button => button.text() === '详情')!.trigger('click')
    await flushPromises()
    expect(wrapper.get('.dialog').text()).toContain('47 秒')
    expect(wrapper.get('.dialog').text()).toContain('a***z@example.org')
    expect(wrapper.html()).not.toContain('private')
    wrapper.unmount()
  })

  it('recovers historical stages without guessing the cause and rejects unexpected diagnostic text', async () => {
    list.mockResolvedValue({
      items: [
        { ...entry, extra: undefined },
        { ...entry, id: 2, path: '/api/v1/auth/register', extra: undefined },
        { ...entry, id: 3, path: '/api/v1/auth/register', extra: {
          registration_stage: 'register', registration_reason: 'INVALID_VERIFY_CODE', masked_email: 'a***@example.org'
        } },
        { ...entry, id: 4, extra: {
          registration_reason: 'private-error', masked_email: 'private@example.org', retry_after: -2
        } },
        { ...entry, id: 5, action: 'login', actor_email: 'admin@example.org', path: '/api/v1/auth/login', extra: {} }
      ], total: 5
    })
    const wrapper = mountView()
    await flushPromises()
    const rows = wrapper.findAll('tbody tr').map(row => row.text())
    expect(rows[0]).toContain('发送验证码未记录失败原因')
    expect(rows[1]).toContain('提交注册未记录失败原因')
    expect(rows[2]).toContain('验证码错误或已过期')
    expect(rows[2]).toContain('a***@example.org')
    expect(rows[3]).toContain('失败原因未知')
    expect(rows[3]).not.toContain('-2 秒')
    expect(rows[4]).toContain('admin@example.org')
    expect(wrapper.html()).not.toContain('private')
    wrapper.unmount()
  })
})
