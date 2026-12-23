<template>
  <div ref="container" class="relative shrink-0" @keydown.esc.stop="closeAndFocus">
    <button
      ref="trigger" type="button" :aria-label="t('appearance.title')" :aria-expanded="open"
      class="flex h-9 w-9 items-center justify-center rounded-lg text-gray-600 hover:bg-gray-100 dark:text-dark-300 dark:hover:bg-dark-800"
      :class="{ 'bg-primary-100 dark:bg-primary-900': open }"
      @click="toggleMenu"
    >
      <Icon name="sun" size="md" />
    </button>
    <Transition name="dropdown">
      <section v-if="open" :aria-label="t('appearance.title')" data-test="appearance"
        class="fixed inset-x-3 top-[60px] z-50 rounded-2xl border border-gray-200 bg-white p-4 text-sm text-gray-900 shadow-xl dark:border-dark-700 dark:bg-dark-800 dark:text-white sm:absolute sm:inset-x-auto sm:-right-20 sm:top-11 sm:w-80">
        <div class="flex items-center justify-between gap-2">
          <h2 class="text-base font-semibold">{{ t('appearance.title') }}</h2>
          <button type="button" class="py-1 text-xs text-primary-700 dark:text-primary-300" @click="select('system', 'teal')">{{ t('appearance.reset') }}</button>
        </div>
        <h3 class="mb-2 mt-4 text-xs text-gray-500 dark:text-dark-300">{{ t('appearance.color') }}</h3>
        <div class="grid grid-cols-3 gap-1.5">
          <button v-for="color in accents" :key="color" type="button" :aria-pressed="prefs.accent === color"
            :data-accent-choice="color"
            class="flex min-h-10 items-center justify-center gap-1.5 rounded-lg border text-xs"
            :class="prefs.accent === color ? 'border-primary-600 bg-primary-50 font-semibold dark:border-primary-300 dark:bg-primary-900' : 'border-gray-200 dark:border-dark-600'"
            @click="select(prefs.mode, color)">
            <span class="flex h-4 w-4 shrink-0 items-center justify-center rounded-full text-white" :class="swatches[color]">
              <Icon v-if="prefs.accent === color" name="check" size="xs" />
            </span>
            {{ t('appearance.' + color) }}
          </button>
        </div>
        <h3 class="mb-2 mt-4 text-xs text-gray-500 dark:text-dark-300">{{ t('appearance.mode') }}</h3>
        <div class="grid grid-cols-3 gap-1 rounded-xl bg-gray-100 p-1 dark:bg-dark-900">
          <button v-for="mode in modes" :key="mode" type="button" :aria-pressed="prefs.mode === mode"
            :data-mode="mode" class="flex min-h-9 items-center justify-center gap-1 rounded-lg text-xs"
            :class="{ 'bg-white font-semibold text-primary-700 shadow-sm dark:bg-dark-700 dark:text-primary-300': prefs.mode === mode }"
            @click="select(mode, prefs.accent)">
            <svg v-if="mode === 'system'" viewBox="0 0 24 24" class="h-4 w-4" fill="none" stroke="currentColor" stroke-width="1.6" aria-hidden="true">
              <rect x="2" y="4" width="20" height="13" rx="2" /><path d="M12 17v4m-4 0h8" />
            </svg>
            <Icon v-else :name="mode === 'light' ? 'sun' : 'moon'" size="sm" />
            {{ t('appearance.' + mode) }}
          </button>
        </div>
      </section>
    </Transition>
  </div>
</template>

<script setup lang="ts">
import { ref } from 'vue'
import { onClickOutside, useEventListener } from '@vueuse/core'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'
import { accents, modes, readAppearance, saveAppearance, type Accent, type Mode } from '@/utils/appearance'

const { t } = useI18n()
const open = ref(false)
const trigger = ref<HTMLButtonElement>()
const container = ref<HTMLElement>()
const prefs = ref(readAppearance())
const swatches = { teal: 'bg-teal-600', blue: 'bg-blue-600', graphite: 'bg-slate-600' }
function toggleMenu() {
  if (!open.value) prefs.value = readAppearance()
  open.value = !open.value
}
function select(mode: Mode, accent: Accent) {
  saveAppearance(mode, accent)
  prefs.value = { mode, accent }
}
function closeAndFocus() {
  open.value = false
  trigger.value?.focus()
}
onClickOutside(container, () => { open.value = false })
useEventListener(document, 'focusin', event => {
  if (!container.value?.contains(event.target as Node)) open.value = false
})
</script>
