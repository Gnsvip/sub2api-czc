<template>
  <BaseDialog
    :show="true" :title="t(order ? 'payment.orders.editOne' : 'payment.orders.defaultContent')"
    :z-index="70" :close-on-escape="!saving" :show-close-button="!saving" @close="emit('close')"
  >
    <p v-if="loading" role="status" class="text-sm text-gray-500">{{ t('common.loading') }}</p>
    <form v-else id="order-content-editor" class="space-y-4" @submit.prevent="save">
      <p class="text-sm text-gray-500 dark:text-gray-400">
        {{ order ? t('payment.orders.editHint', { id: order.id }) : t('payment.orders.defaultHint') }}
      </p>
      <label class="block">
        <span class="input-label">{{ t('payment.orders.content') }}</span>
        <input v-model="name" type="text" class="input mt-1 w-full" required maxlength="40"
          autocomplete="off" :disabled="saving" :placeholder="t('payment.orders.custom')" />
      </label>
      <div class="flex flex-wrap gap-2">
        <button v-for="preset in presets" :key="preset" type="button" :disabled="saving"
          class="rounded-lg border px-3 py-2 text-sm transition-colors"
          :class="name.trim() === preset
            ? 'border-primary-500 bg-primary-50 font-medium text-primary-700 dark:bg-primary-900/30 dark:text-primary-300'
            : 'border-gray-200 text-gray-700 hover:border-primary-400 dark:border-dark-600 dark:text-gray-300'"
          :aria-pressed="name.trim() === preset" @click="name = preset">
          {{ preset }}
        </button>
      </div>
    </form>
    <template #footer>
      <div class="flex justify-end gap-2">
        <button class="btn btn-secondary" type="button" :disabled="saving" @click="emit('close')">{{ t('common.cancel') }}</button>
        <button class="btn btn-primary" type="submit" form="order-content-editor"
          :disabled="saving || loading || !name.trim() || name.trim() === initial">
          {{ t(saving ? 'common.processing' : 'common.save') }}
        </button>
      </div>
    </template>
  </BaseDialog>
</template>

<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { adminPaymentAPI } from '@/api/admin/payment'
import BaseDialog from '@/components/common/BaseDialog.vue'
import { DEFAULT_ORDER_CONTENT } from '@/components/payment/orderUtils'
import { useAppStore } from '@/stores/app'
import type { PaymentOrder } from '@/types/payment'
import { extractI18nErrorMessage } from '@/utils/apiError'

const props = defineProps<{ order?: PaymentOrder }>()
const emit = defineEmits<{ close: []; saved: [content: string, id?: number] }>()
const { t } = useI18n()
const appStore = useAppStore()
const presets = [
  DEFAULT_ORDER_CONTENT, 'AI 大模型服务', 'AI 模型调用服务', '大模型 API 服务',
  'AI 算力', 'AI 算力服务', 'Token 充值', '人工智能技术服务', 'API 调用额度', '模型推理服务',
]
const branded = appStore.siteName + ' AI 大模型服务'
if (appStore.siteName && branded.length <= 40) presets.push(branded)
const loading = ref(!props.order)
const saving = ref(false)
const initial = ref(props.order?.order_content || DEFAULT_ORDER_CONTENT)
const name = ref(initial.value)

onMounted(async () => {
  if (props.order) return
  try {
    const { data } = await adminPaymentAPI.getConfig()
    initial.value = data.order_content || DEFAULT_ORDER_CONTENT
    name.value = initial.value
    loading.value = false
  } catch (err) {
    appStore.showError(extractI18nErrorMessage(err, t, 'payment.errors', t('common.error')))
    emit('close')
  }
})

async function save() {
  const value = name.value.trim()
  if (!value || loading.value || saving.value || value === initial.value) return
  saving.value = true
  try {
    if (props.order) {
      const { data } = await adminPaymentAPI.updateOrderContent(props.order.id, initial.value, value)
      emit('saved', data.order_content, props.order.id)
    } else {
      await adminPaymentAPI.updateConfig({ order_content: value })
      emit('saved', value)
    }
    appStore.showSuccess(t('payment.orders.saved'))
  } catch (err) {
    appStore.showError(extractI18nErrorMessage(err, t, 'payment.errors', t('common.error')))
  } finally {
    saving.value = false
  }
}
</script>
