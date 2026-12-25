import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'

import type { DashboardStats } from '@/types'
import DashboardView from '../DashboardView.vue'

const { getSnapshotV2, getUserUsageTrend, getUserSpendingRanking, getUserBreakdown, routerPush } = vi.hoisted(() => ({
  getSnapshotV2: vi.fn(),
  getUserUsageTrend: vi.fn(),
  getUserSpendingRanking: vi.fn(),
  getUserBreakdown: vi.fn(),
  routerPush: vi.fn()
}))

vi.mock('vue-chartjs', () => ({
  Doughnut: { template: '<div />' },
  Line: { name: 'Line', props: ['data', 'options'], template: '<div class="line-chart" />' }
}))

vi.mock('@/api/admin/dashboard', () => ({
  default: { getSnapshotV2, getUserUsageTrend, getUserSpendingRanking, getUserBreakdown },
  getUserBreakdown,
  getSnapshotV2,
  getUserUsageTrend,
  getUserSpendingRanking
}))

vi.mock('@/api/admin', () => ({
  adminAPI: { dashboard: { getSnapshotV2, getUserUsageTrend, getUserSpendingRanking } }
}))

vi.mock('@/stores/app', () => ({
  useAppStore: () => ({
    showError: vi.fn()
  })
}))

vi.mock('vue-router', () => ({
  useRouter: () => ({
    push: routerPush
  })
}))

vi.mock('vue-i18n', async () => {
  const actual = await vi.importActual<typeof import('vue-i18n')>('vue-i18n')
  return {
    ...actual,
    useI18n: () => ({
      t: (key: string) => key
    })
  }
})

const createDashboardStats = (): DashboardStats => ({
  total_users: 0,
  today_new_users: 0,
  active_users: 0,
  hourly_active_users: 0,
  stats_updated_at: '',
  stats_stale: false,
  total_api_keys: 0,
  active_api_keys: 0,
  total_accounts: 0,
  normal_accounts: 0,
  error_accounts: 0,
  ratelimit_accounts: 0,
  overload_accounts: 0,
  total_requests: 0,
  total_input_tokens: 0,
  total_output_tokens: 0,
  total_cache_creation_tokens: 0,
  total_cache_read_tokens: 0,
  total_tokens: 0,
  total_cost: 0,
  total_actual_cost: 0,
  today_requests: 0,
  today_input_tokens: 0,
  today_output_tokens: 0,
  today_cache_creation_tokens: 0,
  today_cache_read_tokens: 0,
  today_tokens: 0,
  today_cost: 0,
  today_actual_cost: 0,
  average_duration_ms: 0,
  uptime: 0,
  rpm: 0,
  tpm: 0
})

describe('admin DashboardView', () => {
  beforeEach(() => {
    setActivePinia(createPinia())

    getSnapshotV2.mockReset()
    getUserUsageTrend.mockReset()
    getUserSpendingRanking.mockReset()
    getUserBreakdown.mockReset()
    routerPush.mockReset()

    getSnapshotV2.mockResolvedValue({
      stats: createDashboardStats(),
      trend: [],
      models: []
    })
    getUserUsageTrend.mockResolvedValue({
      trend: [],
      start_date: '',
      end_date: '',
      granularity: 'hour'
    })
    getUserSpendingRanking.mockResolvedValue({
      ranking: [],
      total_actual_cost: 0,
      total_requests: 0,
      total_tokens: 0,
      start_date: '',
      end_date: ''
    })
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  it('switches metrics and ignores a stale tokens response', async () => {
    let resolveTokens!: (value: any) => void
    getUserUsageTrend.mockImplementationOnce(() => new Promise(resolve => { resolveTokens = resolve }))
    getUserUsageTrend.mockResolvedValueOnce({ trend: [{ date: '2026-01-01', user_id: 2, username: 'spender', email: '', requests: 1, tokens: 10, cost: 5, actual_cost: 5 }] })
    const wrapper = mount(DashboardView, {
      global: { stubs: {
        AppLayout: { template: '<div><slot /></div>' }, LoadingSpinner: true,
        Icon: true, DateRangePicker: true, Select: true, ModelDistributionChart: true,
        TokenUsageTrend: true
      } }
    })
    await flushPromises()
    expect(getUserUsageTrend).toHaveBeenCalledWith(expect.objectContaining({ metric: 'tokens', limit: 12 }))
    await wrapper.findAll('button').find(button => button.text() === 'admin.dashboard.actualSpending')!.trigger('click')
    expect(getUserUsageTrend).toHaveBeenCalledWith(expect.objectContaining({ metric: 'actual_cost', limit: 12 }))
    await flushPromises()
    await vi.dynamicImportSettled()
    const chart = wrapper.findComponent({ name: 'Line' })
    expect(chart.props('data').datasets[0].data).toEqual([5])
    expect(chart.props('options').scales.y.ticks.callback(5)).toBe('$5.00')
    resolveTokens({ trend: [{ date: '2026-01-01', user_id: 1, username: 'tokens', email: '', requests: 1, tokens: 100, cost: 1, actual_cost: 1 }] })
    await flushPromises()
    expect(chart.props('data').datasets[0].data).toEqual([5])
  })

  const mountDashboard = (stubModelChart = true) => mount(DashboardView, {
    global: {
      stubs: {
        AppLayout: { template: '<div><slot /></div>' },
        LoadingSpinner: true,
        Icon: true,
        DateRangePicker: true,
        Select: true,
        ModelDistributionChart: stubModelChart,
        TokenUsageTrend: true,
        Line: true
      }
    }
  })

  it('uses one exact rolling 24-hour range for every default dashboard request', async () => {
    vi.useFakeTimers()
    const now = new Date('2026-08-20T14:45:25.123Z')
    vi.setSystemTime(now)

    const wrapper = mountDashboard()
    await flushPromises()
    await vi.dynamicImportSettled()

    const expectedRange = {
      start_time: new Date(now.getTime() - 24 * 60 * 60 * 1000).toISOString(),
      end_time: now.toISOString()
    }
    const requests = [
      getSnapshotV2.mock.calls[0][0],
      getUserUsageTrend.mock.calls[0][0],
      getUserSpendingRanking.mock.calls[0][0]
    ]

    expect(getSnapshotV2).toHaveBeenCalledTimes(1)
    expect(getUserUsageTrend).toHaveBeenCalledTimes(1)
    expect(getUserSpendingRanking).toHaveBeenCalledTimes(1)
    for (const request of requests) {
      expect(request).toEqual(expect.objectContaining(expectedRange))
      expect(request.start_date).toBeUndefined()
      expect(request.end_date).toBeUndefined()
    }
    expect(getSnapshotV2).toHaveBeenCalledWith(expect.objectContaining({
      granularity: 'hour'
    }))

    wrapper.findComponent({ name: 'ModelDistributionChart' }).vm.$emit('ranking-click', {
      user_id: 42
    })
    expect(routerPush).toHaveBeenCalledWith({
      path: '/admin/usage',
      query: { user_id: '42' }
    })
  })

  it('keeps the expanded model aligned with rolling, today and same-day refresh snapshots', async () => {
    vi.useFakeTimers()
    const now = new Date('2026-08-20T14:45:25.123Z')
    vi.setSystemTime(now)
    const model = 'model-a'
    const models = [{ model, requests: 10, total_tokens: 1000, actual_cost: 1620 }]
    getSnapshotV2.mockResolvedValueOnce({
      stats: createDashboardStats(), trend: [], models: [{ ...models[0], actual_cost: 6500 }]
    })
    getSnapshotV2.mockResolvedValue({ stats: createDashboardStats(), trend: [], models })
    const breakdown = (actual_cost: number) => ({
      users: [{ user_id: 1, email: 'test@example.com', requests: 4, total_tokens: 420, actual_cost, cost: actual_cost * 4 }]
    })
    getUserBreakdown
      .mockResolvedValueOnce(breakdown(5400))
      .mockResolvedValueOnce(breakdown(920.5))
      .mockResolvedValueOnce(breakdown(923.45))

    const wrapper = mountDashboard(false)
    await flushPromises()
    await vi.dynamicImportSettled()
    expect(getUserBreakdown).not.toHaveBeenCalled()
    await wrapper.get('td[title="model-a"]').trigger('click')
    await flushPromises()
    const initial = getUserBreakdown.mock.calls[0][0]
    expect(initial).toMatchObject({
      model, model_source: 'requested',
      start_time: '2026-08-19T14:45:25.123Z', end_time: now.toISOString()
    })
    expect(initial.start_date).toBeUndefined()
    expect(initial.end_date).toBeUndefined()
    expect(wrapper.text()).toContain('$5.40K')

    wrapper.findComponent({ name: 'DateRangePicker' }).vm.$emit('change', {
      startDate: '2026-08-20', endDate: '2026-08-20', preset: 'today'
    })
    await flushPromises()
    const today = getUserBreakdown.mock.calls[1][0]
    expect(today).toMatchObject({ model, start_date: '2026-08-20', end_date: '2026-08-20' })
    expect(today.start_time).toBeUndefined()
    expect(today.end_time).toBeUndefined()
    expect(wrapper.text()).not.toContain('$5.40K')
    expect(wrapper.text()).toContain('$920.50')

    await wrapper.findAll('button').find(button => button.text() === 'common.refresh')!.trigger('click')
    await flushPromises()
    expect(getUserBreakdown).toHaveBeenCalledTimes(3)
    expect(getUserBreakdown).toHaveBeenLastCalledWith(today)
    expect(wrapper.text()).not.toContain('$920.50')
    expect(wrapper.text()).toContain('$923.45')
  })

  it('keeps calendar-day semantics for non-rolling dashboard ranges', async () => {
    vi.useFakeTimers()
    vi.setSystemTime(new Date('2026-08-20T14:45:25.123Z'))

    const wrapper = mountDashboard()
    await flushPromises()
    await vi.dynamicImportSettled()
    getSnapshotV2.mockClear()
    getUserUsageTrend.mockClear()
    getUserSpendingRanking.mockClear()

    wrapper.findComponent({ name: 'DateRangePicker' }).vm.$emit('change', {
      startDate: '2026-08-01',
      endDate: '2026-08-07',
      preset: '7days'
    })
    await flushPromises()

    const expectedRange = {
      start_date: '2026-08-01',
      end_date: '2026-08-07'
    }
    const requests = [
      getSnapshotV2.mock.calls[0][0],
      getUserUsageTrend.mock.calls[0][0],
      getUserSpendingRanking.mock.calls[0][0]
    ]
    for (const request of requests) {
      expect(request).toEqual(expect.objectContaining(expectedRange))
      expect(request.start_time).toBeUndefined()
      expect(request.end_time).toBeUndefined()
    }
    expect(getSnapshotV2).toHaveBeenCalledWith(expect.objectContaining({
      granularity: 'day'
    }))

    wrapper.findComponent({ name: 'ModelDistributionChart' }).vm.$emit('ranking-click', {
      user_id: 42
    })
    expect(routerPush).toHaveBeenCalledWith({
      path: '/admin/usage',
      query: {
        user_id: '42',
        start_date: '2026-08-01',
        end_date: '2026-08-07'
      }
    })
  })
})
