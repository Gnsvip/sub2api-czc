<template>
  <div class="space-y-3 text-sm text-gray-800 dark:text-gray-100">
    <div class="flex flex-wrap items-center gap-2">
      <template v-if="admin">
        <button
          v-for="status in statuses" :key="status" class="btn btn-sm"
          :class="filter === status ? 'btn-primary' : 'btn-secondary'" :aria-pressed="filter === status"
          :disabled="loading || saving" @click="load(1, status)"
        >{{ status ? t('payment.invoice.' + status) : t('common.all') }}</button>
      </template>
      <button class="btn btn-secondary btn-sm ml-auto" :disabled="loading || saving" @click="load(page)">
        <Icon name="refresh" size="sm" :class="{ 'animate-spin': loading }" />{{ t('common.refresh') }}
      </button>
    </div>
    <p v-if="admin" class="input-hint">{{ t('payment.invoice.manual') }}</p>
    <div v-else-if="items.some(item => item.status === 'pending')" role="status" class="break-words rounded-xl bg-primary-50 px-4 py-3 text-primary-800 dark:bg-primary-900/30 dark:text-primary-200">
      <strong>{{ t('payment.invoice.contact') }}</strong>
      <p v-if="app.contactInfo" class="mt-1 whitespace-pre-wrap">{{ app.contactInfo }}</p>
    </div>
    <p v-if="loading" class="py-10 text-center text-gray-500">{{ t('common.loading') }}</p>
    <p v-else-if="failed" role="alert" class="py-10 text-center text-red-500">{{ t('payment.invoice.loadFailed') }}</p>
    <p v-else-if="!items.length" class="py-10 text-center text-gray-500">{{ t('payment.invoice.empty') }}</p>
    <article
      v-for="item in items" :key="item.id"
      class="space-y-3 break-words rounded-xl border border-gray-200 p-4 dark:border-dark-600"
    >
      <header class="flex flex-wrap items-center gap-2">
        <strong class="text-base tabular-nums">{{ invoiceMoney(item.amount_fen) }}</strong>
        <span class="text-xs font-medium text-gray-600 dark:text-gray-300">{{ t('payment.invoice.extraFee') }} {{ invoiceMoney(item.fee_fen) }}</span>
        <span class="badge" :class="badges[item.status]">{{ t('payment.invoice.' + item.status) }}</span>
        <span class="ml-auto text-xs text-gray-500 dark:text-gray-400">#{{ item.id }} · {{ formatOrderDateTime(item.created_at) }}</span>
      </header>
      <dl class="grid gap-x-4 gap-y-2 sm:grid-cols-2">
        <div v-if="admin"><dt>{{ t('payment.invoice.user') }}</dt><dd>#{{ item.user_id }}</dd></div>
        <div><dt>{{ t('payment.invoice.type') }}</dt><dd>{{ t('payment.invoice.' + item.buyer_type) }} · {{ t('payment.invoice.' + item.invoice_type) }}</dd></div>
        <div><dt>{{ t('payment.invoice.title') }}</dt><dd>{{ item.title }}</dd></div>
        <div v-if="item.tax_id"><dt>{{ t('payment.invoice.tax') }}</dt><dd>{{ item.tax_id }}</dd></div>
        <div><dt>{{ t('payment.invoice.email') }}</dt><dd>{{ item.email }}</dd></div>
        <div v-if="item.reviewed_at"><dt>{{ t('payment.invoice.reviewed') }}</dt><dd>{{ formatOrderDateTime(item.reviewed_at) }}</dd></div>
        <div v-if="item.remark" class="sm:col-span-2"><dt>{{ t('payment.invoice.note') }}</dt><dd class="whitespace-pre-wrap">{{ item.remark }}</dd></div>
        <div v-if="item.reply" class="sm:col-span-2"><dt>{{ t('payment.invoice.reply') }}</dt><dd class="whitespace-pre-wrap">{{ item.reply }}</dd></div>
      </dl>
      <div v-if="admin && item.status === 'pending'" class="border-t border-gray-100 pt-3 dark:border-dark-700">
        <form v-if="editing === item.id" class="space-y-2" @submit.prevent="review(item.id)">
          <label>
            <span class="input-label">{{ t(decision === 'issued' ? 'payment.invoice.issueConfirm' : 'payment.invoice.rejectReason') }}</span>
            <textarea v-model.trim="reply" rows="2" class="input" :disabled="saving" :required="decision === 'rejected'" maxlength="300" :placeholder="t('payment.invoice.replyHint')" />
          </label>
          <div class="flex justify-end gap-2">
            <button type="button" class="btn btn-secondary btn-sm" :disabled="saving" @click="editing = null">{{ t('common.cancel') }}</button>
            <button type="submit" class="btn btn-sm" :class="decision === 'issued' ? 'btn-primary' : 'btn-danger'" :disabled="saving || (decision === 'rejected' && !reply)">
              {{ t(decision === 'issued' ? 'payment.invoice.issue' : 'payment.invoice.reject') }}
            </button>
          </div>
        </form>
        <div v-else class="flex flex-wrap justify-end gap-2">
          <button class="btn btn-secondary btn-sm" :disabled="saving" @click="edit(item.id, 'rejected')">{{ t('payment.invoice.reject') }}</button>
          <button class="btn btn-primary btn-sm" :disabled="saving" @click="edit(item.id, 'issued')">{{ t('payment.invoice.issue') }}</button>
        </div>
      </div>
    </article>
    <div v-if="page > 1 || hasMore" class="flex items-center justify-between">
      <button class="btn btn-sm btn-secondary" :disabled="page === 1 || saving || loading" @click="load(page - 1)">{{ t('pagination.previous') }}</button>
      <span>{{ page }}</span>
      <button class="btn btn-sm btn-secondary" :disabled="!hasMore || saving || loading" @click="load(page + 1)">{{ t('pagination.next') }}</button>
    </div>
  </div>
</template>

<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'
import { useAppStore } from '@/stores'
import { invoiceAPI, invoiceMoney, type InvoiceRecord, type InvoiceStatus } from '@/api/invoices'
import { extractApiErrorCode, extractI18nErrorMessage } from '@/utils/apiError'
import { formatOrderDateTime } from './orderUtils'

const props = defineProps<{ admin?: boolean }>()
const emit = defineEmits<{ busy: [value: boolean]; disabled: [] }>()
const { t } = useI18n()
const app = useAppStore()
const statuses = ['pending', 'issued', 'rejected', ''] as const
const badges = { pending: 'badge-warning', issued: 'badge-success', rejected: 'badge-danger' }
const filter = ref<InvoiceStatus | ''>('pending')
const items = ref<InvoiceRecord[]>([])
const page = ref(1)
const hasMore = ref(false)
const loading = ref(false)
const failed = ref(false)
const saving = ref(false)
const editing = ref<number | null>(null)
const reply = ref('')
const decision = ref<'issued' | 'rejected'>('issued')

async function load(target: number, status = filter.value) {
  loading.value = true
  failed.value = false
  editing.value = null
  items.value = []
  filter.value = status
  page.value = target
  try {
    const { data } = await (props.admin ? invoiceAPI.list(target, status) : invoiceAPI.mine(target))
    items.value = data.items
    hasMore.value = data.has_more
  } catch (err) {
    failed.value = true
    if (!props.admin && extractApiErrorCode(err) === 'INVOICE_DISABLED') emit('disabled')
  } finally {
    loading.value = false
  }
}

function edit(id: number, status: 'issued' | 'rejected') {
  editing.value = id
  decision.value = status
  reply.value = ''
}

async function review(id: number) {
  if (saving.value || !props.admin) return
  saving.value = true
  emit('busy', true)
  try {
    await invoiceAPI.review(id, decision.value, reply.value)
    app.showSuccess(t('common.success'))
    await load(items.value.length === 1 && page.value > 1 ? page.value - 1 : page.value)
  } catch (err) {
    app.showError(extractI18nErrorMessage(err, t, 'payment.invoice', t('common.error')))
    if (extractApiErrorCode(err) === 'INVOICE_CHANGED') await load(page.value)
  } finally {
    saving.value = false
    emit('busy', false)
  }
}

onMounted(() => load(1))
</script>

<style scoped>
dt { @apply mb-0.5 text-xs text-gray-500 dark:text-gray-400; }
dd { overflow-wrap: anywhere; }
</style>
