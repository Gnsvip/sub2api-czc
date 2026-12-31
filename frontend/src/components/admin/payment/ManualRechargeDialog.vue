<template>
  <BaseDialog
    show
    :title="t(review ? 'payment.admin.manual.confirmTitle' : 'payment.admin.manual.title')"
    :close-on-escape="!submitting" :show-close-button="!submitting"
    @close="close"
  >
    <div class="space-y-4 text-sm text-gray-700 dark:text-gray-200">
      <div>
        <div class="mb-1 flex flex-wrap justify-between gap-1">
          <label for="manual-recipient" class="font-medium">{{ t('payment.admin.manual.recipient') }}</label>
          <span v-if="selected" class="text-xs text-gray-500 dark:text-gray-400">
            {{ t('payment.admin.manual.balance', { amount: usd(selected.balance) }) }}
          </span>
        </div>
        <div v-if="selected" class="flex items-center gap-2 rounded-xl border border-gray-200 p-3 dark:border-dark-600">
          <div class="min-w-0 flex-1 break-all" aria-live="polite">
            <strong>{{ selected.username || selected.email }}</strong> · #{{ selected.id }}
            <div v-if="selected.username" class="text-xs text-gray-500 dark:text-gray-400">{{ selected.email }}</div>
          </div>
          <button v-if="!review" type="button" class="shrink-0 font-medium text-primary-600 dark:text-primary-400" @click="changeUser">
            {{ t('payment.admin.manual.change') }}
          </button>
        </div>
        <div v-else class="relative">
          <Icon name="search" size="sm" class="pointer-events-none absolute left-3 top-3 text-gray-400" />
          <input
            id="manual-recipient" ref="searchInput" v-model="search" type="search" class="input pl-9"
            role="combobox" aria-controls="manual-users" aria-autocomplete="list"
            :aria-expanded="matches.length > 0"
            :aria-activedescendant="matches.length ? 'manual-user-' + focused : undefined"
            :placeholder="t('payment.admin.manual.search')" autocomplete="off" autocapitalize="off" spellcheck="false"
            @keydown.down.prevent="moveFocus(1)" @keydown.up.prevent="moveFocus(-1)" @keydown.enter.prevent="selectUser(matches[focused])"
            @keydown.esc="clearSearch"
          />
          <ul v-show="matches.length" id="manual-users" role="listbox" :aria-label="t('payment.admin.manual.recipient')"
            class="mt-1 max-h-48 overflow-y-auto rounded-xl border border-gray-200 dark:border-dark-600">
            <li v-for="(candidate, index) in matches" :id="'manual-user-' + index" :key="candidate.id"
              role="option" :aria-selected="index === focused" class="flex cursor-pointer items-center justify-between gap-2 px-3 py-2"
              :class="{ 'bg-primary-50 dark:bg-primary-900/30': index === focused }"
              @mouseenter="focused = index" @click="selectUser(candidate)">
              <div class="min-w-0 break-all">
                <strong>{{ candidate.username || candidate.email }}</strong> · #{{ candidate.id }}
                <div v-if="candidate.username" class="text-xs text-gray-500 dark:text-gray-400">{{ candidate.email }}</div>
              </div>
              <span class="shrink-0 text-xs">{{ usd(candidate.balance) }}</span>
            </li>
          </ul>
          <p v-if="search.trim() && !matches.length" role="status" class="mt-1 text-xs text-gray-500 dark:text-gray-400">
            {{ searching ? t('common.loading') : searchError || t('payment.admin.manual.noMatches') }}
          </p>
        </div>
      </div>

      <template v-if="!review">
        <div class="grid grid-cols-1 gap-3 sm:grid-cols-2">
          <label class="font-medium">
            {{ t('payment.admin.manual.amount') }}
            <input id="manual-amount" ref="amountInput" v-model="amount" type="text" inputmode="decimal"
              autocomplete="off" placeholder="0.00" class="input mt-1" :aria-invalid="!!amount && !validAmount" />
          </label>
          <label class="font-medium">
            {{ t('payment.orders.paymentMethod') }}
            <select id="manual-method" v-model="method" class="input mt-1">
              <option v-for="type in methods" :key="type" :value="type">{{ t('payment.methods.' + type) }}</option>
            </select>
          </label>
        </div>
        <p v-if="amount && !validAmount" class="text-xs text-red-600 dark:text-red-400">{{ t('payment.admin.manual.invalidAmount') }}</p>
        <label class="block font-medium">
          {{ t('payment.admin.manual.optionalTrade') }}
          <input id="manual-trade" v-model="trade" type="text" class="input mt-1" autocomplete="off" spellcheck="false"
            :placeholder="t(method === 'bank_transfer' ? 'payment.admin.manual.bankHint' : 'payment.admin.manual.tradeHint')"
            :aria-invalid="!validTrade" />
        </label>
        <p v-if="trade && !validTrade" class="text-xs text-red-600 dark:text-red-400">{{ t('payment.admin.manual.invalidTrade') }}</p>
      </template>
      <dl v-else class="space-y-2">
        <div class="flex justify-between gap-4"><dt>{{ t('payment.orders.paymentMethod') }}</dt><dd>{{ t('payment.methods.' + method) }}</dd></div>
        <div v-if="trade.trim()" class="flex justify-between gap-4"><dt class="shrink-0">{{ t('payment.admin.manual.tradeNo') }}</dt><dd class="break-all text-right font-mono">{{ trade.trim() }}</dd></div>
      </dl>
      <p v-if="!trade.trim()" :class="review
        ? 'rounded-lg bg-amber-50 p-3 text-amber-800 dark:bg-amber-900/20 dark:text-amber-300'
        : 'text-xs text-gray-500 dark:text-gray-400'">
        {{ t('payment.admin.manual.noReference') }}
      </p>

      <div aria-live="polite" class="rounded-xl bg-gray-50 p-4 dark:bg-dark-700">
        <dl v-if="quote" class="space-y-2 tabular-nums">
          <div class="flex justify-between gap-4"><dt>{{ t('payment.orders.baseAmount') }}</dt><dd>{{ money(quote.base_amount) }}</dd></div>
          <div v-if="quote.pay_base !== quote.base_amount" class="flex justify-between gap-4">
            <dt>{{ t('payment.admin.manual.discounted') }}</dt><dd>{{ money(quote.pay_base) }}</dd>
          </div>
          <div class="flex justify-between gap-4"><dt>{{ t('payment.orders.fee') }} · {{ quote.fee_rate }}%</dt><dd>{{ money(quote.fee_amount) }}</dd></div>
          <div class="flex justify-between gap-4 border-t border-gray-200 pt-2 font-semibold dark:border-dark-600">
            <dt>{{ t('payment.admin.manual.received') }}</dt><dd>{{ money(quote.pay_amount) }}</dd>
          </div>
          <div v-if="quote.bonus_amount > 0" class="flex justify-between gap-4">
            <dt>{{ t('payment.orders.bonusAmount') }}</dt><dd class="text-emerald-600 dark:text-emerald-400">+{{ usd(quote.bonus_amount) }}</dd>
          </div>
          <div class="flex items-center justify-between gap-4 font-semibold">
            <dt>{{ t('payment.admin.manual.total') }}</dt><dd class="text-xl text-primary-700 dark:text-primary-400">{{ usd(quote.amount) }}</dd>
          </div>
          <div v-if="review && selected" class="flex flex-wrap justify-between gap-1 text-xs text-gray-500 dark:text-gray-400">
            <dt>{{ t('payment.admin.manual.balanceChange') }}</dt>
            <dd>{{ usd(selected.balance) }} → {{ usd(selected.balance + quote.amount) }}</dd>
          </div>
        </dl>
        <div v-else-if="quoteError" role="alert" class="flex items-center justify-between gap-3 text-red-600 dark:text-red-400">
          {{ quoteError }}
          <button type="button" class="shrink-0 underline" @click="refreshQuote++">{{ t('common.refresh') }}</button>
        </div>
        <p v-else class="text-gray-500 dark:text-gray-400">{{ t(quoteInput ? 'common.loading' : 'payment.admin.manual.preview') }}</p>
      </div>
      <label v-if="review" class="flex items-start gap-2">
        <input v-model="received" type="checkbox" :disabled="submitting" class="mt-0.5 rounded border-gray-300 text-primary-600" />
        {{ t('payment.admin.manual.receiptCheck') }}
      </label>
      <p v-if="submitError" role="alert" class="text-red-600 dark:text-red-400">{{ submitError }}</p>
    </div>
    <template #footer>
      <div class="flex flex-wrap items-center justify-end gap-2">
        <span class="mr-auto text-xs text-gray-500 dark:text-gray-400">{{ t('payment.admin.manual.noCharge') }}</span>
        <button type="button" class="btn btn-secondary" :disabled="submitting" @click="review ? edit() : close()">
          {{ t(review ? 'common.back' : 'common.cancel') }}
        </button>
        <button v-if="!review" type="button" class="btn btn-primary" :disabled="!canReview" @click="startReview">
          {{ t('payment.admin.manual.review') }}
        </button>
        <button v-else type="button" class="btn btn-primary" :disabled="!canReview || !received || submitting" @click="submit">
          {{ t(submitting ? 'common.processing' : 'payment.admin.manual.submit') }}
        </button>
      </div>
    </template>
  </BaseDialog>
</template>

<script setup lang="ts">
import { computed, nextTick, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { list as listUsers } from '@/api/admin/users'
import { adminPaymentAPI, type ManualRechargeQuote, type ManualRechargeRequest } from '@/api/admin/payment'
import BaseDialog from '@/components/common/BaseDialog.vue'
import Icon from '@/components/icons/Icon.vue'
import { currencySymbol } from '@/components/payment/currency'
import { useAppStore } from '@/stores/app'
import type { AdminUser } from '@/types'
import { extractApiErrorCode, extractI18nErrorMessage } from '@/utils/apiError'

type Recipient = Pick<AdminUser, 'id' | 'username' | 'email' | 'status' | 'balance'>
const props = defineProps<{ user?: Recipient }>()
const emit = defineEmits<{ close: []; created: [] }>()
const { t } = useI18n()
const appStore = useAppStore()
const selected = ref<Recipient | null>(props.user ?? null)
const searchInput = ref<HTMLInputElement>()
const amountInput = ref<HTMLInputElement>()
const search = ref('')
const searching = ref(false)
const searchError = ref('')
const matches = ref<Recipient[]>([])
const focused = ref(0)
const amount = ref('')
const methods = ['alipay', 'wxpay', 'bank_transfer'] as const
const method = ref<ManualRechargeRequest['payment_type']>('alipay')
const trade = ref('')
const quote = ref<ManualRechargeQuote>()
const quoteError = ref('')
const refreshQuote = ref(0)
const review = ref(false)
const received = ref(false)
const submitting = ref(false)
const submitError = ref('')
// Keep keys for this dialog only, including retries after returning to edit.
// A new dialog can intentionally record another payment of the same amount.
const submissionKeys = new Map<string, string>()

const usd = (value: number) => currencySymbol('USD') + value.toFixed(2)
const money = (value: number) => currencySymbol(quote.value?.currency) + value.toFixed(2)
const errorText = (error: unknown) => extractI18nErrorMessage(error, t, 'payment.errors', t('common.error'))
const validAmount = computed(() => /^\d+(\.\d{1,2})?$/.test(amount.value.trim()) && Number(amount.value) > 0 && Number.isFinite(Number(amount.value)))
const validTrade = computed(() => {
  const value = trade.value.trim()
  return Array.from(value).length <= 128 && !/[\s\p{C}]/u.test(value)
})
const quoteInput = computed<ManualRechargeRequest | null>(() => {
  if (!validAmount.value || selected.value?.status !== 'active') return null
  return { user_id: selected.value.id, amount: Number(amount.value), payment_type: method.value }
})
const canReview = computed(() => !!quote.value?.quote_id && !!quoteInput.value && validTrade.value)

onMounted(() => nextTick(() => (selected.value ? amountInput : searchInput).value?.focus()))

// Invalidate immediately, including while the next query is still being debounced.
watch(search, (value, _, cleanup) => {
  matches.value = []
  searchError.value = ''
  focused.value = 0
  const query = value.trim()
  searching.value = !!query
  if (!query) return
  const controller = new AbortController()
  const { signal } = controller
  const timer = setTimeout(async () => {
    try {
      const result = await listUsers(1, 10, {
        search: query, identity_only: true, status: 'active', include_subscriptions: false
      }, { signal })
      if (!signal.aborted) matches.value = result.items.filter(user => user.status === 'active')
    } catch (err) {
      if (!signal.aborted) searchError.value = errorText(err)
    } finally {
      if (!signal.aborted) searching.value = false
    }
  }, 250)
  cleanup(() => { clearTimeout(timer); controller.abort() })
}, { flush: 'sync' })

function clearSearch(event: KeyboardEvent) {
  if (!search.value) return
  event.stopPropagation()
  event.preventDefault()
  search.value = ''
}

function moveFocus(step: number) {
  const count = matches.value.length
  if (!count) return
  focused.value = (focused.value + step + count) % count
  document.getElementById('manual-user-' + focused.value)?.scrollIntoView?.({ block: 'nearest' })
}

function selectUser(user?: Recipient) {
  if (!user) return
  selected.value = user
  search.value = ''
  void nextTick(() => amountInput.value?.focus())
}

function changeUser() {
  selected.value = null
  trade.value = ''
  void nextTick(() => searchInput.value?.focus())
}

watch([quoteInput, refreshQuote], ([input], _, cleanup) => {
  quote.value = undefined
  quoteError.value = ''
  submitError.value = ''
  if (!input) return
  const controller = new AbortController()
  const { signal } = controller
  const timer = setTimeout(async () => {
    try {
      const { data } = await adminPaymentAPI.quoteManualRecharge(input, signal)
      if (signal.aborted) return
      if (!data.quote_id || data.user_id !== input.user_id || data.payment_type !== input.payment_type || data.base_amount !== input.amount) {
        quoteError.value = t('payment.admin.manual.invalidQuote')
        return
      }
      quote.value = data
    } catch (err) {
      if (!signal.aborted) quoteError.value = errorText(err)
    }
  }, 250)
  cleanup(() => { clearTimeout(timer); controller.abort() })
}, { flush: 'sync' })

function startReview() {
  if (!canReview.value || review.value) return
  review.value = true
  received.value = false
  submitError.value = ''
}

function edit() {
  if (submitting.value) return
  review.value = false
  received.value = false
  submitError.value = ''
}

function close() {
  if (!submitting.value) emit('close')
}

async function submit() {
  if (!review.value || !canReview.value || !quoteInput.value || !quote.value || !received.value || submitting.value) return
  submitting.value = true
  submitError.value = ''
  try {
    const request = {
      ...quoteInput.value, payment_trade_no: trade.value.trim(), quote_id: quote.value.quote_id
    }
    const fingerprint = JSON.stringify(request)
    let key = submissionKeys.get(fingerprint)
    if (!key) {
      key = 'manual-recharge-' + (globalThis.crypto?.randomUUID?.() ?? Date.now() + '-' + Math.random().toString(36).slice(2))
      submissionKeys.set(fingerprint, key)
    }
    const { data } = await adminPaymentAPI.createManualRecharge(request, key)
    if (data.status === 'COMPLETED') {
      appStore.showSuccess(t('payment.admin.manual.completed', { id: data.out_trade_no || data.id, amount: usd(data.amount) }))
    } else {
      appStore.showError(t('payment.admin.manual.uncredited', { id: data.id }))
    }
    emit('created')
    emit('close')
  } catch (err) {
    const reason = extractApiErrorCode(err)
    if (reason === 'QUOTE_CHANGED' || reason === 'DUPLICATE_TRADE_NO') {
      review.value = false
      received.value = false
      if (reason === 'QUOTE_CHANGED') refreshQuote.value++
    }
    submitError.value = errorText(err)
  } finally {
    submitting.value = false
  }
}
</script>
