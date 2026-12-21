<template>
  <div class="grid grid-cols-2 gap-4 lg:grid-cols-4">
    <!-- Today Revenue -->
    <div class="card p-4">
      <div class="flex items-center gap-3">
        <div class="rounded-lg bg-green-100 p-2 dark:bg-green-900/30">
          <Icon name="dollar" size="md" class="text-green-600 dark:text-green-400" :stroke-width="2" />
        </div>
        <div class="min-w-0">
          <DashboardAmountToggle
            v-model:masked="todayHidden"
            :label="t('payment.admin.todayRevenue')"
            :amounts="stats.today_amount"
            class="text-xs font-medium text-gray-500 dark:text-gray-400"
          />
          <p class="text-xs text-gray-500 dark:text-gray-400">
            {{ stats.today_count }} {{ t('payment.admin.orders') }}
          </p>
        </div>
      </div>
    </div>

    <!-- Total Revenue -->
    <div class="card p-4">
      <div class="flex items-center gap-3">
        <div class="rounded-lg bg-blue-100 p-2 dark:bg-blue-900/30">
          <Icon name="creditCard" size="md" class="text-blue-600 dark:text-blue-400" :stroke-width="2" />
        </div>
        <div class="min-w-0">
          <DashboardAmountToggle
            v-model:masked="totalHidden"
            :label="t('payment.admin.totalRevenue')"
            :amounts="stats.total_amount"
            class="text-xs font-medium text-gray-500 dark:text-gray-400"
          />
          <p class="text-xs text-gray-500 dark:text-gray-400">
            {{ stats.total_count }} {{ t('payment.admin.orders') }}
          </p>
        </div>
      </div>
    </div>

    <!-- Today Orders -->
    <div class="card p-4">
      <div class="flex items-center gap-3">
        <div class="rounded-lg bg-purple-100 p-2 dark:bg-purple-900/30">
          <Icon name="chart" size="md" class="text-purple-600 dark:text-purple-400" :stroke-width="2" />
        </div>
        <div>
          <p class="text-xs font-medium text-gray-500 dark:text-gray-400">{{ t('payment.admin.todayOrders') }}</p>
          <p class="text-xl font-bold text-gray-900 dark:text-white">{{ stats.today_count }}</p>
        </div>
      </div>
    </div>

    <!-- Average Amount -->
    <div class="card p-4">
      <div class="flex items-center gap-3">
        <div class="rounded-lg bg-amber-100 p-2 dark:bg-amber-900/30">
          <Icon name="chart" size="md" class="text-amber-600 dark:text-amber-400" :stroke-width="2" />
        </div>
        <DashboardAmountToggle
          v-model:masked="averageHidden"
          :label="t('payment.admin.avgAmount')"
          :amounts="stats.avg_amount"
          class="min-w-0 text-xs font-medium text-gray-500 dark:text-gray-400"
        />
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'
import type { DashboardStats } from '@/types/payment'
import DashboardAmountToggle from './DashboardAmountToggle.vue'

const { t } = useI18n()

defineProps<{
  stats: DashboardStats
}>()

const todayHidden = defineModel<boolean>('todayHidden', { default: false })
const totalHidden = defineModel<boolean>('totalHidden', { default: false })
const averageHidden = defineModel<boolean>('averageHidden', { default: false })
</script>
