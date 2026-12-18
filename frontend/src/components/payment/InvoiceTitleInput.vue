<template>
  <div class="min-w-0">
    <label :for="id" class="input-label">{{ t('payment.invoice.title') }}</label>
    <div class="relative">
      <input
        :id="id" ref="input" v-model="text" type="text" role="combobox" autocomplete="off"
        aria-autocomplete="list" :aria-expanded="open" :aria-controls="open ? listId : undefined"
        :aria-activedescendant="active >= 0 ? listId + '-' + active : undefined"
        class="input pr-10" required maxlength="150"
        :placeholder="t(buyerType === 'company' ? 'payment.invoice.enterCompany' : 'payment.invoice.enterName')"
        @focus="show" @click="show" @blur="close" @keydown="onKey"
      />
      <button
        type="button" tabindex="-1" :aria-label="t('payment.invoice.history')"
        class="absolute inset-y-0 right-0 flex w-10 items-center justify-center text-gray-500 dark:text-gray-400"
        @mousedown.prevent @click="toggle"
      >
        <Icon name="chevronDown" size="sm" class="transition-transform" :class="{ 'rotate-180': open }" />
      </button>
      <div
        v-if="open" :id="listId" role="listbox" :aria-label="t('payment.invoice.history')"
        class="absolute inset-x-0 z-20 max-h-44 overflow-y-auto overscroll-contain rounded-xl border border-gray-200 bg-white p-1 shadow-lg dark:border-dark-600 dark:bg-dark-800"
        :class="above ? 'bottom-full mb-1' : 'top-full mt-1'" @mousedown.prevent
      >
        <div v-if="!options.length" role="status" class="px-3 py-2 text-sm text-gray-500 dark:text-gray-400">
          {{ t(failed ? 'payment.invoice.historyFailed' : !history ? 'common.loading' : 'payment.invoice.noHistory') }}
        </div>
        <div
          v-for="(item, index) in options" :id="listId + '-' + index" :key="item.title"
          role="option" :aria-selected="title === item.title"
          class="flex cursor-pointer items-center gap-2 rounded-lg px-3 py-2 text-sm hover:bg-gray-100 dark:hover:bg-dark-700"
          :class="{ 'bg-primary-50 text-primary-700 dark:bg-primary-900/40 dark:text-primary-300': active === index }"
          @click="choose(item)"
        >
          <span class="min-w-0 flex-1 break-all">{{ item.title }}</span>
          <span v-if="item.tax_id" class="shrink-0 text-xs text-gray-500 dark:text-gray-400">
            {{ t('payment.invoice.taxSuffix', { digits: item.tax_id.slice(-4) }) }}
          </span>
          <Icon v-if="title === item.title" name="check" size="sm" class="text-primary-500" />
        </div>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, nextTick, ref, useId } from 'vue'
import { useI18n } from 'vue-i18n'
import type { InvoiceTitle } from '@/api/invoices'
import Icon from '@/components/icons/Icon.vue'

const props = defineProps<{
  buyerType: InvoiceTitle['buyer_type']
  history: InvoiceTitle[] | null
  failed: boolean
}>()
const title = defineModel<string>({ required: true })
const taxId = defineModel<string>('taxId', { required: true })
const { t } = useI18n()
const id = useId()
const listId = id + '-titles'
const input = ref<HTMLInputElement>()
const open = ref(false)
const above = ref(false)
const active = ref(-1)
const query = ref('')
let filledTaxId = ''

const options = computed(() => (props.history ?? []).filter(item =>
  item.buyer_type === props.buyerType && item.title.toLowerCase().includes(query.value)
))

const text = computed({
  get: () => title.value,
  set(value: string) {
    // Do not carry an auto-filled tax ID over to a different company.
    if (value.trim() !== title.value.trim() && filledTaxId) {
      if (taxId.value === filledTaxId) taxId.value = ''
      filledTaxId = ''
    }
    title.value = value
    show()
    query.value = value.trim().toLowerCase()
    active.value = -1
  }
})

function show() {
  if (open.value) return
  const rect = input.value?.getBoundingClientRect()
  const bottom = input.value?.closest('.modal-body')?.getBoundingClientRect().bottom ?? window.innerHeight
  query.value = ''
  const menuHeight = Math.min(176, Math.max(1, options.value.length) * 36 + 16)
  above.value = !!rect && bottom - rect.bottom < menuHeight && rect.top > menuHeight
  open.value = true
}

function close() {
  open.value = false
  active.value = -1
}

function toggle() {
  if (open.value) return close()
  input.value?.focus()
  show()
}

function choose(item: InvoiceTitle) {
  title.value = item.title
  filledTaxId = item.tax_id
  taxId.value = item.tax_id
  close()
}

function onKey(event: KeyboardEvent) {
  if (event.isComposing) return
  if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
    event.preventDefault()
    show()
    const size = options.value.length
    if (!size) return
    const down = event.key === 'ArrowDown'
    active.value = active.value < 0 ? (down ? 0 : size - 1) : (active.value + (down ? 1 : -1) + size) % size
    nextTick(() => document.getElementById(listId + '-' + active.value)?.scrollIntoView?.({ block: 'nearest' }))
  } else if (open.value && event.key === 'Enter') {
    event.preventDefault()
    const item = options.value[active.value]
    if (item) choose(item)
    else close()
  } else if (open.value && event.key === 'Escape') {
    event.stopPropagation()
    close()
  }
}
</script>
