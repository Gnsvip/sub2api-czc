<template>
  <div class="mb-4 space-y-1.5 text-[13px]" data-test="sidebar-usage">
    <dl class="space-y-1 rounded-[10px] border border-gray-200 bg-gray-50/80 px-3 py-2.5 leading-5 text-gray-600 dark:border-dark-700 dark:bg-dark-800 dark:text-dark-300">
      <div class="flex items-center justify-between gap-2">
        <dt>{{ t('common.balance') }}</dt>
        <dd class="font-mono font-semibold tabular-nums text-gray-900 dark:text-white">${{ balance }}</dd>
      </div>
      <div class="flex items-center justify-between gap-2">
        <dt>{{ t('nav.todayUsed') }}</dt>
        <dd class="font-mono font-semibold tabular-nums text-gray-900 dark:text-white">{{ today }}</dd>
      </div>
    </dl>
    <div class="flex gap-1.5 font-medium">
      <router-link
        v-if="canRecharge"
        to="/purchase"
        class="flex h-9 flex-1 items-center justify-center gap-1.5 rounded-lg bg-primary-600 text-white transition-colors hover:bg-primary-700"
        @click="emit('navigate', '/purchase')"
      >
        <Icon name="dollar" size="sm" />{{ t('nav.recharge') }}
      </router-link>
      <router-link
        to="/usage"
        class="flex h-9 flex-1 items-center justify-center gap-1.5 rounded-lg border border-gray-200 text-gray-700 transition-colors hover:bg-gray-50 dark:border-dark-700 dark:text-dark-200 dark:hover:bg-dark-800"
        @click="emit('navigate', '/usage')"
      >
        <Icon name="chart" size="sm" />{{ t('nav.usageShort') }}
      </router-link>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, watch } from 'vue'
import { useDocumentVisibility } from '@vueuse/core'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'
import { useAuthStore } from '@/stores/auth'
import { useTodayUsageStore } from '@/stores/todayUsage'
import { displayAvailableBalance } from '@/utils/vip-balance'

defineProps<{ canRecharge: boolean }>()
const emit = defineEmits<{ navigate: [path: string] }>()
const { t } = useI18n()
const auth = useAuthStore()
const usage = useTodayUsageStore()
const visibility = useDocumentVisibility()
const balance = computed(() => displayAvailableBalance(auth.user).toFixed(2))
const today = computed(() => usage.cost == null ? '—' : '$' + usage.cost.toFixed(2))

// Reuse the existing profile refresh instead of starting a second polling timer.
watch([() => auth.user, visibility], ([user, state]) => {
  if (user && state === 'visible') void usage.refresh()
}, { immediate: true })
</script>
