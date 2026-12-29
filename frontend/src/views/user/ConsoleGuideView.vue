<template>
  <AppLayout>
    <section class="card console-guide p-5 text-sm text-gray-700 dark:text-dark-200 sm:p-7">
      <div class="mb-5 flex items-center justify-between gap-3 border-b border-gray-200 pb-4 dark:border-dark-700">
        <h2 class="text-xl font-semibold text-gray-900 dark:text-white">{{ t('nav.connect') }}</h2>
        <button type="button" class="inline-flex items-center gap-1 text-primary-700 dark:text-primary-300" @click="back">
          <Icon name="arrowLeft" size="sm" />{{ t('common.back') }}
        </button>
      </div>
      <template v-if="canImport">
        <h3 class="font-semibold">{{ t('consoleGuide.quick') }}</h3>
        <ol class="my-4 list-decimal space-y-2 pl-5 leading-7 marker:text-primary-700 dark:marker:text-primary-300">
          <li>
            {{ t('consoleGuide.install') }}
            <div class="my-1 inline-flex max-w-full flex-wrap items-center gap-2 align-middle sm:ml-2">
              <select
                v-model="target"
                class="h-9 rounded-lg border border-gray-200 bg-white px-2 text-sm focus:border-primary-500 dark:border-dark-600 dark:bg-dark-800"
                :aria-label="t('consoleGuide.system')"
              >
                <option disabled value="">{{ t('consoleGuide.system') }}</option>
                <option v-for="(item, key) in installerTargets" :key="key" :value="key">{{ item.label }}</option>
              </select>
              <a
                v-if="target && manifest !== undefined"
                class="btn h-9 rounded-lg bg-primary-50 px-3 py-1 text-primary-700 hover:bg-primary-100 dark:bg-primary-900/40 dark:text-primary-300"
                :href="installerUrl(target, manifest)"
                download
                rel="noopener noreferrer"
                data-testid="cc-switch-download"
              >
                <Icon name="download" size="sm" />
                {{ t('consoleGuide.download') }}
              </a>
              <button v-else type="button" disabled class="btn btn-secondary h-9 rounded-lg px-3 py-1">
                <Icon name="download" size="sm" />
                {{ target ? t('common.loading') : t('consoleGuide.download') }}
              </button>
            </div>
          </li>
          <li>{{ t('consoleGuide.select', { action: t('keys.importToCcSwitch') }) }}</li>
          <li>{{ t('consoleGuide.restart') }}</li>
        </ol>
      </template>
      <div class="flex flex-wrap items-center gap-4">
        <router-link to="/keys" class="btn btn-primary">{{ t('consoleGuide.keys') }}</router-link>
        <a :href="docUrl" class="text-primary-700 hover:underline dark:text-primary-300">{{ t('consoleGuide.full') }}</a>
      </div>
      <details :open="!canImport" class="mt-6 border-t border-gray-200 pt-4 dark:border-dark-700">
        <summary class="cursor-pointer font-medium">{{ t('consoleGuide.manual') }}</summary>
        <p class="my-3 leading-6">{{ t('consoleGuide.instructions') }}</p>
        <code class="block break-all rounded-lg bg-gray-50 p-3 text-primary-800 dark:bg-dark-900 dark:text-primary-300">{{ endpoint }}</code>
      </details>
    </section>
  </AppLayout>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import AppLayout from '@/components/layout/AppLayout.vue'
import Icon from '@/components/icons/Icon.vue'
import { useAppStore } from '@/stores'
import { resolveApiEndpointFromSettings } from '@/utils/apiEndpoint'
import { resolveDocumentationUrl } from '@/utils/docUrl'
import { userAPI, type CcSwitchInstallers } from '@/api/user'
import { detectInstallerTarget, installerTargets, installerUrl, type InstallerTarget } from '@/utils/ccswitchInstaller'

const router = useRouter()
const app = useAppStore()
const { t } = useI18n()
const canImport = computed(() => !app.cachedPublicSettings?.hide_ccs_import_button)
const docUrl = computed(() => resolveDocumentationUrl(app.docUrl))
const endpoint = computed(() => {
  const base = resolveApiEndpointFromSettings(app.cachedPublicSettings)
  return base === window.location.origin ? base + '/v1' : base
})
const manifest = ref<CcSwitchInstallers | null>()
const target = ref<InstallerTarget | ''>('')
onMounted(async () => {
  if (!canImport.value) return
  const latest = userAPI.getCcSwitchInstallers().catch(() => null)
  const detected = await detectInstallerTarget(navigator)
  if (!target.value) target.value = detected
  manifest.value = await latest
})
function back() {
  if (router.options.history.state.back) router.back()
  else void router.replace('/keys')
}
</script>

<style scoped>
@media (prefers-reduced-motion: no-preference) {
  .console-guide { animation: enter-guide .18s ease-out; }
  @keyframes enter-guide { from { opacity: .5; transform: translateX(12px); } }
}
</style>
