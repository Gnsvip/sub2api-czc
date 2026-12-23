<template>
  <AppLayout>
    <section class="card p-5 text-sm text-gray-700 dark:text-dark-200 sm:p-7">
      <h2 class="text-xl font-semibold text-gray-900 dark:text-white">{{ t('nav.securityRecords') }}</h2>
      <div v-if="auth.user?.status === 'active'" class="mt-5 flex items-center gap-2 rounded-xl bg-primary-50 p-4 font-semibold text-primary-800 dark:bg-primary-900/40 dark:text-primary-300">
        <Icon name="shield" />{{ t('consoleRecords.active') }}
      </div>
      <p class="my-4 leading-6 text-gray-500 dark:text-dark-300">{{ t('consoleRecords.description') }}</p>
      <h3 class="border-t border-gray-200 pt-5 font-semibold dark:border-dark-700">{{ t('consoleRecords.history') }}</h3>
      <p v-if="loading" role="status" class="mt-5">{{ t('common.loading') }}</p>
      <p v-else-if="failed" role="alert" class="mt-5 text-red-600 dark:text-red-300">
        {{ t('consoleRecords.error') }}
        <button type="button" class="underline" @click="load(page)">{{ t('common.refresh') }}</button>
      </p>
      <p v-else-if="!items.length" class="mt-5 text-gray-500 dark:text-dark-300">{{ t('consoleRecords.empty') }}</p>
      <details v-for="(item, index) in items" :key="page + '-' + index" class="group mt-3 overflow-hidden rounded-xl border border-gray-200 dark:border-dark-700">
        <summary class="flex cursor-pointer list-none flex-wrap items-center justify-between gap-2 p-4">
          <span class="min-w-0 break-all">
            <strong>{{ t('consoleRecords.blocked') }}</strong>
            <small class="mt-1 block text-xs text-gray-500 dark:text-dark-300">
              {{ formatDateTime(item.created_at) }}<template v-if="item.model"> · {{ item.model }}</template>
            </small>
          </span>
          <span class="text-xs text-primary-700 dark:text-primary-300">
            <span class="group-open:hidden">{{ t('consoleRecords.details') }}</span>
            <span class="hidden group-open:inline">{{ t('nav.collapse') }}</span>
          </span>
        </summary>
        <dl class="space-y-1 bg-gray-50 p-4 dark:bg-dark-900">
          <template v-if="item.excerpt">
            <dt class="text-xs text-gray-500 dark:text-dark-300">{{ t('consoleRecords.summary') }}</dt>
            <dd class="break-all pb-3">{{ item.excerpt }}</dd>
          </template>
          <dt class="text-xs text-gray-500 dark:text-dark-300">{{ t('consoleRecords.outcome') }}</dt>
          <dd>{{ t(item.key_paused ? 'consoleRecords.paused' : 'consoleRecords.denied') }}</dd>
        </dl>
      </details>
      <div v-if="page > 1 || hasMore" class="mt-5 flex items-center justify-end gap-3">
        <button type="button" class="btn btn-secondary btn-sm" :disabled="loading || page === 1" @click="load(page - 1)">{{ t('consoleRecords.previous') }}</button>
        {{ page }}
        <button type="button" class="btn btn-secondary btn-sm" :disabled="loading || !hasMore" @click="load(page + 1)">{{ t('consoleRecords.next') }}</button>
      </div>
    </section>
  </AppLayout>
</template>

<script setup lang="ts">
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import AppLayout from '@/components/layout/AppLayout.vue'
import Icon from '@/components/icons/Icon.vue'
import { apiClient } from '@/api/client'
import { useAuthStore } from '@/stores/auth'
import { formatDateTime } from '@/utils/format'

interface SecurityRecord {
  model: string
  created_at: string
  excerpt: string
  key_paused: boolean
}

const { t } = useI18n()
const auth = useAuthStore()
const items = ref<SecurityRecord[]>([])
const page = ref(1)
const loading = ref(false)
const failed = ref(false)
const hasMore = ref(false)
let generation = 0
async function load(target: number) {
  const current = ++generation
  items.value = []
  page.value = target
  hasMore.value = false
  loading.value = true
  failed.value = false
  if (!auth.user?.id) return
  try {
    const { data } = await apiClient.get<{ items: SecurityRecord[]; has_more: boolean }>('/user/security-records', { params: { page: target } })
    if (current !== generation) return
    items.value = data.items
    hasMore.value = data.has_more
  } catch {
    if (current === generation) failed.value = true
  } finally {
    if (current === generation) loading.value = false
  }
}
watch(() => auth.user?.id, () => { void load(1) }, { immediate: true })
</script>
