<template>
  <div v-if="!loaded" class="guide-loading" role="status">{{ t('common.loading') }}</div>
  <CustomGuideView v-else-if="customGuide" :published="customGuide" />
  <iframe
    v-else-if="allowBundled"
    ref="guideFrame"
    :src="guideSource"
    :title="t('common.siteGuide', { site: appStore.siteName })"
    data-test="aifxo-guide-frame"
    class="aifxo-guide-frame"
    allow="clipboard-write"
  />
  <main v-else class="grid min-h-screen place-items-center px-6 text-center dark:bg-dark-950 dark:text-white">
    <div class="space-y-4">
      <h1 class="text-xl font-semibold">{{ appStore.siteName }}</h1>
      <a v-if="externalGuide" :href="externalGuide" class="btn btn-primary" rel="noopener noreferrer">
        {{ t('common.openSiteGuide') }}
      </a>
      <p v-else role="status">{{ t('common.guideUnavailable') }}</p>
      <a class="block text-sm text-primary-700 hover:underline dark:text-primary-300" href="/home">{{ t('common.guideBackHome') }}</a>
    </div>
  </main>
</template>

<script setup lang="ts">
import { computed, defineAsyncComponent, onBeforeUnmount, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { getPublicGuide, type PublicGuide } from '@/api/guide'
import { useAppStore } from '@/stores/app'
import { DEFAULT_DOCUMENTATION_URL, resolveDocumentationUrl } from '@/utils/docUrl'
import { isUpstreamBrand } from '@/utils/whiteLabel'
const CustomGuideView = defineAsyncComponent(() => import('./CustomGuideView.vue'))

const { t } = useI18n()
const appStore = useAppStore()
const published = ref<PublicGuide | null>(null)
const loaded = ref(false)
const guideFrame = ref<HTMLIFrameElement | null>(null)
// The public guide response can be newer than cached site settings. Either
// signal must be able to disallow the bundled page, even when the other fails.
const allowBundled = computed(() => appStore.publicSettingsLoaded &&
  !appStore.whiteLabelEnabled && published.value?.display_mode !== 'disabled')
const customGuide = computed(() => {
  const guide = published.value
  if (!appStore.publicSettingsLoaded || guide?.display_mode !== 'custom' || !guide.has_custom_content) return null
  if (appStore.whiteLabelEnabled && (isUpstreamBrand(guide.content) ||
    guide.chapters?.some(chapter => isUpstreamBrand(chapter.slug) || isUpstreamBrand(chapter.title) || isUpstreamBrand(chapter.content)))) return null
  return guide
})
const externalGuide = computed(() => {
  if (!appStore.whiteLabelEnabled) return ''
  const url = resolveDocumentationUrl(appStore.docUrl, appStore)
  return url === DEFAULT_DOCUMENTATION_URL ? '' : url
})
// This separately built document is repository-maintained, never administrator HTML.
// Its external module works with the production nonce CSP without unsafe-inline.
const initialHash = /^#[a-z0-9-]*$/.test(window.location.hash) ? window.location.hash : ''
const guideSource = `/guide-content/${initialHash}`

function onGuideMessage(event: MessageEvent) {
  const sourceWindow = guideFrame.value?.contentWindow
  if (!sourceWindow || event.origin !== window.location.origin || event.source !== sourceWindow) return
  if (event.data?.type !== 'aifxo-guide-route' || typeof event.data.hash !== 'string') return
  const hash = event.data.hash
  if (hash !== '' && !/^#[a-z0-9-]*$/.test(hash)) return
  if (window.location.hash !== hash) {
    window.history.replaceState(window.history.state, '', `${window.location.pathname}${window.location.search}${hash}`)
  }
  if (typeof event.data.title === 'string') document.title = event.data.title
}

function syncHashToGuide() {
  guideFrame.value?.contentWindow?.postMessage({
    type: 'aifxo-guide-navigate',
    hash: window.location.hash || '#overview',
  }, window.location.origin)
}

onMounted(async () => {
  window.addEventListener('message', onGuideMessage)
  window.addEventListener('hashchange', syncHashToGuide)
  const [, guide] = await Promise.all([
    appStore.fetchPublicSettings(),
    getPublicGuide().catch(() => null),
  ])
  published.value = guide
  loaded.value = true
})

onBeforeUnmount(() => {
  window.removeEventListener('message', onGuideMessage)
  window.removeEventListener('hashchange', syncHashToGuide)
})
</script>

<style scoped>
.aifxo-guide-frame {
  display: block;
  width: 100%;
  height: 100dvh;
  border: 0;
  background: #fff;
}
.guide-loading {
  display: grid;
  min-height: 100dvh;
  place-items: center;
  color: #697870;
  background: #fff;
}
</style>
