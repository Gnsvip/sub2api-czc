import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import UserOrdersView from '../UserOrdersView.vue'
import Select from '@/components/common/Select.vue'
import Pagination from '@/components/common/Pagination.vue'
import OrderTable from '@/components/payment/OrderTable.vue'
import * as orderImage from '@/components/payment/orderImage'

const api = vi.hoisted(() => ({ getMyOrders: vi.fn(), getOrderDetail: vi.fn(), getRefundEligibleProviders: vi.fn() }))
vi.mock('@/api/payment', () => ({ paymentAPI: api }))
const invoices = vi.hoisted(() => ({ get: vi.fn(), post: vi.fn() }))
vi.mock('@/api/client', () => ({ apiClient: invoices }))
vi.mock('@/stores', () => ({
  useAppStore: () => ({ showError: vi.fn(), showSuccess: vi.fn(), contactInfo: 'Support desk' }),
  useAuthStore: () => ({ user: { email: 'test@example.invalid' } })
}))
vi.mock('vue-router', () => ({ useRouter: () => ({ push: vi.fn() }) }))
vi.mock('vue-i18n', async (importOriginal) => ({
  ...await importOriginal<typeof import('vue-i18n')>(),
  useI18n: () => ({ t: (key: string) => key })
}))
enableAutoUnmount(afterEach)

beforeEach(() => {
  vi.clearAllMocks()
  invoices.get.mockResolvedValue({ data: { enabled: false } })
  api.getMyOrders.mockResolvedValue({ data: { items: [], total: 100 } })
  api.getRefundEligibleProviders.mockResolvedValue({ data: { provider_instance_ids: [] } })
})

async function openOrders() {
  const wrapper = mount(UserOrdersView, {
    global: { stubs: {
      AppLayout: { template: '<div><slot /></div>' },
      OrderTable: true, Icon: true, Pagination: true, teleport: true,
      BaseDialog: { props: ['show'], template: '<div v-if="show"><slot /></div>' }
    } }
  })
  await flushPromises()
  wrapper.getComponent(Pagination).vm.$emit('update:page', 4)
  await flushPromises()
  return wrapper
}

describe('order detail images', () => {
  it('exports only the selected order with its number masked by default', async () => {
    const order = {
      id: 5, order_content: 'AI 算力', out_trade_no: 'private-123456',
      payment_trade_no: 'provider-secret', user_email: 'private@example.invalid',
      created_at: '2026-08-10T06:05:54Z', status: 'COMPLETED', order_type: 'balance',
      currency: 'CNY', pay_amount: 90, amount: 100, payment_type: 'alipay',
    }
    api.getOrderDetail.mockResolvedValue({ data: order })
    const canvas = document.createElement('canvas')
    canvas.toDataURL = () => 'data:image/png;base64,AA=='
    const render = vi.spyOn(orderImage, 'drawOrderImage').mockReturnValue(canvas)
    try {
      const wrapper = await openOrders()
      wrapper.getComponent(OrderTable).vm.$emit('detail', { id: 5 })
      await flushPromises()
      expect(api.getOrderDetail).toHaveBeenCalledWith(5)
      expect(wrapper.text()).toContain('AI 算力')
      expect(wrapper.text()).not.toContain('payment.orders.editOne')
      await wrapper.findAll('button').find(b => b.text() === 'payment.orders.preview')!.trigger('click')
      const data = render.mock.calls[0][0]
      expect(data.content).toBe('AI 算力')
      expect(data.amount).toContain('¥90.00')
      expect(JSON.stringify(data)).toContain('•••• 123456')
      expect(JSON.stringify(data)).not.toMatch(/private|provider-secret/)
      await wrapper.get('input[type="checkbox"]').setValue(true)
      expect(JSON.stringify(render.mock.calls[1][0])).toContain('private-123456')
    } finally {
      render.mockRestore()
    }
  })
})

describe('order status filtering', () => {
  it('loads the first page with the selected status', async () => {
    const wrapper = await openOrders()
    const select = wrapper.getComponent(Select)
    await select.get('button').trigger('click')
    await select.findAll('[role="option"]').find(option => option.text() === 'payment.status.pending')!.trigger('click')
    await flushPromises()
    expect(api.getMyOrders).toHaveBeenLastCalledWith({ page: 1, page_size: 20, status: 'PENDING' })
    expect(wrapper.getComponent(Pagination).props('page')).toBe(1)
    expect(api.getMyOrders).toHaveBeenCalledTimes(3)
  })

  it('keeps the current page on manual refresh', async () => {
    const wrapper = await openOrders()
    await wrapper.get('[title="common.refresh"]').trigger('click')
    await flushPromises()
    expect(api.getMyOrders).toHaveBeenLastCalledWith({ page: 4, page_size: 20, status: undefined })
  })
})

describe('invoice requests in my orders', () => {
  it('hides the entry when disabled', async () => {
    const wrapper = await openOrders()
    expect(wrapper.text()).not.toContain('payment.invoice.manage')
  })

  it('filters previous titles, fills the matching tax ID and allows a new title', async () => {
    const history = [
      { buyer_type: 'company', title: 'Example Studio', tax_id: '91330100123456789A' },
      { buyer_type: 'company', title: 'Example Labs', tax_id: '91330100123456789B' },
      { buyer_type: 'personal', title: 'Personal name', tax_id: '' }
    ]
    const balance = { enabled: true, paid_fen: 100000, reserved_fen: 0, available_fen: 100000, minimum_fen: 50000 }
    invoices.get.mockImplementation(async (url: string) => ({ data: url.endsWith('/titles') ? history : balance }))
    const wrapper = await openOrders()
    const click = async (key: string) => {
      await wrapper.findAll('button').find(button => button.text() === 'payment.invoice.' + key)!.trigger('click')
      await flushPromises()
    }
    await click('manage')
    const title = wrapper.get('input[role="combobox"]')
    const tax = wrapper.get('input[maxlength="32"]')
    await title.trigger('focus')
    expect(wrapper.findAll('[role="option"]')).toHaveLength(2)
    await title.setValue('labs')
    expect(wrapper.findAll('[role="option"]')).toHaveLength(1)
    await wrapper.get('[role="option"]').trigger('click')
    expect((title.element as HTMLInputElement).value).toBe('Example Labs')
    expect((tax.element as HTMLInputElement).value).toBe(history[1].tax_id)
    await title.setValue('New company')
    expect((tax.element as HTMLInputElement).value).toBe('')
    expect(wrapper.text()).toContain('payment.invoice.noHistory')
    await title.trigger('keydown', { key: 'Escape' })
    expect(title.attributes('aria-expanded')).toBe('false')
    await title.trigger('keydown', { key: 'ArrowDown' })
    await title.trigger('keydown', { key: 'Enter' })
    expect((tax.element as HTMLInputElement).value).toBe(history[0].tax_id)
    await click('personal')
    await wrapper.get('input[role="combobox"]').trigger('focus')
    expect(wrapper.findAll('[role="option"]')).toHaveLength(1)
    expect(wrapper.get('[role="option"]').text()).toContain('Personal name')
    expect(wrapper.find('input[maxlength="32"]').exists()).toBe(false)
  })

  it('checks the minimum and available amount, previews the example and directs the user to support', async () => {
    const balance = { enabled: true, paid_fen: 100000, reserved_fen: 50000, available_fen: 50000, minimum_fen: 50000 }
    const item = {
      id: 12, amount_fen: 50000, fee_fen: 2000, status: 'pending', buyer_type: 'personal',
      invoice_type: 'ordinary', email: 'test@example.invalid', title: 'Example'
    }
    invoices.get.mockImplementation(async (url: string) => ({
      data: url.endsWith('/balance') ? balance : url.endsWith('/titles') ? [] : { items: [item], has_more: false }
    }))
    invoices.post.mockResolvedValue({ data: { submitted: true } })
    const wrapper = await openOrders()
    const click = async (key: string) => {
      await wrapper.findAll('button').find(button => button.text() === 'payment.invoice.' + key)!.trigger('click')
      await flushPromises()
    }
    await click('manage')
    await click('preview')
    expect(wrapper.get('img').attributes('src')).toContain('invoice-demo')
    await click('personal')
    await wrapper.get('input[maxlength="150"]').setValue('Example')
    const amount = wrapper.get('#invoice-amount')
    const submit = wrapper.get('button[type="submit"]')
    for (const invalid of ['499.99', '500.01', '500.001']) {
      await amount.setValue(invalid)
      expect(submit.attributes('disabled')).toBeDefined()
    }
    await amount.setValue('500')
    expect(submit.attributes('disabled')).toBeUndefined()
    expect(wrapper.text()).toContain('¥20.00')
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(invoices.post).toHaveBeenCalledWith('/payment/invoices', expect.objectContaining({
      amount_fen: 50000, buyer_type: 'personal', tax_id: '', request_id: expect.any(String)
    }))
    expect(wrapper.text()).toContain('payment.invoice.contact')
    expect(wrapper.text()).toContain('Support desk')
    expect(wrapper.text()).toContain('#12')
  })
})
