<template>
  <DataTable :columns="columns" :data="orders" :loading="loading">
    <template #cell-id="{ value }">
      <span class="font-mono text-sm">#{{ value }}</span>
    </template>
    <template #cell-out_trade_no="{ value }">
      <span class="text-sm text-gray-900 dark:text-white">{{ value }}</span>
    </template>
    <template v-if="showUser" #cell-user_email="{ value, row }">
      <div class="text-sm">
        <span class="text-gray-900 dark:text-white">{{ value || row.user_name || '#' + row.user_id }}</span>
        <span v-if="row.user_notes" class="ml-1 text-xs text-gray-400">({{ row.user_notes }})</span>
      </div>
    </template>
    <template #cell-pay_amount="{ value, row }">
      <div class="text-sm">
        <span class="font-medium text-gray-900 dark:text-white">{{ paymentAmountSymbol(row) }}{{ value.toFixed(2) }}</span>
        <span v-if="row.fee_amount != null" class="ml-1 text-xs text-gray-500 dark:text-gray-400">
          ({{ t('payment.orders.fee') }} {{ paymentAmountSymbol(row) }}{{ row.fee_amount.toFixed(2) }} · {{ row.fee_rate }}%)
        </span>
        <span v-else-if="row.fee_rate > 0" class="ml-1 text-xs text-gray-400" :title="t('payment.orders.fee') + ': ' + row.fee_rate + '%'">
          ({{ t('payment.orders.fee') }} {{ row.fee_rate }}%)
        </span>
        <div v-if="isManualOrder(row) || row.amount !== row.pay_amount || (row.bonus_amount ?? 0) > 0" class="text-xs text-gray-500">
          {{ t(row.status === 'COMPLETED' || row.completed_at ? 'payment.orders.creditedAmount' : 'payment.orders.credit') }}: {{ creditedAmountSymbol }}{{ row.amount.toFixed(2) }}
          <span v-if="(row.bonus_amount ?? 0) > 0" class="ml-1 text-amber-600 dark:text-amber-400">
            ({{ t('payment.orders.bonusIncluded', { amount: creditedAmountSymbol + (row.bonus_amount ?? 0).toFixed(2) }) }})
          </span>
        </div>
      </div>
    </template>
    <template #cell-payment_type="{ value, row }">
      <span class="text-sm text-gray-700 dark:text-gray-300">{{ t('payment.methods.' + value, value) }}</span>
      <div v-if="showUser && isManualOrder(row)" class="text-xs font-medium text-primary-600 dark:text-primary-400">
        {{ t('payment.admin.manual.title') }}
      </div>
    </template>
    <template #cell-status="{ value }">
      <OrderStatusBadge :status="value" />
    </template>
    <template #cell-order_content="{ value, row }">
      <button
        type="button"
        class="inline-flex max-w-48 items-center gap-1 text-sm font-medium text-primary-700 hover:underline dark:text-primary-400"
        :title="value || DEFAULT_ORDER_CONTENT"
        :aria-label="t('payment.orders.viewDetail', { id: row.id, name: value || DEFAULT_ORDER_CONTENT })"
        @click="emit('detail', row)"
      >
        <span class="truncate">{{ value || DEFAULT_ORDER_CONTENT }}</span>
        <Icon name="chevronRight" size="xs" class="shrink-0" />
      </button>
    </template>
    <template #cell-created_at="{ value }">
      <span class="text-xs text-gray-500 dark:text-gray-400">{{ formatDate(value) }}</span>
    </template>
    <template #cell-actions="{ row }">
      <slot name="actions" :row="row" />
    </template>
  </DataTable>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { PaymentOrder } from '@/types/payment'
import type { Column } from '@/components/common/types'
import DataTable from '@/components/common/DataTable.vue'
import Icon from '@/components/icons/Icon.vue'
import { DEFAULT_ORDER_CONTENT, isManualOrder } from './orderUtils'
import OrderStatusBadge from '@/components/payment/OrderStatusBadge.vue'
import { currencySymbol } from '@/components/payment/currency'

const { t } = useI18n()
const emit = defineEmits<{ detail: [order: PaymentOrder] }>()

const props = defineProps<{
  orders: PaymentOrder[]
  loading: boolean
  showUser?: boolean
}>()

function formatDate(dateStr: string) { return new Date(dateStr).toLocaleString() }

const creditedAmountSymbol = currencySymbol('USD')

function paymentAmountSymbol(order: PaymentOrder): string {
  return currencySymbol(order.currency)
}

const columns = computed((): Column[] => {
  const cols: Column[] = [
    { key: 'id', label: t('payment.orders.orderId') },
    { key: 'out_trade_no', label: t('payment.orders.orderNo') },
  ]
  if (props.showUser) {
    cols.push({ key: 'user_email', label: t('payment.admin.colUser') })
  }
  cols.push(
    { key: 'pay_amount', label: t('payment.orders.payAmount') },
    { key: 'payment_type', label: t('payment.orders.paymentMethod') },
    { key: 'status', label: t('payment.orders.status') },
    { key: 'order_content', label: t('payment.admin.orderDetail') },
    { key: 'created_at', label: t('payment.orders.orderTime') },
    { key: 'actions', label: t('common.actions') },
  )
  return cols
})
</script>
