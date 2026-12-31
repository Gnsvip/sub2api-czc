<template>
  <div class="max-w-xl text-xs leading-5 text-gray-600 dark:text-dark-200">
    <p>
      <span class="font-semibold text-amber-700 dark:text-amber-300">{{ t('consoleGuide.codexEnableHint') }}</span>
      <button
        type="button"
        class="inline-flex items-center gap-0.5 whitespace-nowrap rounded font-medium text-primary-700 hover:underline focus-visible:ring-2 focus-visible:ring-primary-500 dark:text-primary-300"
        :aria-expanded="expanded"
        :aria-controls="figureId"
        @click="expanded = !expanded"
      >
        {{ t(expanded ? 'consoleGuide.hideExample' : 'consoleGuide.showExample') }}
        <Icon name="chevronDown" size="sm" :class="{ 'rotate-180': expanded }" aria-hidden="true" />
      </button>
    </p>
    <figure v-show="expanded" :id="figureId" class="mt-2">
      <img
        v-if="expanded"
        :src="example"
        width="1196"
        height="546"
        class="h-auto w-full rounded-lg border border-gray-200 dark:border-dark-600"
        alt=""
      />
      <figcaption class="mt-1.5 flex flex-wrap gap-x-4">
        <span>① {{ t('consoleGuide.openApps') }}</span>
        <span>② {{ t('consoleGuide.enableCodex') }}</span>
      </figcaption>
    </figure>
  </div>
</template>

<script setup lang="ts">
import { ref, useId } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'
import example from '../../../guide-content/images/cc-enable-codex.webp'

const { t } = useI18n()
const expanded = ref(false)
const figureId = useId()
</script>
