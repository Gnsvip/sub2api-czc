<template>
  <AppLayout>
    <div class="mb-4 flex justify-end">
      <div class="inline-flex items-center gap-0.5 rounded-xl border border-gray-200 bg-white p-1 shadow-sm dark:border-dark-600 dark:bg-dark-800">
        <button
          v-for="d in DAYS_OPTIONS"
          :key="d"
          type="button"
          class="btn btn-sm h-9 whitespace-nowrap px-2 sm:px-3"
          :class="days === d
            ? 'bg-primary-600 text-white'
            : 'btn-ghost'"
          :aria-pressed="days === d"
          @click="days = d"
        >
          {{ d }}{{ t('payment.admin.daySuffix') }}
        </button>
        <span class="mx-1 h-5 w-px bg-gray-200 dark:bg-dark-600" aria-hidden="true"></span>
        <button
          type="button"
          class="btn btn-ghost h-9 w-9 rounded-lg p-0"
          :title="amountToggleLabel"
          :aria-label="amountToggleLabel"
          @click="toggleAllAmounts"
        >
          <Icon :name="allHidden ? 'eyeOff' : 'eye'" size="md" aria-hidden="true" />
        </button>
        <button
          type="button"
          class="btn btn-ghost h-9 w-9 rounded-lg p-0"
          :disabled="loading"
          :title="t('common.refresh')"
          :aria-label="t('common.refresh')"
          @click="loadDashboard"
        >
          <Icon name="refresh" size="md" :class="loading ? 'animate-spin' : ''" aria-hidden="true" />
        </button>
      </div>
    </div>

    <div class="space-y-6">
      <!-- Dashboard Content -->
      <div v-if="loading" class="flex items-center justify-center py-12">
        <LoadingSpinner />
      </div>
      <template v-else-if="stats">
        <OrderStatsCards
          v-model:today-hidden="hidden.today"
          v-model:total-hidden="hidden.total"
          v-model:average-hidden="hidden.average"
          :stats="stats"
        />
        <DailyRevenueChart
          v-model:revenue-hidden="hidden.daily"
          :data="stats.daily_series || []"
          :loading="loading"
        />
        <div class="grid grid-cols-1 gap-6 lg:grid-cols-2">
          <div class="card p-4">
            <h3 class="mb-4 text-sm font-semibold text-gray-900 dark:text-white">
              <DashboardAmountToggle v-model:masked="hidden.methods" :label="t('payment.admin.paymentDistribution')" />
            </h3>
            <div v-if="!stats.payment_methods?.length" class="flex h-32 items-center justify-center text-sm text-gray-500 dark:text-gray-400">{{ t('payment.admin.noData') }}</div>
            <div v-else class="space-y-3">
              <div v-for="method in stats.payment_methods" :key="method.type" class="flex items-center justify-between">
                <div class="flex items-center gap-2">
                  <span :class="['inline-block h-3 w-3 rounded-full', methodColor(method.type)]"></span>
                  <span class="text-sm text-gray-700 dark:text-gray-300">{{ t('payment.methods.' + method.type, method.type) }}</span>
                </div>
                <div class="space-y-1 text-right">
                  <span v-for="[currency, amount] in sortedAmounts(method.amount)" :key="currency" class="block text-sm font-medium text-gray-900 dark:text-white">
                    {{ hidden.methods ? '••••••' : formatMoney(currency, amount) }}
                  </span>
                  <span class="ml-2 text-xs text-gray-500 dark:text-gray-400">({{ method.count }})</span>
                </div>
              </div>
            </div>
          </div>
          <div class="card p-4">
            <h3 class="mb-4 text-sm font-semibold text-gray-900 dark:text-white">
              <DashboardAmountToggle v-model:masked="hidden.ranking" :label="t('payment.admin.topUsers')" />
            </h3>
            <div v-if="!hasTopUsers(stats.top_users)" class="flex h-32 items-center justify-center text-sm text-gray-500 dark:text-gray-400">{{ t('payment.admin.noData') }}</div>
            <div v-else class="space-y-2">
              <div v-for="[currency, users] in sortedTopUsers(stats.top_users)" :key="currency" class="space-y-2">
                <p class="text-xs font-semibold text-gray-500 dark:text-gray-400">{{ currency }}</p>
                <div v-for="(user, idx) in users" :key="user.user_id" class="flex items-center justify-between rounded-lg px-3 py-2 hover:bg-gray-50 dark:hover:bg-dark-700">
                  <div class="flex items-center gap-3">
                    <span :class="['flex h-6 w-6 items-center justify-center rounded-full text-xs font-bold', rankClass(idx)]">{{ idx + 1 }}</span>
                    <span class="text-sm text-gray-700 dark:text-gray-300">{{ user.email }}</span>
                  </div>
                  <span class="text-sm font-medium text-gray-900 dark:text-white">
                    {{ hidden.ranking ? '••••••' : formatMoney(currency, user.amount) }}
                  </span>
                </div>
              </div>
            </div>
          </div>
        </div>
      </template>
    </div>
  </AppLayout>
</template>

<script setup lang="ts">
import { computed, ref, watch, onMounted } from 'vue'
import { useLocalStorage } from '@vueuse/core'
import { useI18n } from 'vue-i18n'
import { useAppStore } from '@/stores/app'
import { useAuthStore } from '@/stores/auth'
import { adminPaymentAPI } from '@/api/admin/payment'
import { extractI18nErrorMessage } from '@/utils/apiError'
import type { CurrencyAmounts, DashboardStats, TopUserPaymentStats } from '@/types/payment'
import AppLayout from '@/components/layout/AppLayout.vue'
import LoadingSpinner from '@/components/common/LoadingSpinner.vue'
import Icon from '@/components/icons/Icon.vue'
import OrderStatsCards from '@/components/admin/payment/OrderStatsCards.vue'
import DailyRevenueChart from '@/components/admin/payment/DailyRevenueChart.vue'
import DashboardAmountToggle from '@/components/admin/payment/DashboardAmountToggle.vue'

const { t } = useI18n()
const appStore = useAppStore()

const DAYS_OPTIONS = [7, 30, 90] as const
const days = ref<number>(30)
const loading = ref(false)
const stats = ref<DashboardStats | null>(null)

// Keep only display preferences, never payment amounts. Revealing a field in
// another tab must not unmask a dashboard being shared on-screen.
const amountSections = ['today', 'total', 'average', 'daily', 'methods', 'ranking'] as const
type AmountPreferences = Record<typeof amountSections[number], boolean>
const hidden = useLocalStorage<AmountPreferences>(
  `admin-payment-hidden:${useAuthStore().user?.id}`,
  { today: false, total: false, average: false, daily: false, methods: false, ranking: false },
  { mergeDefaults: true, writeDefaults: false, listenToStorageChanges: false }
)
const allHidden = computed(() => amountSections.every(section => hidden.value[section]))
const amountToggleLabel = computed(() => t(allHidden.value ? 'payment.admin.showAllAmounts' : 'payment.admin.hideAllAmounts'))

function toggleAllAmounts() {
  const mask = !allHidden.value
  for (const section of amountSections) hidden.value[section] = mask
}

function methodColor(type: string): string {
  const c: Record<string, string> = {
    alipay: 'bg-blue-500', wxpay: 'bg-green-500',
    alipay_direct: 'bg-blue-400', wxpay_direct: 'bg-green-400',
    stripe: 'bg-purple-500',
  }
  return c[type] || 'bg-gray-400'
}

function rankClass(idx: number): string {
  if (idx === 0) return 'bg-yellow-100 text-yellow-700 dark:bg-yellow-900/30 dark:text-yellow-400'
  if (idx === 1) return 'bg-gray-200 text-gray-600 dark:bg-gray-700 dark:text-gray-300'
  if (idx === 2) return 'bg-amber-100 text-amber-700 dark:bg-amber-900/30 dark:text-amber-400'
  return 'bg-gray-100 text-gray-500 dark:bg-dark-700 dark:text-gray-400'
}

function sortedAmounts(amounts: CurrencyAmounts): [string, number][] {
  return Object.entries(amounts).sort(([left], [right]) => left.localeCompare(right))
}

function sortedTopUsers(usersByCurrency: Record<string, TopUserPaymentStats[]>): [string, TopUserPaymentStats[]][] {
  return Object.entries(usersByCurrency).sort(([left], [right]) => left.localeCompare(right))
}

function hasTopUsers(usersByCurrency: Record<string, TopUserPaymentStats[]>): boolean {
  return Object.values(usersByCurrency).some(users => users.length > 0)
}

function formatMoney(currency: string, amount: number): string {
  return new Intl.NumberFormat(undefined, { style: 'currency', currency }).format(amount)
}

async function loadDashboard() {
  loading.value = true
  try {
    const res = await adminPaymentAPI.getDashboard(days.value)
    stats.value = res.data
  } catch (err: unknown) {
    appStore.showError(extractI18nErrorMessage(err, t, 'payment.errors', t('common.error')))
  } finally {
    loading.value = false
  }
}

watch(days, () => loadDashboard())
onMounted(() => loadDashboard())
</script>
