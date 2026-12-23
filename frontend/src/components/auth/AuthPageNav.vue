<template>
  <nav class="grid grid-cols-2 items-center gap-2 border-b border-gray-200 dark:border-dark-700">
    <h2
      aria-current="page"
      class="relative flex min-h-14 items-center justify-center gap-2 text-xl font-bold text-gray-900 after:absolute after:bottom-0 after:h-[3px] after:w-12 after:rounded-full after:bg-primary-600 dark:text-white dark:after:bg-primary-400"
    >
      <Icon :name="registering ? 'userPlus' : 'user'" size="md" aria-hidden="true" />
      {{ registering ? t('auth.signUp') : t('auth.signIn') }}
    </h2>
    <router-link
      :to="registering ? '/login' : '/register'"
      :class="{ 'order-first': registering }"
      class="flex min-h-12 items-center justify-center gap-2 rounded-xl bg-primary-50 text-lg font-semibold text-primary-700 transition-colors hover:bg-primary-100 focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-primary-600 dark:bg-primary-900/40 dark:text-primary-300 dark:hover:bg-primary-900/70"
    >
      <Icon :name="registering ? 'user' : 'userPlus'" size="md" aria-hidden="true" />
      {{ registering ? t('auth.signIn') : t('auth.signUp') }}
    </router-link>
  </nav>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'

defineProps<{ registering?: boolean }>()
const { t } = useI18n()
</script>
