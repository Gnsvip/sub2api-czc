<template>
  <div class="flex flex-wrap gap-1 rounded-lg border border-gray-200 bg-white p-2 shadow-sm dark:border-dark-700 dark:bg-dark-800"
    role="group" :aria-label="t('modelPlaza.filters.platformLabel')">
    <button v-for="key in families" :key="key" type="button"
      class="flex min-h-11 items-center gap-2 rounded-md border px-3 py-2 text-sm transition-colors sm:px-4 sm:py-2.5 sm:text-lg"
      :class="key === active
        ? 'border-primary-500 bg-primary-50 font-medium text-primary-700 dark:bg-primary-900/30 dark:text-primary-300'
        : 'border-transparent text-gray-600 hover:bg-gray-50 dark:text-dark-300 dark:hover:bg-dark-700'"
      :aria-pressed="key === active" @click="$emit('select', key)">
      <Icon v-if="key === 'image' || key === 'video'" :name="key === 'image' ? 'sparkles' : 'play'" size="md" />
      <PlatformIcon v-else :platform="key as GroupPlatform" size="lg"
        :class="key === 'openai' ? 'text-gray-900 dark:text-white' : platformIconClass(key)" />
      {{ familyLabel(key, t) }}
    </button>
  </div>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'
import PlatformIcon from '@/components/common/PlatformIcon.vue'
import { platformIconClass } from '@/utils/platformColors'
import type { GroupPlatform } from '@/types'
import { familyLabel } from './plazaFamilies'

defineProps<{ families: string[], active: string }>()
defineEmits<{ select: [key: string] }>()
const { t } = useI18n()
</script>
