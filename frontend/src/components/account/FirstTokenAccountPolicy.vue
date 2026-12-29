<template>
  <div class="space-y-2 border-t border-gray-200 pt-4 dark:border-dark-600">
    <label class="input-label">
      {{ t('admin.settings.streamTimeout.disconnectLabel') }}
      <select v-model="policy" class="input mt-1" data-testid="account-first-token-disconnect">
        <option value="">{{ t('admin.settings.streamTimeout.inheritGroup') }}</option>
        <option v-for="mode in ['legacy', 'before_first', 'always', 'never']" :key="mode" :value="mode">
          {{ t('admin.settings.streamTimeout.disconnect.' + mode) }}
        </option>
      </select>
    </label>
    <p class="input-hint">{{ t('admin.settings.streamTimeout.disconnectHint') }}</p>
    <label v-if="apiKey" class="flex items-start gap-2 text-sm">
      <input v-model="relay" type="checkbox" class="mt-1" data-testid="account-first-token-relay" />
      <span>
        {{ t('admin.settings.streamTimeout.relay') }}
        <span class="input-hint block">{{ t('admin.settings.streamTimeout.accountRelayHint') }}</span>
      </span>
    </label>
  </div>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
defineProps<{ apiKey: boolean }>()
const policy = defineModel<string>({ required: true })
const relay = defineModel<boolean>('relay', { required: true })
const { t } = useI18n()
</script>
