<template>
  <AppLayout>
    <div class="mx-auto grid min-w-0 gap-4" :class="activeShop ? 'redeem-with-shop max-w-[1520px]' : 'max-w-2xl'">
      <div class="min-w-0 space-y-4">
        <div class="card flex items-center justify-between gap-3 bg-gradient-to-br from-primary-50 to-white p-5 dark:from-primary-900/30 dark:to-dark-800">
          <div>
            <p class="text-sm text-gray-500 dark:text-dark-300">{{ t('redeem.currentBalance') }}</p>
            <p class="mt-1 text-3xl font-semibold text-primary-700 dark:text-primary-300">${{ user?.balance?.toFixed(2) || '0.00' }}</p>
          </div>
          <div class="text-right text-sm">
            <p class="text-gray-500 dark:text-dark-300">{{ t('redeem.concurrency') }}</p>
            <p class="mt-1 font-medium">{{ user?.concurrency || 0 }} {{ t('redeem.requests') }}</p>
          </div>
        </div>

        <!-- Redeem Form -->
        <div class="card">
          <div class="p-6">
            <form @submit.prevent="handleRedeem" class="space-y-5">
              <div>
                <label for="code" class="input-label">
                  {{ t('redeem.redeemCodeLabel') }}
                </label>
                <div class="relative mt-1">
                  <div class="pointer-events-none absolute inset-y-0 left-0 flex items-center pl-4">
                    <Icon name="gift" size="md" class="text-gray-400 dark:text-dark-500" />
                  </div>
                  <input
                    id="code"
                    v-model="redeemCode"
                    type="text"
                    required
                    :placeholder="t('redeem.redeemCodePlaceholder')"
                    :disabled="submitting"
                    class="input py-3 pl-12 text-lg"
                  />
                </div>
                <p class="input-hint">
                  {{ t('redeem.redeemCodeHint') }}
                </p>
              </div>

              <button
                type="submit"
                :disabled="!redeemCode || submitting"
                class="btn btn-primary w-full py-3"
              >
                <svg
                  v-if="submitting"
                  class="-ml-1 mr-2 h-5 w-5 animate-spin"
                  fill="none"
                  viewBox="0 0 24 24"
                >
                  <circle
                    class="opacity-25"
                    cx="12"
                    cy="12"
                    r="10"
                    stroke="currentColor"
                    stroke-width="4"
                  ></circle>
                  <path
                    class="opacity-75"
                    fill="currentColor"
                    d="M4 12a8 8 0 018-8V0C5.373 0 0 5.373 0 12h4zm2 5.291A7.962 7.962 0 014 12H0c0 3.042 1.135 5.824 3 7.938l3-2.647z"
                  ></path>
                </svg>
                <Icon v-else name="checkCircle" size="md" class="mr-2" />
                {{ submitting ? t('redeem.redeeming') : t('redeem.redeemButton') }}
              </button>
            </form>
          </div>
        </div>

        <!-- Success Message -->
        <transition name="fade">
          <div
            v-if="redeemResult"
            class="card border-emerald-200 bg-emerald-50 dark:border-emerald-800/50 dark:bg-emerald-900/20"
          >
            <div class="p-6">
              <div class="flex items-start gap-4">
                <div
                  class="flex h-10 w-10 flex-shrink-0 items-center justify-center rounded-xl bg-emerald-100 dark:bg-emerald-900/30"
                >
                  <Icon name="checkCircle" size="md" class="text-emerald-600 dark:text-emerald-400" />
                </div>
                <div class="flex-1">
                  <h3 class="text-sm font-semibold text-emerald-800 dark:text-emerald-300">
                    {{ t('redeem.redeemSuccess') }}
                  </h3>
                  <div class="mt-2 text-sm text-emerald-700 dark:text-emerald-400">
                    <p>{{ redeemResult.message }}</p>
                    <div class="mt-3 space-y-1">
                      <p v-if="redeemResult.type === 'balance'" class="font-medium">
                        {{ t('redeem.added') }}: ${{ redeemResult.value.toFixed(2) }}
                      </p>
                      <p v-else-if="redeemResult.type === 'concurrency'" class="font-medium">
                        {{ t('redeem.added') }}: {{ redeemResult.value }}
                        {{ t('redeem.concurrentRequests') }}
                      </p>
                      <p v-else-if="redeemResult.type === 'subscription'" class="font-medium">
                        {{ t('redeem.subscriptionAssigned') }}
                        <span v-if="redeemResult.group_name"> - {{ redeemResult.group_name }}</span>
                        <span v-if="redeemResult.validity_days">
                          ({{
                            t('redeem.subscriptionDays', { days: redeemResult.validity_days })
                          }})</span
                        >
                      </p>
                      <p v-if="redeemResult.new_balance !== undefined">
                        {{ t('redeem.newBalance') }}:
                        <span class="font-semibold">${{ redeemResult.new_balance.toFixed(2) }}</span>
                      </p>
                      <p v-if="redeemResult.new_concurrency !== undefined">
                        {{ t('redeem.newConcurrency') }}:
                        <span class="font-semibold"
                          >{{ redeemResult.new_concurrency }} {{ t('redeem.requests') }}</span
                        >
                      </p>
                    </div>
                  </div>
                </div>
              </div>
            </div>
          </div>
        </transition>

        <!-- Error Message -->
        <transition name="fade">
          <div
            v-if="errorMessage"
            class="card border-red-200 bg-red-50 dark:border-red-800/50 dark:bg-red-900/20"
          >
            <div class="p-6">
              <div class="flex items-start gap-4">
                <div
                  class="flex h-10 w-10 flex-shrink-0 items-center justify-center rounded-xl bg-red-100 dark:bg-red-900/30"
                >
                  <Icon
                    name="exclamationCircle"
                    size="md"
                    class="text-red-600 dark:text-red-400"
                  />
                </div>
                <div class="flex-1">
                  <h3 class="text-sm font-semibold text-red-800 dark:text-red-300">
                    {{ t('redeem.redeemFailed') }}
                  </h3>
                  <p class="mt-2 text-sm text-red-700 dark:text-red-400">
                    {{ errorMessage }}
                  </p>
                </div>
              </div>
            </div>
          </div>
        </transition>

        <details class="card p-5 text-sm text-gray-600 dark:text-dark-300">
          <summary class="cursor-pointer font-medium">{{ t('redeem.aboutCodes') }}</summary>
          <ul class="mt-3 list-inside list-disc space-y-2">
            <li>{{ t('redeem.codeRule1') }}</li>
            <li>{{ t('redeem.codeRule2') }}</li>
            <li>{{ t('redeem.codeRule3') }} {{ contactInfo }}</li>
            <li>{{ t('redeem.codeRule4') }}</li>
          </ul>
        </details>
      </div>
      <section v-if="activeShop" class="card redeem-shop min-w-0 overflow-hidden" :aria-label="t('redeem.shops')">
        <div class="flex flex-wrap items-center justify-between gap-1 border-b px-3 dark:border-dark-700">
          <div class="flex flex-wrap gap-3" role="group" :aria-label="t('redeem.shops')">
            <button v-for="shop in shops" :key="shop.id" type="button" :aria-pressed="shop.id === activeShop.id"
              :title="shop.label" class="flex h-12 items-center gap-2 border-b-2 px-1 text-sm font-medium"
              :class="shop.id === activeShop.id ? 'border-primary-500 text-primary-600 dark:text-primary-300' : 'border-transparent text-gray-500 dark:text-dark-300'"
              @click="selectedShop = shop.id">
              {{ t('redeem.' + shop.kind) }}
              <span class="hidden rounded bg-gray-100 px-1.5 py-0.5 text-xs font-normal dark:bg-dark-700 sm:inline">
                {{ t(shop.kind === 'liandong' ? 'redeem.wechat' : 'redeem.lowFee') }}
              </span>
            </button>
          </div>
          <div class="ml-auto flex items-center">
            <button type="button" class="btn-ghost btn-icon" :title="t('redeem.reloadShop')" :aria-label="t('redeem.reloadShop')" @click="reload++"><Icon name="refresh" /></button>
            <a v-if="!activeShop.hide_open_button" :href="activeShop.url" target="_blank" rel="noopener noreferrer"
              :title="t('redeem.openShop')" :aria-label="t('redeem.openShop')" class="btn-ghost btn-icon"><Icon name="externalLink" /></a>
          </div>
        </div>
        <iframe :key="activeShop.id + ':' + reload" :src="activeShop.url" :title="activeShop.label"
          referrerpolicy="no-referrer" class="block h-[clamp(480px,70vh,840px)] w-full border-0 bg-white" />
      </section>

      <!-- Recent Activity -->
      <section class="card flex min-w-0 flex-col overflow-hidden" :aria-label="t('redeem.recentActivity')">
        <div class="border-b border-gray-100 px-5 py-3 dark:border-dark-700">
          <h2 class="text-base font-semibold text-gray-900 dark:text-white">
            {{ t('redeem.recentActivity') }}
          </h2>
        </div>
        <div class="activity-scroll px-4 py-2">
          <!-- Loading State -->
          <div v-if="loadingHistory" class="flex items-center justify-center py-8">
            <svg class="h-6 w-6 animate-spin text-primary-500" fill="none" viewBox="0 0 24 24">
              <circle
                class="opacity-25"
                cx="12"
                cy="12"
                r="10"
                stroke="currentColor"
                stroke-width="4"
              ></circle>
              <path
                class="opacity-75"
                fill="currentColor"
                d="M4 12a8 8 0 018-8V0C5.373 0 0 5.373 0 12h4zm2 5.291A7.962 7.962 0 014 12H0c0 3.042 1.135 5.824 3 7.938l3-2.647z"
              ></path>
            </svg>
          </div>

          <!-- History List -->
          <div v-else-if="history.length > 0" class="divide-y divide-gray-100 dark:divide-dark-700">
            <div
              v-for="item in history"
              :key="item.id"
              class="flex items-center justify-between gap-3 py-3 [overflow-wrap:anywhere]"
            >
              <div class="flex min-w-0 items-center gap-3">
                <div
                  :class="[
                    'flex h-9 w-9 shrink-0 items-center justify-center rounded-xl',
                    isBalanceType(item.type)
                      ? item.value >= 0
                        ? 'bg-emerald-100 dark:bg-emerald-900/30'
                        : 'bg-red-100 dark:bg-red-900/30'
                      : isSubscriptionType(item.type)
                        ? 'bg-purple-100 dark:bg-purple-900/30'
                        : item.value >= 0
                          ? 'bg-blue-100 dark:bg-blue-900/30'
                          : 'bg-orange-100 dark:bg-orange-900/30'
                  ]"
                >
                  <!-- 余额类型图标 -->
                  <Icon
                    v-if="isBalanceType(item.type)"
                    name="dollar"
                    size="md"
                    :class="
                      item.value >= 0
                        ? 'text-emerald-600 dark:text-emerald-400'
                        : 'text-red-600 dark:text-red-400'
                    "
                  />
                  <!-- 订阅类型图标 -->
                  <Icon
                    v-else-if="isSubscriptionType(item.type)"
                    name="badge"
                    size="md"
                    class="text-purple-600 dark:text-purple-400"
                  />
                  <!-- 并发类型图标 -->
                  <Icon
                    v-else
                    name="bolt"
                    size="md"
                    :class="
                      item.value >= 0
                        ? 'text-blue-600 dark:text-blue-400'
                        : 'text-orange-600 dark:text-orange-400'
                    "
                  />
                </div>
                <div>
                  <p class="text-sm font-medium text-gray-900 dark:text-white">
                    {{ getHistoryItemTitle(item) }}
                  </p>
                  <p class="text-xs text-gray-500 dark:text-dark-400">
                    {{ formatDateTime(item.used_at) }}
                  </p>
                </div>
              </div>
              <div class="min-w-0 max-w-[46%] text-right">
                <p
                  :class="[
                    'text-sm font-semibold',
                    isBalanceType(item.type)
                      ? item.value >= 0
                        ? 'text-emerald-600 dark:text-emerald-400'
                        : 'text-red-600 dark:text-red-400'
                      : isSubscriptionType(item.type)
                        ? 'text-purple-600 dark:text-purple-400'
                        : item.value >= 0
                          ? 'text-blue-600 dark:text-blue-400'
                          : 'text-orange-600 dark:text-orange-400'
                  ]"
                >
                  {{ formatHistoryValue(item) }}
                </p>
                <p
                  v-if="!isAdminAdjustment(item.type)"
                  class="font-mono text-xs text-gray-400 dark:text-dark-500"
                >
                  {{ item.code.slice(0, 8) }}...
                </p>
                <p v-else class="text-xs text-gray-400 dark:text-dark-500">
                  {{ t('redeem.adminAdjustment') }}
                </p>
                <!-- Display notes for admin adjustments -->
                <p
                  v-if="item.notes"
                  class="mt-1 text-xs text-gray-500 dark:text-dark-400 italic max-w-[200px] truncate"
                  :title="item.notes"
                >
                  {{ item.notes }}
                </p>
              </div>
            </div>
          </div>

          <!-- Empty State -->
          <div v-else class="empty-state h-full py-4">
            <div
              class="mb-2 flex h-11 w-11 items-center justify-center rounded-xl bg-gray-100 dark:bg-dark-800"
            >
              <Icon name="clock" size="xl" class="text-gray-400 dark:text-dark-500" />
            </div>
            <p class="text-sm text-gray-500 dark:text-dark-400">
              {{ t('redeem.historyWillAppear') }}
            </p>
          </div>
        </div>
        <div class="flex flex-wrap items-center gap-2 border-t border-gray-100 px-4 py-2.5 text-xs dark:border-dark-700">
          <span>{{ t('common.total') }}: {{ historyTotal }} {{ t('pagination.results') }}</span>
          <label class="mr-auto flex items-center gap-1">
            {{ t('pagination.perPage') }}
            <select
              v-model="historyPageSize"
              class="rounded-lg border border-gray-200 bg-transparent px-1 py-1.5 dark:border-dark-600 dark:bg-dark-800"
              :disabled="loadingHistory || submitting"
              @change="fetchHistory(1)"
            >
              <option v-for="size in [20, 50, 100]" :key="size" :value="size">{{ size }}</option>
            </select>
          </label>
          <button
            class="btn btn-secondary px-2 py-1.5 text-xs"
            :disabled="loadingHistory || submitting || historyPage <= 1"
            @click="fetchHistory(historyPage - 1)"
          >{{ t('pagination.previous') }}</button>
          <button
            class="btn btn-secondary px-2 py-1.5 text-xs"
            :disabled="loadingHistory || submitting || historyPage * historyPageSize >= historyTotal"
            @click="fetchHistory(historyPage + 1)"
          >{{ t('pagination.next') }}</button>
        </div>
      </section>
    </div>
  </AppLayout>
</template>

<script setup lang="ts">
import { ref, computed, onMounted, watch } from 'vue'
import { getLocale } from '@/i18n'
import { useI18n } from 'vue-i18n'
import { useAuthStore } from '@/stores/auth'
import { useAppStore } from '@/stores/app'
import { useSubscriptionStore } from '@/stores/subscriptions'
import { redeemAPI, authAPI, type RedeemHistoryItem } from '@/api'
import { redeemShops } from '@/utils/redeemShops'
import AppLayout from '@/components/layout/AppLayout.vue'
import Icon from '@/components/icons/Icon.vue'
import { formatDateTime } from '@/utils/format'
import { extractApiErrorMessage } from '@/utils/apiError'

const { t } = useI18n()
const authStore = useAuthStore()
const appStore = useAppStore()
const subscriptionStore = useSubscriptionStore()

const selectedShop = ref('')
const reload = ref(0)
const shops = computed(() => redeemShops(appStore.cachedPublicSettings?.custom_menu_items ?? []))
const activeShop = computed(() => shops.value.find(item => item.id === selectedShop.value) ?? shops.value[0])
const user = computed(() => authStore.user)

const redeemCode = ref('')
const submitting = ref(false)
const redeemResult = ref<{
  message: string
  type: string
  value: number
  new_balance?: number
  new_concurrency?: number
  group_name?: string
  validity_days?: number
} | null>(null)
const errorMessage = ref('')

// History data
const history = ref<RedeemHistoryItem[]>([])
const loadingHistory = ref(false)
const historyPage = ref(1)
const historyPageSize = ref(20)
const historyTotal = ref(0)
let historyRequest = 0
let loadedHistoryPageSize = 20
const contactInfo = ref('')

// Helper functions for history display
const isBalanceType = (type: string) => {
  return type === 'balance' || type === 'admin_balance'
}

const isSubscriptionType = (type: string) => {
  return type === 'subscription'
}

const isAdminAdjustment = (type: string) => {
  return type === 'admin_balance' || type === 'admin_concurrency'
}

const getHistoryItemTitle = (item: RedeemHistoryItem) => {
  if (item.type === 'balance') {
    return t('redeem.balanceAddedRedeem')
  } else if (item.type === 'admin_balance') {
    return item.value >= 0 ? t('redeem.balanceAddedAdmin') : t('redeem.balanceDeductedAdmin')
  } else if (item.type === 'concurrency') {
    return t('redeem.concurrencyAddedRedeem')
  } else if (item.type === 'admin_concurrency') {
    return item.value >= 0 ? t('redeem.concurrencyAddedAdmin') : t('redeem.concurrencyReducedAdmin')
  } else if (item.type === 'subscription') {
    return t('redeem.subscriptionAssigned')
  }
  return t('common.unknown')
}

const formatHistoryValue = (item: RedeemHistoryItem) => {
  if (isBalanceType(item.type)) {
    const sign = item.value >= 0 ? '+' : ''
    return `${sign}$${item.value.toFixed(2)}`
  } else if (isSubscriptionType(item.type)) {
    // 订阅类型显示有效天数和分组名称
    const days = item.validity_days || Math.round(item.value)
    const groupName = item.group?.name || ''
    return groupName ? `${days}${t('redeem.days')} - ${groupName}` : `${days}${t('redeem.days')}`
  } else {
    const sign = item.value >= 0 ? '+' : ''
    return `${sign}${item.value} ${t('redeem.requests')}`
  }
}

const fetchHistory = async (page = 1, background = false) => {
  const request = ++historyRequest
  const pageSize = historyPageSize.value
  if (!background) loadingHistory.value = true
  try {
    const result = await redeemAPI.getHistory(page, pageSize)
    if (request !== historyRequest) return
    history.value = result.items
    historyTotal.value = result.total
    historyPage.value = page
    historyPageSize.value = pageSize
    loadedHistoryPageSize = pageSize
  } catch (error) {
    if (request !== historyRequest) return
    historyPageSize.value = loadedHistoryPageSize
    appStore.showError(t('redeem.historyLoadFailed'))
    console.error('Failed to fetch history:', error)
  } finally {
    if (request === historyRequest) loadingHistory.value = false
  }
}

const handleRedeem = async () => {
  if (!redeemCode.value.trim()) {
    appStore.showError(t('redeem.pleaseEnterCode'))
    return
  }

  submitting.value = true
  errorMessage.value = ''
  redeemResult.value = null

  try {
    const result = await redeemAPI.redeem(redeemCode.value.trim())

    redeemResult.value = result

    // Refresh user data to get updated balance/concurrency
    try {
      await authStore.refreshUser()
    } catch (error) {
      console.error('Failed to refresh user after redeem:', error)
      appStore.showWarning(t('redeem.userRefreshFailed'))
    }

    // If subscription type, immediately refresh subscription status
    if (result.type === 'subscription') {
      try {
        await subscriptionStore.fetchActiveSubscriptions(true) // force refresh
      } catch (error) {
        console.error('Failed to refresh subscriptions after redeem:', error)
        appStore.showWarning(t('redeem.subscriptionRefreshFailed'))
      }
    }

    // Clear the input
    redeemCode.value = ''

    // Refresh history
    await fetchHistory()

    // Show success toast
    appStore.showSuccess(t('redeem.codeRedeemSuccess'))
  } catch (error: any) {
    errorMessage.value = extractApiErrorMessage(error, t('redeem.failedToRedeem'))

    appStore.showError(t('redeem.redeemFailed'))
  } finally {
    submitting.value = false
  }
}

watch(getLocale, () => { void fetchHistory(historyPage.value, true) })

onMounted(async () => {
  fetchHistory()
  try {
    const settings = await authAPI.getPublicSettings()
    contactInfo.value = settings.contact_info || ''
  } catch (error) {
    console.error('Failed to load contact info:', error)
  }
})
</script>

<style scoped>
/* The shop spans the form and activity rows. In a single column it stays
   directly after the form, even when there are many pages of history. */
@media (min-width: 1280px) {
  .redeem-with-shop {
    grid-template-columns: minmax(360px, 35%) minmax(0, 1fr);
    grid-template-rows: max-content 1fr;
    min-height: clamp(720px, calc(100dvh - 144px), 900px);
    column-gap: 20px;
  }
  .redeem-shop {
    grid-area: 1 / 2 / 3 / 3;
    display: flex;
    flex-direction: column;
  }
  .redeem-shop iframe {
    flex: 1;
    height: 0;
  }
  .redeem-with-shop .activity-scroll {
    contain: size;
    min-height: 150px;
    flex: 1;
    overflow-y: auto;
  }
}

.fade-enter-active,
.fade-leave-active {
  transition: all 0.3s ease;
}

.fade-enter-from,
.fade-leave-to {
  opacity: 0;
  transform: translateY(-8px);
}
</style>
