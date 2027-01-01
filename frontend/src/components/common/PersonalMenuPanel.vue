<template>
  <div v-if="menu.failed || requestFailed" role="alert" class="space-y-3 py-6 text-center">
    <p class="text-sm text-gray-600 dark:text-dark-300">{{ t('personalMenu.loadFailed') }}</p>
    <button type="button" class="btn btn-secondary btn-sm" @click="retry">{{ t('common.refresh') }}</button>
  </div>
  <p v-else-if="menu.loaded && !entry" role="status" class="py-6 text-center text-gray-600 dark:text-dark-300">
    {{ t('personalMenu.unavailable') }}
  </p>
  <template v-else-if="detail">
    <header v-if="!popup" class="mb-5 flex items-center gap-3 border-b border-gray-100 pb-4 dark:border-dark-700">
      <Icon :name="detail.icon" size="lg" class="shrink-0 text-primary-600 dark:text-primary-400" />
      <h1 class="min-w-0 text-xl font-semibold text-gray-900 [overflow-wrap:anywhere] dark:text-white">{{ detail.title }}</h1>
      <VipBadge v-if="detail.audience === 'svip'" size="xs" class="shrink-0" />
    </header>
    <PersonalMenuContent :key="detail.id" :item="detail" />
  </template>
  <p v-else role="status" class="py-6 text-center text-sm text-gray-500 dark:text-dark-300">
    {{ t('common.loading') }}
  </p>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { personalMenuAPI, type PersonalMenuDetail } from '@/api/personalMenu'
import { useAppStore } from '@/stores/app'
import { usePersonalMenuStore } from '@/stores/personalMenu'
import Icon from '@/components/icons/Icon.vue'
import VipBadge from './VipBadge.vue'
import PersonalMenuContent from './PersonalMenuContent.vue'

const props = defineProps<{ itemId: number; popup?: boolean }>()
const { t } = useI18n()
const app = useAppStore()
const menu = usePersonalMenuStore()
const entry = computed(() => menu.entries.find(item =>
  item.id === props.itemId && (props.popup ? item.mode !== 'page' : item.mode === 'page')
))
const detail = ref<PersonalMenuDetail | null>(null)
const requestFailed = ref(false)

function retry() {
  requestFailed.value = false
  void menu.fetchMenu(true)
}

// A changed route, a refreshed list, or a session reset invalidates the prior response.
watch(entry, async (item, _, onCleanup) => {
  detail.value = null
  requestFailed.value = false
  if (!item) return
  let current = true
  onCleanup(() => { current = false })
  try {
    const value = await personalMenuAPI.get(item.id)
    if (!current) return
    if (value.id === item.id && value.mode === item.mode) {
      detail.value = value
      return
    }
  } catch (error) {
    if (!current) return
    const status = (error as { status?: number })?.status
    if (status !== 404 && status !== 403) {
      requestFailed.value = true
      return
    }
  }
  if (props.popup) app.showError(t('personalMenu.unavailable'))
  menu.removeEntry(item.id)
}, { immediate: true })
</script>
