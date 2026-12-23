<template>
  <nav class="border-t border-gray-200 pt-2 dark:border-dark-700">
    <router-link
      :to="registering ? '/login' : '/register'"
      class="flex min-h-12 flex-wrap items-center justify-center gap-x-1.5 rounded-xl text-primary-700 transition-colors hover:bg-primary-50 focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-primary-600 dark:text-primary-300 dark:hover:bg-primary-900/40"
    >
      <span class="text-base text-gray-600 dark:text-dark-300">
        {{ registering ? t('auth.alreadyHaveAccount') : t('auth.dontHaveAccount') }}
      </span>
      <strong class="inline-flex items-center gap-1.5 whitespace-nowrap text-lg">
        {{ registering ? t('auth.goToLogin') : t('home.registerNow') }}
        <Icon name="arrowRight" size="md" aria-hidden="true" />
      </strong>
    </router-link>
  </nav>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'

defineProps<{ registering?: boolean }>()
const { t } = useI18n()
</script>
