import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import AdminOrdersView from '@/views/admin/orders/AdminOrdersView.vue'
import AdminOrderDetail from '@/components/admin/payment/AdminOrderDetail.vue'
import OrderReceipt from '../OrderReceipt.vue'
import { canRetryRecharge } from '../orderUtils'
import type { PaymentOrder } from '@/types/payment'

const admin = vi.hoisted(() => ({ getOrders: vi.fn(), getOrder: vi.fn(), retryRecharge: vi.fn() }))
const app = vi.hoisted(() => ({ siteName: 'Test site', showSuccess: vi.fn(), showError: vi.fn() }))
vi.mock('@/api/admin/payment', () => ({ adminPaymentAPI: admin }))
vi.mock('@/stores/app', () => ({ useAppStore: () => app }))
vi.mock('@/stores', () => ({ useAppStore: () => app }))
vi.mock('@/components/layout/AppLayout.vue', () => ({ default: { template: '<main><slot /></main>' } }))
vi.mock('@/components/payment/InvoiceManagement.vue', () => ({ default: { template: '<div />' } }))
vi.mock('@/components/admin/payment/ManualRechargeDialog.vue', () => ({ default: { template: '<div />' } }))
vi.mock('vue-i18n', async () => ({
  ...await vi.importActual<typeof import('vue-i18n')>('vue-i18n'),
  useI18n: () => ({ t: (key: string) => key })
}))

const order: PaymentOrder = {
  id: 9, user_id: 19, status: 'COMPLETED', manual: true, payment_type: 'bank_transfer',
  payment_trade_no: 'CONFIDENTIAL-TRX-9', out_trade_no: 'PUBLIC-ORDER-9',
  currency: 'CNY', amount: 105, bonus_amount: 5, pay_amount: 90.9, fee_amount: 0.9, fee_rate: 1,
  order_type: 'balance', refund_amount: 0, created_at: '2026-12-01T12:00:00Z', expires_at: ''
}
const global = { stubs: {
  BaseDialog: { props: ['show'], template: '<section v-if="show"><slot /></section>' },
  DataTable: { props: ['data'], template: `
    <div v-for="row in data" :key="row.id" :id="'row-' + row.id">
      <slot name="cell-pay_amount" :value="row.pay_amount" :row="row" />
      <slot name="cell-payment_type" :value="row.payment_type" :row="row" />
      <slot name="cell-actions" :row="row" />
    </div>` },
  OrderStatusBadge: true, Pagination: true, Select: true, Icon: true, AdminRefundDialog: true
} }

enableAutoUnmount(afterEach)
beforeEach(() => { vi.clearAllMocks() })

describe('manual payment display and actions', () => {
  it('permits recovery after the server confirms the credit attempt expired', () => {
    expect(canRetryRecharge({ ...order, status: 'RECHARGING' })).toBe(false)
    expect(canRetryRecharge({ ...order, status: 'RECHARGING', manual_lease_expired: true })).toBe(true)
    expect(canRetryRecharge({ ...order, manual_lease_expired: true })).toBe(false)
    expect(canRetryRecharge({ ...order, status: 'FAILED', manual: false })).toBe(false)
  })
  it('limits external references to admin details and retains online refund actions', async () => {
    admin.getOrders.mockResolvedValue({ data: { items: [
      order, { ...order, id: 10, manual: false, payment_type: 'alipay', fee_amount: undefined },
      { ...order, id: 11, status: 'PAID' }, { ...order, id: 12, status: 'FAILED', paid_at: order.created_at }
    ] } })
    admin.getOrder.mockResolvedValueOnce({ data: { order } })
    const w = mount(AdminOrdersView, { global })
    await flushPromises()
    const manual = w.get('#row-9')
    expect(manual.text()).toContain('payment.admin.manual.title')
    expect(manual.text()).toContain('payment.methods.bank_transfer')
    expect(manual.text()).toContain('¥0.90')
    expect(manual.text()).toContain('$105.00')
    expect(manual.text()).not.toContain('payment.admin.refund')
    expect(w.get('#row-10').text()).toContain('payment.admin.refund')
    expect(w.get('#row-11').text()).toContain('payment.admin.retry')
    expect(w.get('#row-12').text()).toContain('payment.admin.retry')
    expect(w.text()).not.toContain('CONFIDENTIAL-TRX-9')
    await manual.get('button').trigger('click')
    await flushPromises()
    expect(w.text()).toContain('CONFIDENTIAL-TRX-9')
    expect(w.text()).not.toContain('payment.admin.expiresAt')
  })

  it('shows the local order number and an explicit empty reference in both admin details', async () => {
    const local = { ...order, payment_trade_no: undefined, out_trade_no: 'LOCAL-ORDER-9' }
    admin.getOrders.mockResolvedValueOnce({ data: { items: [local] } })
    admin.getOrder.mockResolvedValueOnce({ data: { order: local } })
    const w = mount(AdminOrdersView, { global })
    await flushPromises()
    await w.get('#row-9 button').trigger('click')
    await flushPromises()
    const details = mount(AdminOrderDetail, { props: { show: true, order: local }, global })
    for (const view of [w, details]) {
      expect(view.text()).toContain('LOCAL-ORDER-9')
      expect(view.text()).toContain('payment.admin.manual.notProvided')
      expect(view.text()).not.toContain('payment.admin.expiresAt')
    }
  })

  it('shares only public payment fields with the user receipt', () => {
    const w = mount(OrderReceipt, { props: { order }, global })
    expect(w.text()).toContain('PUBLIC-ORDER-9')
    expect(w.text()).toContain('¥90.90')
    expect(w.text()).toContain('¥0.90 (1%)')
    expect(w.text()).toContain('$5.00')
    expect(w.text()).toContain('$105.00')
    expect(w.text()).not.toContain('CONFIDENTIAL-TRX-9')
  })
})
