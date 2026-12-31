<template>
  <AppLayout>
    <section class="card console-guide p-5 text-sm text-gray-700 dark:text-dark-200 sm:p-7">
      <div class="mb-5 flex items-center justify-between gap-3 border-b border-gray-200 pb-4 dark:border-dark-700">
        <h2 class="text-xl font-semibold text-gray-900 dark:text-white">{{ t('nav.connect') }}</h2>
        <button type="button" class="inline-flex items-center gap-1 text-primary-700 dark:text-primary-300" @click="back">
          <Icon name="arrowLeft" size="sm" />{{ t('common.back') }}
        </button>
      </div>
      <template v-if="canImport || manifest">
        <h3 class="font-semibold">{{ canImport ? t('consoleGuide.quick') : 'CC Switch' }}</h3>
        <ol class="my-4 space-y-2 leading-7 marker:text-primary-700 dark:marker:text-primary-300" :class="canImport ? 'list-decimal pl-5' : 'list-none'">
          <li>
            {{ t('consoleGuide.install') }}
            <div v-if="manifest" class="my-1 inline-flex max-w-full flex-wrap items-center gap-x-2 gap-y-1 align-middle sm:ml-2">
              <select
                v-if="!manifest.custom_url"
                v-model="target"
                :disabled="progress !== null"
                class="h-9 rounded-lg border border-gray-200 bg-white px-2 text-sm focus:border-primary-500 dark:border-dark-600 dark:bg-dark-800"
                :aria-label="t('consoleGuide.system')"
              >
                <option disabled value="">{{ t('consoleGuide.system') }}</option>
                <option v-for="(item, key) in installerTargets" :key="key" :value="key">{{ item.label }}</option>
              </select>
              <button
                v-if="links?.local"
                type="button"
                class="btn h-9 rounded-lg bg-primary-50 px-3 py-1 text-primary-700 hover:bg-primary-100 dark:bg-primary-900/40 dark:text-primary-300"
                :disabled="progress !== null"
                :aria-busy="progress !== null"
                data-testid="cc-switch-download"
                @click="downloadLocal"
              >
                <Icon name="download" size="sm" />
                {{ progress === null ? t('consoleGuide.download') : t('consoleGuide.downloading', { percent: progress }) }}
              </button>
              <a
                v-else-if="links"
                class="btn h-9 rounded-lg bg-primary-50 px-3 py-1 text-primary-700 hover:bg-primary-100 dark:bg-primary-900/40 dark:text-primary-300"
                :href="links.primary"
                download
                rel="noopener noreferrer"
                data-testid="cc-switch-download"
              >
                <Icon name="download" size="sm" />
                {{ links.github || manifest.custom_url ? t('consoleGuide.download') : t('consoleGuide.githubDownload') }}
              </a>
              <button v-else type="button" disabled class="btn btn-secondary h-9 rounded-lg px-3 py-1">
                <Icon name="download" size="sm" />
                {{ t('consoleGuide.download') }}
              </button>
              <div class="flex flex-wrap items-center gap-x-4 sm:ml-2">
                <span v-if="links?.local" class="text-xs text-gray-500 dark:text-gray-400">
                  {{ t('consoleGuide.localVersion', { version: links.local.version }) }}
                </span>
                <a
                  v-if="links?.github"
                  :href="links.github"
                  @click="cancelDownload"
                  download
                  rel="noopener noreferrer"
                  class="inline-flex min-h-9 items-center gap-1.5 text-gray-600 hover:underline dark:text-dark-200"
                >
                  <GitHubMark class="h-4 w-4" />
                  {{ t('consoleGuide.githubBackup') }}
                </a>
                <button
                  type="button"
                  class="inline-flex min-h-9 items-center gap-1 text-primary-700 hover:underline dark:text-primary-300"
                  aria-controls="cc-switch-download-help"
                  :aria-expanded="showDownloadHelp"
                  @click="showDownloadHelp = !showDownloadHelp"
                >
                  {{ t('consoleGuide.downloadHelp') }}
                  <Icon name="chevronDown" size="sm" :class="{ 'rotate-180': showDownloadHelp }" aria-hidden="true" />
                </button>
              </div>
            </div>
            <div
              v-if="manifest"
              v-show="showDownloadHelp"
              id="cc-switch-download-help"
              class="my-2 max-w-2xl space-y-2 rounded-xl bg-gray-50 px-4 py-3 leading-6 dark:bg-dark-900"
            >
              <p class="font-semibold text-amber-700 dark:text-amber-300">{{ t('consoleGuide.chromeWarning') }}</p>
              <div class="flex w-fit max-w-full items-center gap-1 rounded-lg border border-gray-200 bg-white px-2 py-1 dark:border-dark-700 dark:bg-dark-800 sm:gap-3 sm:px-3">
                <code class="min-w-0 select-all break-all text-xs sm:text-[13px]">{{ chromeSecurityUrl }}</code>
                <button
                  type="button"
                  class="inline-flex min-h-8 min-w-8 shrink-0 items-center justify-center gap-1 text-primary-700 hover:underline dark:text-primary-300"
                  :title="copied ? t('common.copied') : t('consoleGuide.copyAddress')"
                  @click="copyToClipboard(chromeSecurityUrl)"
                >
                  <Icon :name="copied ? 'check' : 'copy'" size="sm" aria-hidden="true" />
                  <span class="sr-only sm:not-sr-only">{{ copied ? t('common.copied') : t('consoleGuide.copyAddress') }}</span>
                </button>
              </div>
              <p>{{ t('consoleGuide.chromeProtection') }}</p>
            </div>
            <CcSwitchCodexHint v-if="canImport" class="mt-1.5" />
          </li>
          <li v-if="canImport">{{ t('consoleGuide.select', { action: t('keys.importToCcSwitch') }) }}</li>
          <li v-if="canImport">{{ t('consoleGuide.restart') }}</li>
        </ol>
      </template>
      <div class="flex flex-wrap items-center gap-4">
        <router-link to="/keys" class="btn btn-primary">{{ t('consoleGuide.keys') }}</router-link>
        <a v-if="docUrl" :href="docUrl" class="text-primary-700 hover:underline dark:text-primary-300">{{ t('consoleGuide.full') }}</a>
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
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import GitHubMark from '@/components/auth/GitHubMark.vue'
import AppLayout from '@/components/layout/AppLayout.vue'
import Icon from '@/components/icons/Icon.vue'
import CcSwitchCodexHint from '@/components/keys/CcSwitchCodexHint.vue'
import { useClipboard } from '@/composables/useClipboard'
import { useAppStore } from '@/stores'
import { resolveApiEndpointFromSettings } from '@/utils/apiEndpoint'
import { resolveDocumentationUrl } from '@/utils/docUrl'
import { userAPI, type CcSwitchInstallers } from '@/api/user'
import { detectInstallerTarget, installerLinks, installerTargets, isValidCCSwitchDownloadURL, type InstallerTarget } from '@/utils/ccswitchInstaller'

const router = useRouter()
const app = useAppStore()
const { t } = useI18n()
const canImport = computed(() => !app.cachedPublicSettings?.hide_ccs_import_button)
const docUrl = computed(() => resolveDocumentationUrl(app.docUrl, app))
const endpoint = computed(() => {
  const base = resolveApiEndpointFromSettings(app.cachedPublicSettings)
  return base === window.location.origin ? base + '/v1' : base
})
const manifest = ref<CcSwitchInstallers | null>(null)
const target = ref<InstallerTarget | ''>('')
const links = computed<ReturnType<typeof installerLinks> | null>(() => {
  if (!manifest.value) return null
  if (manifest.value.custom_url) return { primary: manifest.value.custom_url, github: null }
  return target.value ? installerLinks(target.value, manifest.value) : null
})
const showDownloadHelp = ref(false)
const chromeSecurityUrl = 'chrome://settings/security'
const { copied, copyToClipboard } = useClipboard()

const progress = ref<number | null>(null)
let activeDownload: AbortController | null = null

function cancelDownload() {
  activeDownload?.abort()
  activeDownload = null
  progress.value = null
}
onBeforeUnmount(cancelDownload)

function saveInstaller(url: string, filename = '') {
  const link = document.createElement('a')
  link.href = url
  link.download = filename
  link.rel = 'noopener noreferrer'
  link.click()
}

async function downloadLocal() {
  const source = links.value
  if (!source?.local || !target.value || activeDownload) return
  const installer = source.local
  const request = new AbortController()
  activeDownload = request
  progress.value = 0
  // Keep slow but active downloads alive. Abort a stalled connection so the
  // browser can try the official source without saving a truncated installer.
  let idleTimer: number | undefined
  function onProgress(loaded: number) {
    if (activeDownload !== request || request.signal.aborted) return
    window.clearTimeout(idleTimer)
    idleTimer = window.setTimeout(() => request.abort(), 30_000)
    progress.value = Math.min(99, Math.floor(100 * loaded / installer.size))
  }
  onProgress(0)
  try {
    const blob = await userAPI.downloadCcSwitchInstaller(target.value, installer, request.signal, onProgress)
    if (activeDownload !== request) return
    if (!blob) {
      app.showInfo(t('consoleGuide.downloadFallback'))
      saveInstaller(source.primary)
      return
    }
    const url = URL.createObjectURL(blob)
    try {
      saveInstaller(url, installer.filename)
    } finally {
      window.setTimeout(() => URL.revokeObjectURL(url), 1000)
    }
  } catch {
    if (activeDownload !== request) return
    manifest.value = null
    app.showWarning(t('consoleGuide.downloadUnavailable'))
  } finally {
    window.clearTimeout(idleTimer)
    if (activeDownload === request) cancelDownload()
  }
}

onMounted(async () => {
  // Resolve visibility first. An unreachable settings endpoint must not expose
  // a fallback download when the administrator has turned downloads off.
  const latest = await userAPI.getCcSwitchInstallers().catch(() => null)
  if (!latest || latest.disabled || !isValidCCSwitchDownloadURL(latest.custom_url ?? '')) return
  manifest.value = latest
  if (latest.custom_url) return
  const detected = await detectInstallerTarget(navigator)
  if (!target.value) target.value = detected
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
