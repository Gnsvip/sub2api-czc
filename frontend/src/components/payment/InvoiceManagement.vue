<template>
  <button v-if="admin || balance?.enabled" class="btn btn-secondary whitespace-nowrap" @click="open">
    <Icon name="document" size="sm" />
    {{ t('payment.invoice.manage') }}
  </button>
  <BaseDialog
    v-if="show"
    :show="true"
    :title="t('payment.invoice.manage')"
    width="wide"
    :close-on-escape="!busy"
    :show-close-button="!busy"
    @close="show = false"
  >
    <div v-if="!admin" class="mb-4 inline-flex gap-1 rounded-xl bg-gray-100 p-1 dark:bg-dark-900">
      <button
        v-for="tab in tabs" :key="tab" type="button" class="btn btn-sm"
        :class="active === tab ? 'bg-white text-primary-600 shadow-sm dark:bg-dark-700 dark:text-white' : 'text-gray-500 dark:text-gray-400'"
        :aria-pressed="active === tab" :disabled="busy" @click="changeTab(tab)"
      >{{ t('payment.invoice.' + tab) }}</button>
    </div>
    <div v-if="!admin && balance?.enabled" v-show="active === 'apply'">
      <InvoiceApplication
        :balance="balance" @busy="busy = $event" @submitted="submitted" @refresh="refresh" @disabled="hide"
      />
    </div>
    <InvoiceRecords
      v-if="admin || active === 'records'" :admin="admin"
      @busy="busy = $event" @disabled="hide"
    />
  </BaseDialog>
</template>

<script setup lang="ts">
import { onMounted, onUnmounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { invoiceAPI, type InvoiceBalance } from '@/api/invoices'
import BaseDialog from '@/components/common/BaseDialog.vue'
import Icon from '@/components/icons/Icon.vue'
import InvoiceApplication from './InvoiceApplication.vue'
import InvoiceRecords from './InvoiceRecords.vue'

const props = defineProps<{ admin?: boolean }>()
const { t } = useI18n()
const tabs = ['apply', 'records'] as const
const active = ref<typeof tabs[number]>('apply')
const balance = ref<InvoiceBalance>()
const show = ref(false)
const busy = ref(false)
let generation = 0

function hide() {
  generation++
  show.value = false
  balance.value = undefined
}

async function refresh() {
  if (props.admin) return
  const current = ++generation
  try {
    const { data } = await invoiceAPI.balance()
    if (current !== generation) return
    if (data.enabled) balance.value = data
    else hide()
  } catch {
    // Keep the order list usable when the feature is unavailable.
    if (current === generation && !show.value) balance.value = undefined
  }
}

function open() {
  active.value = 'apply'
  show.value = true
  void refresh()
}

function changeTab(tab: typeof tabs[number]) {
  active.value = tab
  if (tab === 'apply') void refresh()
}

function submitted() {
  active.value = 'records'
  void refresh()
}

onMounted(() => {
  if (props.admin) return
  void refresh()
  window.addEventListener('focus', refresh)
})
onUnmounted(() => window.removeEventListener('focus', refresh))
</script>
