<template>
  <section class="overflow-hidden rounded-2xl border border-gray-200 bg-white dark:border-dark-600 dark:bg-dark-800">
    <div class="flex items-center justify-between gap-3 bg-primary-50 px-4 py-3 dark:bg-primary-900/20">
      <div class="flex min-w-0 items-center gap-2 font-semibold text-primary-800 dark:text-primary-300">
        <Icon name="document" size="md" class="shrink-0" />
        <span class="truncate">{{ appStore.siteName }}</span>
      </div>
      <OrderStatusBadge :status="order.status" class="shrink-0" />
    </div>
    <div class="space-y-4 p-4">
      <div>
        <div class="mb-1 flex items-center justify-between gap-2">
          <span class="text-xs text-gray-500 dark:text-gray-400">{{ t('payment.orders.content') }}</span>
          <slot name="edit" />
        </div>
        <h4 class="break-words text-lg font-semibold text-gray-900 dark:text-white">{{ content }}</h4>
      </div>
      <div class="flex flex-wrap items-center justify-between gap-2">
        <span class="text-sm text-gray-500 dark:text-gray-400">{{ amountLabel }}</span>
        <strong class="text-xl tabular-nums text-primary-700 dark:text-primary-400">{{ amount }}</strong>
      </div>
      <dl class="space-y-2.5 border-t border-dashed border-gray-200 pt-4 text-sm dark:border-dark-600">
        <div v-for="[key, value] in fields" :key="key" class="flex items-baseline justify-between gap-4">
          <dt class="shrink-0 text-gray-500 dark:text-gray-400">{{ key }}</dt>
          <dd class="min-w-0 text-right text-gray-900 [overflow-wrap:anywhere] dark:text-gray-100">{{ value }}</dd>
        </div>
      </dl>
    </div>
    <div class="flex flex-wrap items-center justify-end gap-2 border-t border-gray-100 px-4 py-3 dark:border-dark-600">
      <button type="button" class="btn btn-secondary btn-sm" @click="preview(false)">
        <Icon name="eye" size="sm" />{{ t('payment.orders.preview') }}
      </button>
      <button type="button" class="btn btn-primary btn-sm" @click="download">
        <Icon name="download" size="sm" />{{ t('payment.orders.saveImage') }}
      </button>
    </div>
  </section>

  <BaseDialog
    :show="!!imageURL" :title="t('payment.orders.preview')" :z-index="70" @close="closePreview"
  >
    <img v-if="imageURL" :src="imageURL" :alt="t('payment.admin.orderDetail')"
      class="mx-auto block h-auto max-h-[55vh] max-w-full rounded-xl border border-gray-200 object-contain dark:border-dark-600" />
    <label class="mt-4 flex items-center gap-2 text-sm text-gray-700 dark:text-gray-200">
      <input type="checkbox" :checked="showNumber" class="rounded border-gray-300 text-primary-600"
        @change="preview(!showNumber)" />
      {{ t('payment.orders.fullNumber') }}
    </label>
    <p class="mt-2 text-xs text-gray-500 dark:text-gray-400">{{ t('payment.orders.imageHint') }}</p>
    <template #footer>
      <div class="flex flex-wrap justify-end gap-2">
        <button v-if="canCopy" type="button" class="btn btn-secondary" @click="copyImage">
          <Icon name="copy" size="sm" />{{ t('payment.orders.copyImage') }}
        </button>
        <a v-if="imageURL" class="btn btn-primary" :href="imageURL" download="order.png">
          <Icon name="download" size="sm" />{{ t('payment.orders.saveImage') }}
        </a>
      </div>
    </template>
  </BaseDialog>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useAppStore } from '@/stores'
import type { PaymentOrder } from '@/types/payment'
import BaseDialog from '@/components/common/BaseDialog.vue'
import Icon from '@/components/icons/Icon.vue'
import OrderStatusBadge from './OrderStatusBadge.vue'
import { currencySymbol, normalizePaymentCurrency } from './currency'
import { drawOrderImage, maskedOrderNumber } from './orderImage'
import { DEFAULT_ORDER_CONTENT, formatOrderDateTime } from './orderUtils'

const props = defineProps<{ order: PaymentOrder }>()
const { t } = useI18n()
const appStore = useAppStore()
const imageURL = ref('')
const showNumber = ref(false)
let imageCanvas: HTMLCanvasElement | null = null
const canCopy = typeof ClipboardItem !== 'undefined' && typeof navigator.clipboard?.write === 'function'

const content = computed(() => props.order.order_content || DEFAULT_ORDER_CONTENT)
const amountLabel = computed(() => t(props.order.paid_at || props.order.completed_at || props.order.status === 'COMPLETED'
  ? 'payment.orders.payAmount' : 'payment.admin.orderAmount'))
const amount = computed(() => {
  const currency = normalizePaymentCurrency(props.order.currency)
  const symbol = currencySymbol(currency)
  return symbol + props.order.pay_amount.toFixed(2) + (symbol === currency ? '' : ' ' + currency)
})
const number = computed(() => props.order.out_trade_no || '#' + props.order.id)

function orderFields(orderNumber: string): [string, string][] {
  const o = props.order
  const rows: [string, string][] = [[t('payment.orders.orderNo'), orderNumber]]
  if (o.order_type === 'subscription') {
    rows.push([t('payment.orders.orderType'), o.subscription_days
      ? t('payment.orders.subscriptionDays', { days: o.subscription_days }) : t('payment.admin.subscriptionOrder')])
  } else {
    rows.push([t('payment.orders.orderType'), t('payment.admin.balanceOrder')])
    rows.push([t(o.completed_at || o.status === 'COMPLETED' ? 'payment.orders.creditedAmount' : 'payment.orders.credit'),
      currencySymbol('USD') + o.amount.toFixed(2)])
    if (o.bonus_amount) rows.push([t('payment.orders.bonusAmount'), currencySymbol('USD') + o.bonus_amount.toFixed(2)])
  }
  rows.push([t('payment.orders.paymentMethod'), t('payment.methods.' + o.payment_type, o.payment_type)])
  if (o.fee_amount != null) {
    rows.push([t('payment.orders.fee'), currencySymbol(o.currency) + o.fee_amount.toFixed(2) + ' (' + o.fee_rate + '%)'])
  }
  rows.push([t('payment.orders.orderTime'), formatOrderDateTime(o.created_at)])
  if (o.paid_at) rows.push([t('payment.admin.paidAt'), formatOrderDateTime(o.paid_at)])
  if (o.refund_amount) rows.push([t('payment.admin.refundAmount'), currencySymbol('USD') + o.refund_amount.toFixed(2)])
  return rows
}
const fields = computed(() => orderFields(number.value))

function makeImage(full: boolean) {
  return drawOrderImage({
    site: appStore.siteName,
    title: t('payment.admin.orderDetail'),
    status: t('payment.status.' + props.order.status.toLowerCase(), props.order.status),
    contentLabel: t('payment.orders.content'),
    content: content.value,
    amountLabel: amountLabel.value,
    amount: amount.value,
    fields: orderFields(full ? number.value : maskedOrderNumber(number.value)),
  })
}

function closePreview() {
  imageCanvas = null
  imageURL.value = ''
  showNumber.value = false
}

watch(() => props.order, closePreview)

function preview(full: boolean) {
  try {
    const canvas = makeImage(full)
    imageURL.value = canvas.toDataURL('image/png')
    imageCanvas = canvas
    showNumber.value = full
  } catch {
    closePreview()
    appStore.showError(t('payment.orders.imageError'))
  }
}

function download() {
  try {
    const link = document.createElement('a')
    link.href = makeImage(false).toDataURL('image/png')
    link.download = 'order.png'
    link.click()
  } catch {
    appStore.showError(t('payment.orders.imageError'))
  }
}

async function copyImage() {
  const canvas = imageCanvas
  if (!canvas || !canCopy) return
  try {
    const png = new Promise<Blob>((resolve, reject) => {
      canvas.toBlob(blob => blob ? resolve(blob) : reject(new Error('PNG unavailable')), 'image/png')
    })
    await navigator.clipboard.write([new ClipboardItem({ 'image/png': png })])
    appStore.showSuccess(t('common.copied'))
  } catch {
    appStore.showError(t('payment.orders.copyError'))
  }
}
</script>
