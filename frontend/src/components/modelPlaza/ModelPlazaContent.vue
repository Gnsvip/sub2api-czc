<template>
  <div class="space-y-5">
    <!-- 页头(独立形态下展示标题;后台形态 AppHeader 已有页面标题) -->
    <div v-if="!embedded">
      <h1 class="text-2xl font-bold tracking-tight text-gray-900 dark:text-white sm:text-3xl">{{ t('modelPlaza.title') }}</h1>
      <p class="mt-1.5 text-sm text-gray-500 dark:text-dark-400">{{ t('modelPlaza.description') }}</p>
    </div>

    <!-- 全局价格说明(管理员配置,Markdown) -->
    <div
      v-if="descriptionHtml"
      class="plaza-description rounded-2xl border border-gray-100 bg-white px-5 py-4 text-sm shadow-card dark:border-dark-700/50 dark:bg-dark-800/50"
      v-html="descriptionHtml"
    ></div>

    <!-- 未登录提示 -->
    <p
      v-if="!isAuthenticated"
      class="flex items-center gap-1.5 text-xs text-gray-400 dark:text-dark-500"
    >
      <Icon name="infoCircle" size="xs" class="h-3.5 w-3.5" />
      {{ t('modelPlaza.anonymousHint') }}
    </p>

    <!-- 加载/错误/空 -->
    <div v-if="loading" class="flex min-h-[240px] items-center justify-center">
      <div class="h-8 w-8 animate-spin rounded-full border-2 border-primary-600/25 border-t-primary-600 dark:border-primary-400/25 dark:border-t-primary-400"></div>
    </div>
    <div
      v-else-if="error"
      class="rounded-2xl border border-red-200 bg-red-50 px-5 py-8 text-center text-sm text-red-600 dark:border-red-500/30 dark:bg-red-500/10 dark:text-red-300"
    >
      {{ t('modelPlaza.loadFailed') }}
    </div>
    <template v-else>
      <div class="flex flex-wrap items-center gap-x-5 gap-y-1 rounded-xl border border-gray-200 bg-white px-5 py-3 text-sm text-gray-600 dark:border-dark-700 dark:bg-dark-800 dark:text-dark-300">
        <strong class="inline-flex items-center gap-2 text-gray-900 dark:text-white">
          <Icon name="calculator" size="sm" class="text-primary-600 dark:text-primary-400" />{{ t('modelPlaza.rules') }}
        </strong>
        <span>{{ t('modelPlaza.conversion', { group: groupCny, official: officialCny }) }}</span>
        <span>{{ t('modelPlaza.formula') }}</span>
      </div>

      <div class="min-w-0 overflow-hidden rounded-2xl border border-gray-200 bg-white shadow-card dark:border-dark-700 dark:bg-dark-800">
        <div class="flex flex-wrap items-center gap-3 border-b border-gray-100 px-4 py-4 sm:px-5 dark:border-dark-700">
          <h2 class="mr-auto flex items-center gap-2 text-lg font-semibold text-gray-900 dark:text-white">
            <Icon name="checkCircle" size="md" class="text-primary-600 dark:text-primary-400" />{{ t('modelPlaza.list') }}
          </h2>
          <button type="button" class="inline-flex items-center gap-1.5 text-xs font-medium text-gray-500 hover:text-primary-600 dark:text-dark-300"
            :aria-expanded="filtersOpen" @click="filtersOpen = !filtersOpen">
            <Icon name="filter" size="sm" />{{ t('modelPlaza.filter') }}
            <span v-if="searchActive || selectedPlatform !== 'all' || selectedRate !== 'all'" class="h-2 w-2 rounded-full bg-primary-500"></span>
          </button>
          <span class="hidden text-xs text-gray-500 xl:inline dark:text-dark-300">{{ t('modelPlaza.choose') }}</span>
          <div class="flex rounded-full bg-gray-100 p-1 dark:bg-dark-900" role="group" :aria-label="t('modelPlaza.list')">
            <button v-for="view in ['groupPrice', 'reference']" :key="view" type="button"
              class="rounded-full px-3 py-1.5 text-xs font-semibold transition-colors sm:text-sm"
              :class="mode === view ? 'bg-primary-600 text-white shadow-sm' : 'text-gray-600 hover:text-primary-700 dark:text-dark-300'"
              :aria-pressed="mode === view" @click="mode = view">{{ t('modelPlaza.' + view) }}</button>
          </div>
        </div>
        <div class="space-y-4 p-3 sm:p-5">
          <PlazaFilterBar
            v-if="filtersOpen"
            :platforms="platforms"
            :groups="groupOptions"
            :rates="rates"
            :platform="selectedPlatform"
            :rate="selectedRate"
            :search="searchQuery"
            @update:platform="selectedPlatform = $event"
            @update:rate="selectedRate = $event"
            @update:search="searchQuery = $event"
          />
          <div v-if="cards.length" class="price-groups" role="group" :aria-label="t('modelPlaza.filters.groupLabel')">
            <button v-for="{ group, rate, discount } in cards" :key="group.id"
              type="button" class="price-group min-w-0 rounded-xl border px-4 py-3 text-left transition-colors"
              :aria-pressed="activeGroup?.id === group.id"
              :class="activeGroup?.id === group.id
                ? 'border-primary-500 bg-primary-50/80 dark:border-primary-400 dark:bg-primary-900/25'
                : 'border-gray-200 hover:border-primary-400 dark:border-dark-600 dark:hover:border-primary-400'"
              @click="selectedGroupId = group.id">
              <span class="flex items-center gap-2 text-sm font-semibold text-gray-900 sm:text-base dark:text-white">
                <span class="min-w-0 [overflow-wrap:anywhere]">{{ group.name }}</span>
                <span v-if="discount != null && mode === 'groupPrice'" class="shrink-0 rounded-md bg-primary-100 px-2 py-0.5 text-xs text-primary-800 dark:bg-primary-900 dark:text-primary-200">{{ t('modelPlaza.discount', { value: discount }) }}</span>
                <Icon v-if="activeGroup?.id === group.id" name="checkCircle" size="sm" class="ml-auto shrink-0 text-primary-600 dark:text-primary-300" />
              </span>
              <span class="mt-1.5 block text-xs text-gray-500 dark:text-dark-300">
                <template v-if="mode === 'groupPrice'">
                  {{ t('modelPlaza.factor', { rate }) }}
                  <template v-if="discount != null"> · {{ t('modelPlaza.aboutDiscount', { value: discount }) }}</template>
                </template>
                <template v-else>{{ t('modelPlaza.reference') }}</template>
              </span>
            </button>
          </div>
          <template v-if="activeGroup">
            <PlazaGroupSection :group="activeGroup" :official-only="mode === 'reference'" :yuan-prices="!usdDetails" />
            <div class="flex flex-wrap items-center justify-between gap-2 text-xs text-gray-500 dark:text-dark-300">
              <span>{{ usdDetails ? t('modelPlaza.priceHint') : t('modelPlaza.disclaimer') }}</span>
              <button type="button" class="font-medium text-primary-700 hover:underline dark:text-primary-300"
                :aria-pressed="usdDetails" @click="usdDetails = !usdDetails">{{ usdDetails ? t('modelPlaza.backToCny') : t('modelPlaza.usdDetails') }}</button>
            </div>
          </template>
          <p v-else class="py-10 text-center text-sm text-gray-500 dark:text-dark-300">
            {{ searchActive ? t('modelPlaza.noSearchResult') : t('modelPlaza.empty') }}
          </p>
        </div>
      </div>
    </template>
  </div>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { marked } from 'marked'
import DOMPurify from 'dompurify'
import Icon from '@/components/icons/Icon.vue'
import PlazaFilterBar from './PlazaFilterBar.vue'
import PlazaGroupSection from './PlazaGroupSection.vue'
import { groupCny, officialCny, effectiveRate, groupDiscount } from './plazaCurrency'
import type { ModelPlazaResponse } from '@/api/modelPlaza'
import { useAuthStore } from '@/stores/auth'

const props = defineProps<{
  response: ModelPlazaResponse | null
  loading: boolean
  error?: boolean
  /** 后台内嵌形态(AppLayout 内):隐藏页头。 */
  embedded?: boolean
}>()

const { t } = useI18n()
const authStore = useAuthStore()
const isAuthenticated = computed(() => authStore.isAuthenticated)

const mode = ref('groupPrice')
const selectedPlatform = ref<string>('all')
const selectedGroupId = ref<number>()
const filtersOpen = ref(false)
const usdDetails = ref(false)
const selectedRate = ref<number | 'all'>('all')
const searchQuery = ref('')

const searchActive = computed(() => searchQuery.value.trim() !== '')

const descriptionHtml = computed(() => {
  const md = props.response?.description?.trim()
  if (!md) return ''
  return DOMPurify.sanitize(marked.parse(md) as string)
})

const platforms = computed(() =>
  [...new Set((props.response?.groups ?? []).map((g) => g.platform).filter(Boolean))].sort()
)

const groupOptions = computed(() =>
  (props.response?.groups ?? []).map((g) => ({
    id: g.id,
    name: g.name,
    platform: g.platform,
    rate: effectiveRate(g)
  }))
)

/** 全量生效倍率;当前组合下不可用的项由 FilterBar 置灰而非隐藏。 */
const rates = computed(() =>
  [...new Set((props.response?.groups ?? []).map(effectiveRate))].sort((a, b) => a - b)
)

/** 数据刷新后选中的倍率可能不复存在,重置为全部。 */
watch(rates, (list) => {
  if (selectedRate.value !== 'all' && !list.includes(selectedRate.value)) {
    selectedRate.value = 'all'
  }
})

const filteredGroups = computed(() => {
  let groups = props.response?.groups ?? []
  if (selectedPlatform.value !== 'all') {
    groups = groups.filter((g) => g.platform === selectedPlatform.value)
  }
  if (selectedRate.value !== 'all') {
    groups = groups.filter((g) => effectiveRate(g) === selectedRate.value)
  }
  // 模型名搜索:分组内只留命中的模型,整组无命中则隐藏该分组。
  const q = searchQuery.value.trim().toLowerCase()
  if (q) {
    groups = groups
      .map((g) => ({ ...g, models: g.models.filter((m) => m.name.toLowerCase().includes(q)) }))
      .filter((g) => g.models.length > 0)
  }
  // 专属倍率会改变生效值,不能只依赖后端按默认倍率的排序。
  return [...groups].sort(
    (a, b) => effectiveRate(a) - effectiveRate(b) || a.name.localeCompare(b.name)
  )
})

// Derive the visible selection after all filters, including live permission changes.
const activeGroup = computed(() =>
  filteredGroups.value.find(g => g.id === selectedGroupId.value) ?? filteredGroups.value[0]
)
const cards = computed(() => filteredGroups.value.map(group => ({
  group, rate: effectiveRate(group), discount: groupDiscount(group)
})))
</script>

<style scoped>
.price-groups {display:flex;flex-wrap:wrap;gap:12px;}
.price-group {min-width:min(100%,210px);max-width:100%;}
@media (max-width: 700px) {
  .price-groups {flex-wrap:nowrap;overflow-x:auto;padding-bottom:5px;scroll-snap-type:x proximity;}
  .price-group {flex:0 0 auto;min-width:160px;max-width:85%;scroll-snap-align:start;}
}
.plaza-description {
  line-height: 1.7;
  overflow-wrap: anywhere;
}

.plaza-description :deep(h1),
.plaza-description :deep(h2),
.plaza-description :deep(h3) {
  @apply mb-2 mt-3 font-semibold text-gray-900 first:mt-0 dark:text-white;
}

.plaza-description :deep(p) {
  @apply mb-2 text-gray-700 last:mb-0 dark:text-dark-200;
}

.plaza-description :deep(a) {
  @apply text-primary-600 underline underline-offset-4 hover:text-primary-700 dark:text-primary-300;
}

.plaza-description :deep(ul) {
  @apply mb-2 list-disc pl-5;
}

.plaza-description :deep(ol) {
  @apply mb-2 list-decimal pl-5;
}

.plaza-description :deep(li) {
  @apply mb-0.5 text-gray-700 dark:text-dark-200;
}

.plaza-description :deep(code) {
  @apply rounded bg-gray-100 px-1.5 py-0.5 font-mono text-xs dark:bg-dark-800;
}

.plaza-description :deep(blockquote) {
  @apply my-2 border-l-4 border-gray-300 pl-3 text-gray-600 dark:border-dark-600 dark:text-dark-300;
}
</style>
