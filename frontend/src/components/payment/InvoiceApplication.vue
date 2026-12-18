<template>
  <form class="space-y-4 text-sm text-gray-800 dark:text-gray-100" @submit.prevent="submit">
    <section class="rounded-xl border border-primary-100 bg-primary-50/60 p-4 dark:border-primary-800/60 dark:bg-primary-950/20">
      <div class="flex flex-wrap items-start justify-between gap-3">
        <div>
          <h4 class="font-semibold">{{ t('payment.invoice.rules') }}</h4>
          <p class="mt-1 font-medium text-primary-700 dark:text-primary-300">
            {{ t('payment.invoice.threshold', { min: balance.minimum_fen / 100 }) }}
          </p>
          <p class="mt-1">{{ t('payment.invoice.feeRule') }}</p>
        </div>
        <div class="sm:text-right">
          <p class="text-xs text-gray-500 dark:text-gray-400">{{ t('payment.invoice.available') }}</p>
          <strong class="text-xl tabular-nums">{{ invoiceMoney(balance.available_fen) }}</strong>
        </div>
      </div>
      <p class="mt-2 text-gray-600 dark:text-gray-300">
        {{ t('payment.invoice.calculation', { paid: invoiceMoney(balance.paid_fen), reserved: invoiceMoney(balance.reserved_fen) }) }}
      </p>
      <p v-if="shortfall > 0" class="mt-1 text-amber-700 dark:text-amber-400">
        {{ t('payment.invoice.shortfall', { amount: invoiceMoney(shortfall) }) }}
      </p>
    </section>

    <fieldset class="space-y-4" :disabled="saving">
      <div class="grid gap-4 sm:grid-cols-2">
        <div>
          <label for="invoice-amount" class="input-label">{{ t('payment.invoice.amount') }}</label>
          <div class="relative">
            <span class="absolute left-3 top-1/2 -translate-y-1/2 text-gray-500">¥</span>
            <input
              id="invoice-amount" v-model.trim="amount" type="text" inputmode="decimal" required
              maxlength="16" class="input pl-7 pr-20" :placeholder="t('payment.invoice.enterAmount')"
            />
            <button
              type="button" class="absolute right-3 top-1/2 -translate-y-1/2 text-xs font-medium text-primary-600 disabled:opacity-50 dark:text-primary-400"
              :disabled="shortfall > 0" @click="amount = (balance.available_fen / 100).toFixed(2)"
            >{{ t('payment.invoice.fillAll') }}</button>
          </div>
          <p v-if="validAmount" class="mt-1 font-medium text-primary-700 dark:text-primary-300">
            {{ t('payment.invoice.extraFee') }} {{ invoiceMoney(feeFen) }}
          </p>
          <p v-if="amount && !validAmount" role="alert" class="mt-1 text-xs text-red-500">{{ t('payment.invoice.amountHint') }}</p>
        </div>
        <label>
          <span class="input-label">{{ t('payment.invoice.email') }}</span>
          <input v-model.trim="form.email" type="email" required maxlength="254" class="input" autocomplete="email" :placeholder="t('payment.invoice.enterEmail')" />
        </label>
      </div>

      <div class="grid gap-4 sm:grid-cols-2">
        <fieldset>
          <legend class="input-label">{{ t('payment.invoice.buyer') }}</legend>
          <div class="flex flex-wrap gap-2">
            <button
              v-for="buyer in buyers" :key="buyer" type="button" class="btn btn-sm"
              :class="form.buyer_type === buyer ? 'btn-primary' : 'btn-secondary'"
              :aria-pressed="form.buyer_type === buyer" @click="setBuyer(buyer)"
            >{{ t('payment.invoice.' + buyer) }}</button>
          </div>
        </fieldset>
        <fieldset>
          <legend class="input-label">{{ t('payment.invoice.type') }}</legend>
          <div class="flex flex-wrap gap-2">
            <button
              v-for="type in types" :key="type" type="button" class="btn btn-sm"
              :class="form.invoice_type === type ? 'btn-primary' : 'btn-secondary'"
              :aria-pressed="form.invoice_type === type" :disabled="type === 'special' && !company"
              @click="form.invoice_type = type"
            >{{ t('payment.invoice.' + type) }}</button>
          </div>
        </fieldset>
      </div>
      <div class="grid gap-4" :class="{ 'sm:grid-cols-2': company }">
        <InvoiceTitleInput
          :key="form.buyer_type" v-model="form.title" v-model:tax-id="form.tax_id"
          :buyer-type="form.buyer_type" :history="titles" :failed="titlesFailed"
        />
        <label v-if="company">
          <span class="input-label">{{ t('payment.invoice.tax') }}</span>
          <input v-model.trim="form.tax_id" class="input uppercase" required maxlength="32" pattern="[a-zA-Z0-9]{15,32}" :placeholder="t('payment.invoice.enterTax')" />
          <span v-if="form.tax_id && !validTax" class="mt-1 block text-xs text-red-500">{{ t('payment.invoice.taxHint') }}</span>
        </label>
      </div>

      <div>
        <div class="mb-1.5 flex flex-wrap items-center gap-x-3 gap-y-1">
          <label for="invoice-remark" class="font-medium">{{ t('payment.invoice.remark') }}</label>
          <button type="button" class="font-medium text-primary-600 hover:underline dark:text-primary-400" @click="preview = true">
            {{ t('payment.invoice.preview') }}
          </button>
        </div>
        <textarea id="invoice-remark" v-model="form.remark" rows="2" maxlength="300" class="input resize-y" :placeholder="t('payment.invoice.remarkHint')" />
      </div>
      <p class="text-xs text-gray-500 dark:text-gray-400">{{ t('payment.invoice.check') }}</p>
      <button type="submit" class="btn btn-primary w-full" :disabled="!ready || saving">
        {{ saving ? t('common.processing') : t('common.submit') }}
      </button>
    </fieldset>
  </form>
  <BaseDialog :show="preview" :title="t('payment.invoice.previewTitle')" width="extra-wide" :z-index="60" @close="preview = false">
    <a :href="demoURL" target="_blank" rel="noopener noreferrer" class="block cursor-zoom-in">
      <img :src="demoURL" class="mx-auto max-h-[68vh] w-full rounded-lg object-contain" :alt="t('payment.invoice.previewTitle')" />
      <span class="mt-2 block text-center text-sm text-primary-600 dark:text-primary-400">{{ t('payment.invoice.enlarge') }}</span>
    </a>
  </BaseDialog>
</template>

<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { invoiceAPI, invoiceMoney, type InvoiceBalance, type InvoiceDetails, type InvoiceTitle } from '@/api/invoices'
import { useAppStore, useAuthStore } from '@/stores'
import { extractApiErrorCode, extractI18nErrorMessage } from '@/utils/apiError'
import demoURL from '@/assets/invoice-demo.png'
import BaseDialog from '@/components/common/BaseDialog.vue'
import InvoiceTitleInput from './InvoiceTitleInput.vue'

const props = defineProps<{ balance: InvoiceBalance }>()
const emit = defineEmits<{ busy: [value: boolean]; submitted: []; refresh: []; disabled: [] }>()
const { t } = useI18n()
const app = useAppStore()
const auth = useAuthStore()
const preview = ref(false)
const saving = ref(false)
const amount = ref('')
const buyers = ['company', 'personal'] as const
const types = ['ordinary', 'special'] as const
const form = reactive<Omit<InvoiceDetails, 'amount_fen'>>({
  email: auth.user?.email ?? '', buyer_type: 'company', invoice_type: 'ordinary', title: '', tax_id: '', remark: ''
})
const company = computed(() => form.buyer_type === 'company')
const shortfall = computed(() => props.balance.minimum_fen - props.balance.available_fen)
const fen = computed(() => {
  if (!/^\d+(?:\.\d{1,2})?$/.test(amount.value)) return 0
  const [whole, fraction = ''] = amount.value.split('.')
  return Number(whole) * 100 + Number(fraction.padEnd(2, '0'))
})
// 4% of the face amount, rounded to the nearest fen. The server calculates the stored fee.
const feeFen = computed(() => Math.round(fen.value / 25))
const validAmount = computed(() => Number.isSafeInteger(fen.value) &&
  fen.value >= props.balance.minimum_fen && fen.value <= props.balance.available_fen)
const validTax = computed(() => !company.value || /^[a-zA-Z0-9]{15,32}$/.test(form.tax_id))
const ready = computed(() => validAmount.value && validTax.value && !!form.email && !!form.title.trim())

const titles = ref<InvoiceTitle[] | null>(null)
const titlesFailed = ref(false)
async function loadTitles() {
  try {
    const { data } = await invoiceAPI.titles()
    titles.value = data
    titlesFailed.value = false
  } catch (err) {
    if (extractApiErrorCode(err) === 'INVOICE_DISABLED') emit('disabled')
    else titlesFailed.value = true
  }
}
onMounted(loadTitles)

function setBuyer(buyer: InvoiceDetails['buyer_type']) {
  if (buyer === form.buyer_type) return
  form.buyer_type = buyer
  form.title = ''
  form.tax_id = ''
  form.invoice_type = 'ordinary'
}

// Reuse the key on retry if the server saved the request but the response was lost.
let previousPayload = ''
let requestId = ''
async function submit() {
  if (!ready.value || saving.value) return
  saving.value = true
  emit('busy', true)
  try {
    const details = { ...form, title: form.title.trim(), amount_fen: fen.value, tax_id: form.tax_id.toUpperCase(), remark: form.remark.trim() }
    const payload = JSON.stringify(details)
    if (previousPayload !== payload) {
      requestId = crypto.randomUUID?.() ?? Array.from(crypto.getRandomValues(new Uint8Array(16)), n => n.toString(16).padStart(2, '0')).join('')
      previousPayload = payload
    }
    await invoiceAPI.apply({ ...details, request_id: requestId })
    previousPayload = ''
    amount.value = ''
    form.remark = ''
    app.showSuccess(t('payment.invoice.submitted'))
    emit('submitted')
    void loadTitles()
  } catch (err) {
    app.showError(extractI18nErrorMessage(err, t, 'payment.invoice', t('common.error')))
    if (extractApiErrorCode(err) === 'INVOICE_DISABLED') emit('disabled')
    else emit('refresh')
  } finally {
    saving.value = false
    emit('busy', false)
  }
}
</script>
