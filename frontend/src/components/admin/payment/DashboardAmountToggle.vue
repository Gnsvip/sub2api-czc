<template>
  <button
    type="button"
    class="group block max-w-full rounded text-left focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-primary-500"
    :title="action"
    @click="masked = !masked"
  >
    <span class="-my-1 flex min-h-6 items-center gap-1.5">
      {{ label }}
      <Icon
        :name="masked ? 'eyeOff' : 'eye'"
        size="sm"
        aria-hidden="true"
        class="shrink-0 text-gray-400 transition-colors group-hover:text-primary-600 dark:group-hover:text-primary-400"
      />
      <span class="sr-only">{{ action }}</span>
    </span>
    <span
      v-for="[currency, amount] in rows"
      :key="currency"
      class="block break-words text-base font-bold text-gray-900 dark:text-white sm:text-xl"
    >
      {{ masked ? '••••••' : formatMoney(currency, amount) }}
    </span>
  </button>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'
import type { CurrencyAmounts } from '@/types/payment'

const { t } = useI18n()
const masked = defineModel<boolean>('masked', { required: true })
const props = defineProps<{ label: string; amounts?: CurrencyAmounts }>()
const action = computed(() => t(masked.value ? 'payment.admin.showAmount' : 'payment.admin.hideAmount'))
const rows = computed(() => props.amounts
  ? Object.entries(props.amounts).sort(([left], [right]) => left.localeCompare(right))
  : [])

function formatMoney(currency: string, amount: number): string {
  return new Intl.NumberFormat(undefined, { style: 'currency', currency }).format(amount)
}
</script>
