import { enableAutoUnmount, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import ManualRechargeDialog from '../ManualRechargeDialog.vue'

const api = vi.hoisted(() => ({ get: vi.fn(), post: vi.fn() }))
const app = vi.hoisted(() => ({ showSuccess: vi.fn(), showError: vi.fn() }))
vi.mock('@/api/client', () => ({ apiClient: api }))
vi.mock('@/stores/app', () => ({ useAppStore: () => app }))
vi.mock('vue-i18n', async () => ({
  ...await vi.importActual<typeof import('vue-i18n')>('vue-i18n'),
  useI18n: () => ({ t: (key: string) => key })
}))

const user = { id: 19, email: 'recipient@example.org', username: 'Recipient', balance: 5, status: 'active' as const }
const quote = {
  user_id: user.id, payment_type: 'alipay', currency: 'CNY', quote_id: 'review-1',
  base_amount: 100, pay_base: 90, fee_rate: 1, fee_amount: 0.9, pay_amount: 90.9,
  amount: 105, bonus_amount: 5
}
const order = { id: 71, status: 'COMPLETED', amount: quote.amount }

function openDialog(preselected = true) {
  return mount(ManualRechargeDialog, {
    props: preselected ? { user } : {},
    global: { stubs: {
      BaseDialog: { template: '<div><slot /><slot name="footer" /></div>' },
      Icon: true
    } }
  })
}

async function reviewOrder() {
  const w = openDialog()
  api.post.mockResolvedValueOnce({ data: quote })
  await w.get('#manual-amount').setValue('100')
  await w.get('#manual-trade').setValue('  REF-100  ')
  await vi.advanceTimersByTimeAsync(300)
  expect(api.post).toHaveBeenCalledWith('/admin/payment/orders/manual/quote',
    { user_id: 19, amount: 100, payment_type: 'alipay' }, expect.objectContaining({ signal: expect.anything() }))
  await w.get('button.btn-primary').trigger('click')
  expect(w.get('button.btn-primary').attributes('disabled')).toBeDefined()
  await w.get('input[type=checkbox]').setValue(true)
  return w
}

enableAutoUnmount(afterEach)
beforeEach(() => {
  vi.resetAllMocks()
  vi.useFakeTimers()
})
afterEach(() => { vi.useRealTimers() })

describe('manual recharge entry', () => {
  it('debounces identity lookup, discards stale results and supports keyboard selection and replacement', async () => {
    const w = openDialog(false)
    let resolveFirst!: (value: unknown) => void
    api.get.mockReturnValueOnce(new Promise(resolve => { resolveFirst = resolve }))
      .mockResolvedValueOnce({ data: { items: [user, { ...user, id: 20, status: 'disabled' }] } })
    const input = w.get('[role=combobox]')
    await input.setValue('rec')
    await input.setValue('recipient')
    expect(api.get).not.toHaveBeenCalled()
    await vi.advanceTimersByTimeAsync(300)
    await input.setValue('#19')
    expect(api.get.mock.calls[0][1].signal.aborted).toBe(true)
    await vi.advanceTimersByTimeAsync(300)
    expect(api.get).toHaveBeenLastCalledWith('/admin/users', expect.objectContaining({
      params: expect.objectContaining({ search: '#19', page: 1, page_size: 10, identity_only: true, status: 'active', include_subscriptions: false })
    }))
    resolveFirst({ data: { items: [{ ...user, id: 1, email: 'wrong@example.org' }] } })
    await vi.advanceTimersByTimeAsync(0)
    expect(w.findAll('[role=option]')).toHaveLength(1)
    expect(w.get('[role=option]').text()).toContain(user.email)
    await input.trigger('keydown', { key: 'Enter' })
    expect(w.find('[role=combobox]').exists()).toBe(false)
    expect(w.text()).toContain('#19')
    await w.get('#manual-trade').setValue('REF-100')
    await w.get('button.text-primary-600').trigger('click')
    expect(w.find('[role=combobox]').exists()).toBe(true)
    expect((w.get('#manual-trade').element as HTMLInputElement).value).toBe('')
    expect(api.post).not.toHaveBeenCalled()
  })

  it('invalidates a stale quote before the debounce ends and rejects invalid amounts or references', async () => {
    const w = openDialog()
    let resolveFirst!: (value: unknown) => void
    api.post.mockReturnValueOnce(new Promise(resolve => { resolveFirst = resolve }))
      .mockResolvedValueOnce({ data: { ...quote, payment_type: 'bank_transfer', quote_id: 'review-2', fee_amount: 0, pay_amount: 90, fee_rate: 0 } })
    await w.get('#manual-amount').setValue('100.005')
    await vi.advanceTimersByTimeAsync(300)
    expect(api.post).not.toHaveBeenCalled()
    await w.get('#manual-amount').setValue('100')
    await vi.advanceTimersByTimeAsync(300)
    await w.get('#manual-method').setValue('bank_transfer')
    expect(api.post.mock.calls[0][2].signal.aborted).toBe(true)
    await vi.advanceTimersByTimeAsync(300)
    resolveFirst({ data: quote })
    await vi.advanceTimersByTimeAsync(0)
    expect(w.text()).not.toContain('¥90.90')
    expect(w.text()).toContain('¥90.00')
    await w.get('#manual-trade').setValue('bad ref')
    expect(w.get('button.btn-primary').attributes('disabled')).toBeDefined()
    await w.get('#manual-trade').setValue('REF-100')
    expect(w.get('button.btn-primary').attributes('disabled')).toBeUndefined()
    await w.get('#manual-amount').setValue('101')
    expect(w.get('button.btn-primary').attributes('disabled')).toBeDefined()
    expect(w.text()).not.toContain('¥90.00')
  })

  it('shows the server quote and submits the original amount once with a reusable idempotency key', async () => {
    const w = await reviewOrder()
    expect(api.get).not.toHaveBeenCalled()
    expect(w.text()).toContain('$5.00 → $110.00')
    for (const displayed of ['¥100.00', '¥90.00', '¥0.90', '¥90.90', '+$5.00', '$105.00']) {
      expect(w.text()).toContain(displayed)
    }
    api.post.mockRejectedValueOnce({ message: 'Network error' }).mockResolvedValueOnce({ data: order })
    const button = w.get('button.btn-primary')
    await Promise.all([button.trigger('click'), button.trigger('click')])
    await vi.advanceTimersByTimeAsync(0)
    expect(api.post).toHaveBeenCalledTimes(2)
    expect(w.emitted('created')).toBeUndefined()
    expect(w.text()).toContain('Network error')
    const key = api.post.mock.calls[1][2].headers['Idempotency-Key']
    expect(key).toBeTruthy()
    await button.trigger('click')
    await vi.advanceTimersByTimeAsync(0)
    expect(api.post).toHaveBeenLastCalledWith('/admin/payment/orders/manual', {
      user_id: user.id, amount: 100, payment_type: 'alipay', quote_id: 'review-1', payment_trade_no: 'REF-100'
    }, { headers: { 'Idempotency-Key': key } })
    expect(app.showSuccess).toHaveBeenCalledOnce()
    expect(w.emitted('created')).toHaveLength(1)
    expect(w.emitted('close')).toHaveLength(1)
  })

  it.each(['alipay', 'wxpay', 'bank_transfer'])('allows a blank reference for %s and warns before crediting', async method => {
    const w = openDialog()
    api.post.mockResolvedValueOnce({ data: { ...quote, payment_type: method } })
      .mockResolvedValueOnce({ data: { ...order, out_trade_no: 'LOCAL-71' } })
    await w.get('#manual-method').setValue(method)
    await w.get('#manual-amount').setValue('100')
    await w.get('#manual-trade').setValue('   ')
    await vi.advanceTimersByTimeAsync(300)
    expect(w.get('#manual-trade').attributes('placeholder')).toBe(
      method === 'bank_transfer' ? 'payment.admin.manual.bankHint' : 'payment.admin.manual.tradeHint'
    )
    expect(w.get('button.btn-primary').attributes('disabled')).toBeUndefined()
    await w.get('button.btn-primary').trigger('click')
    expect(w.text()).toContain('payment.admin.manual.noReference')
    expect(w.text()).toContain('payment.admin.manual.noCharge')
    expect(w.get('button.btn-primary').attributes('disabled')).toBeDefined()
    await w.get('input[type=checkbox]').setValue(true)
    await w.get('button.btn-primary').trigger('click')
    await vi.advanceTimersByTimeAsync(0)
    expect(api.post).toHaveBeenCalledTimes(2)
    expect(api.post).toHaveBeenLastCalledWith('/admin/payment/orders/manual', {
      user_id: user.id, amount: 100, payment_type: method, quote_id: quote.quote_id, payment_trade_no: ''
    }, { headers: { 'Idempotency-Key': expect.any(String) } })
    expect(app.showSuccess).toHaveBeenCalledOnce()
  })

  it('reuses the same request key after timeout and back, rotating only for a different submission', async () => {
    const w = openDialog()
    api.post.mockResolvedValueOnce({ data: quote }).mockRejectedValue({ message: 'Timeout' })
    await w.get('#manual-amount').setValue('100')
    await vi.advanceTimersByTimeAsync(300)
    async function attempt() {
      await w.get('button.btn-primary').trigger('click')
      await w.get('input[type=checkbox]').setValue(true)
      await w.get('button.btn-primary').trigger('click')
      await vi.advanceTimersByTimeAsync(0)
      expect(w.text()).toContain('Timeout')
      await w.get('button.btn-secondary').trigger('click')
      return api.post.mock.lastCall?.[2].headers['Idempotency-Key']
    }
    const key = await attempt()
    expect(key).toBeTruthy()
    expect(await attempt()).toBe(key)
    await w.get('#manual-trade').setValue('REF-2')
    expect(await attempt()).not.toBe(key)
    await w.get('#manual-trade').setValue('')
    expect(await attempt()).toBe(key)
    expect(w.emitted('created')).toBeUndefined()
  })

  it.each(['PAID', 'FAILED'])('refreshes the order list without claiming credit when status is %s', async status => {
    const w = await reviewOrder()
    api.post.mockResolvedValueOnce({ data: { ...order, status } })
    await w.get('button.btn-primary').trigger('click')
    await vi.advanceTimersByTimeAsync(0)
    expect(app.showSuccess).not.toHaveBeenCalled()
    expect(app.showError).toHaveBeenCalledWith('payment.admin.manual.uncredited')
    expect(w.emitted('created')).toHaveLength(1)
  })

  it.each(['DUPLICATE_TRADE_NO', 'QUOTE_CHANGED'])('requires a new review on %s', async reason => {
    const w = await reviewOrder()
    api.post.mockRejectedValueOnce({ reason, message: 'Check payment' })
    await w.get('button.btn-primary').trigger('click')
    await vi.advanceTimersByTimeAsync(0)
    expect(w.find('#manual-trade').exists()).toBe(true)
    expect(w.find('input[type=checkbox]').exists()).toBe(false)
    expect(w.emitted('created')).toBeUndefined()
    if (reason === 'QUOTE_CHANGED') {
      expect(w.get('button.btn-primary').attributes('disabled')).toBeDefined()
      api.post.mockResolvedValueOnce({ data: { ...quote, quote_id: 'new-quote', amount: 110 } })
      await vi.advanceTimersByTimeAsync(300)
      expect(w.text()).toContain('$110.00')
    }
  })
})
