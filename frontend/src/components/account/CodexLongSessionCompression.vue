<template>
  <div class="border-t border-gray-200 pt-4 dark:border-dark-600">
    <label class="flex flex-wrap items-center justify-between gap-3">
      <span class="input-label mb-0">{{ t('admin.accounts.openai.longSessionCompression') }}</span>
      <select v-model="mode" class="input sm:w-52" data-testid="codex-long-session-compression">
        <option value="inherit">{{ t('admin.accounts.openai.longSessionInherit') }}</option>
        <option value="off">{{ t('admin.accounts.openai.longSessionOff') }}</option>
        <option value="auto">{{ t('admin.accounts.openai.longSessionAuto') }}</option>
        <option value="zstd">zstd</option>
        <option value="gzip">gzip</option>
      </select>
    </label>
    <p class="input-hint">{{ t('admin.accounts.openai.longSessionCompressionHint') }}</p>
    <p v-if="mode === 'zstd' || mode === 'gzip'" class="mt-1 text-xs text-amber-600 dark:text-amber-400">
      {{ t('admin.accounts.openai.longSessionEncodingWarning', { encoding: mode }) }}
    </p>
  </div>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import type { CodexLongSessionCompressionMode } from '@/types'

const mode = defineModel<CodexLongSessionCompressionMode>({ required: true })
const { t } = useI18n()
</script>
