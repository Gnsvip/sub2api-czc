<template>
  <BaseDialog
    :show="true"
    :title="item ? t('admin.personalMenu.edit') : t('admin.personalMenu.create')"
    width="wide"
    :show-close-button="!saving"
    :close-on-escape="!saving"
    @close="emit('close')"
  >
    <form id="personal-menu-form" @submit.prevent="save">
      <fieldset :disabled="saving" class="min-w-0 space-y-4">
        <div class="grid gap-4 sm:grid-cols-2">
          <label>
            <span class="input-label">{{ t('admin.personalMenu.name') }}</span>
            <input
              v-model="form.title"
              name="title"
              class="input"
              :placeholder="t('admin.personalMenu.nameExample')"
              required
            />
          </label>
          <label>
            <span class="input-label">{{ t('admin.announcements.form.audience') }}</span>
            <select v-model="form.audience" name="audience" class="input">
              <option v-for="key in ['svip', 'standard', 'all']" :key="key" :value="key">
                {{ t(`admin.announcements.audiences.${key}`) }}
              </option>
            </select>
          </label>
          <label>
            <span class="input-label">{{ t('admin.personalMenu.mode') }}</span>
            <select v-model="form.mode" name="mode" class="input">
              <option v-for="key in ['page', 'popup', 'link']" :key="key" :value="key">
                {{ t(`admin.personalMenu.modes.${key}`) }}
              </option>
            </select>
          </label>
          <div class="flex items-end gap-4">
            <label class="min-w-0 flex-1">
              <span class="input-label">{{ t('admin.personalMenu.sortHint') }}</span>
              <input
                v-model.number="form.sort_order"
                name="sort_order"
                type="number"
                min="0"
                max="9999"
                step="1"
                class="input"
                required
              />
            </label>
            <label class="flex h-10 shrink-0 items-center gap-2 text-sm text-gray-700 dark:text-dark-200">
              <input v-model="form.enabled" name="enabled" type="checkbox" class="h-4 w-4 rounded" />
              {{ t('common.active') }}
            </label>
          </div>
        </div>
        <fieldset>
          <legend class="input-label">{{ t('admin.personalMenu.icon') }}</legend>
          <div class="flex flex-wrap gap-2">
            <button
              v-for="icon in personalMenuIcons"
              :key="icon"
              type="button"
              class="rounded-xl border p-2"
              :class="form.icon === icon
                ? 'border-primary-500 bg-primary-50 text-primary-700 dark:bg-primary-900/20 dark:text-primary-400'
                : 'border-gray-200 text-gray-600 hover:border-primary-400 dark:border-dark-600 dark:text-dark-300'"
              :title="t(`admin.personalMenu.icons.${icon}`)"
              :aria-label="t(`admin.personalMenu.icons.${icon}`)"
              :aria-pressed="form.icon === icon"
              @click="form.icon = icon"
            >
              <Icon :name="icon" />
            </button>
          </div>
        </fieldset>
        <label v-if="form.mode === 'link'" class="block">
          <span class="input-label">{{ t('admin.personalMenu.link') }}</span>
          <input v-model="form.url" name="url" type="url" class="input" placeholder="https://" required />
          <span class="input-hint">{{ t('admin.personalMenu.linkHint') }}</span>
        </label>
        <template v-else>
          <label class="block">
            <span class="input-label">{{ t('admin.personalMenu.content') }}</span>
            <textarea v-model="form.content" name="content" class="input" rows="5"></textarea>
            <span class="input-hint">{{ t('admin.personalMenu.contentHint') }}</span>
          </label>
          <div class="grid gap-4 sm:grid-cols-2">
            <label class="min-w-0">
              <span class="input-label">{{ t('admin.personalMenu.copyText') }}</span>
              <input v-model="form.copy_text" name="copy_text" class="input" />
              <span class="input-hint">{{ t('admin.personalMenu.copyHint') }}</span>
            </label>
            <div class="min-w-0">
              <label class="block">
                <span class="input-label">{{ t('admin.personalMenu.image') }}</span>
                <input
                  type="file"
                  accept="image/png,image/jpeg,image/webp"
                  class="block w-full text-sm text-gray-500 file:mr-2 file:cursor-pointer file:rounded-lg file:border-0 file:py-2 file:px-3 file:text-sm dark:file:bg-dark-700 dark:file:text-white"
                  :disabled="reading"
                  @change="chooseImage"
                />
                <span class="input-hint">{{ t('admin.personalMenu.imageHint') }}</span>
              </label>
              <div v-if="form.image_data" class="mt-2 flex items-center gap-3">
                <img :src="form.image_data" :alt="t('admin.personalMenu.image')" class="h-16 w-16 rounded-lg object-contain" />
                <button
                  type="button"
                  class="text-sm text-red-600 dark:text-red-400"
                  :disabled="reading"
                  @click="form.image_data = ''"
                >
                  {{ t('common.remove') }}
                </button>
              </div>
            </div>
          </div>
          <details class="rounded-xl border border-gray-200 p-3 dark:border-dark-600" @toggle="togglePreview">
            <summary class="cursor-pointer text-sm font-medium text-primary-600 dark:text-primary-400">
              {{ t('admin.announcements.preview') }}
            </summary>
            <div v-if="previewing" class="mt-3 min-w-0 break-words">
              <h4 class="mb-2 font-semibold text-gray-900 dark:text-white">{{ form.title }}</h4>
              <PersonalMenuContent v-if="hasContent" :item="input" preview />
              <p v-else class="input-hint">{{ t('admin.personalMenu.requireContent') }}</p>
            </div>
          </details>
        </template>
      </fieldset>
    </form>
    <template #footer>
      <div class="flex flex-wrap items-center justify-between gap-3">
        <span class="badge" :class="form.audience === 'svip' ? 'badge-warning' : 'badge-gray'">
          {{ t(`admin.announcements.audiences.${form.audience}`) }}
        </span>
        <div class="flex gap-3">
          <button class="btn btn-secondary" type="button" :disabled="saving" @click="emit('close')">
            {{ t('common.cancel') }}
          </button>
          <button class="btn btn-primary" type="submit" form="personal-menu-form" :disabled="saving || reading">
            {{ saving ? t('common.saving') : reading ? t('common.loading') : t('common.save') }}
          </button>
        </div>
      </div>
    </template>
  </BaseDialog>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import {
  adminPersonalMenuAPI,
  isPersonalMenuLink,
  personalMenuIcons,
  type PersonalMenuInput,
  type PersonalMenuItem
} from '@/api/personalMenu'
import BaseDialog from '@/components/common/BaseDialog.vue'
import PersonalMenuContent from '@/components/common/PersonalMenuContent.vue'
import Icon from '@/components/icons/Icon.vue'
import { useAppStore } from '@/stores/app'

const props = defineProps<{ item: PersonalMenuItem | null }>()
const emit = defineEmits<{ close: []; saved: [] }>()
const { t } = useI18n()
const appStore = useAppStore()
const saving = ref(false)
const reading = ref(false)
const previewing = ref(false)
const form = reactive<PersonalMenuInput>({
  title: props.item?.title ?? '',
  audience: props.item?.audience ?? 'svip',
  mode: props.item?.mode ?? 'page',
  icon: props.item?.icon ?? 'users',
  sort_order: props.item?.sort_order ?? 0,
  enabled: props.item?.enabled ?? true,
  content: props.item?.content ?? '',
  copy_text: props.item?.copy_text ?? '',
  image_data: props.item?.image_data ?? '',
  url: props.item?.url ?? ''
})

// Keep both drafts when switching modes, but never send fields hidden in the editor.
const input = computed<PersonalMenuInput>(() => ({
  ...form,
  title: form.title.trim(),
  url: form.mode === 'link' ? form.url.trim() : '',
  content: form.mode === 'link' ? '' : form.content,
  copy_text: form.mode === 'link' ? '' : form.copy_text.trim(),
  image_data: form.mode === 'link' ? '' : form.image_data
}))
const hasContent = computed(() => !!(
  input.value.content.trim() || input.value.copy_text || input.value.image_data
))

function togglePreview(event: Event) {
  previewing.value = (event.currentTarget as HTMLDetailsElement).open
}

let disposed = false
onBeforeUnmount(() => { disposed = true })

async function chooseImage(event: Event) {
  const target = event.target as HTMLInputElement
  const file = target.files?.[0]
  target.value = ''
  if (!file || reading.value) return
  if (!['image/png', 'image/jpeg', 'image/webp'].includes(file.type) || file.size > 1024 * 1024) {
    appStore.showError(t('admin.personalMenu.invalidImage'))
    return
  }

  reading.value = true
  try {
    const data = await new Promise<string>((resolve, reject) => {
      const reader = new FileReader()
      reader.onload = () => resolve(String(reader.result))
      reader.onerror = reader.onabort = () => reject(reader.error)
      reader.readAsDataURL(file)
    })
    const image = new Image()
    image.src = data
    await image.decode()
    if (disposed) return
    if (Math.max(image.naturalWidth, image.naturalHeight) > 4096) {
      appStore.showError(t('admin.personalMenu.invalidImage'))
      return
    }
    form.image_data = data
  } catch {
    if (!disposed) appStore.showError(t('admin.personalMenu.invalidImage'))
  } finally {
    reading.value = false
  }
}

function validationError(data: PersonalMenuInput) {
  if (!data.title || Array.from(data.title).length > 40 || /\p{Cc}/u.test(data.title)) {
    return 'admin.personalMenu.invalidName'
  }
  if (!Number.isInteger(data.sort_order) || data.sort_order < 0 || data.sort_order > 9999) {
    return 'admin.personalMenu.invalidOrder'
  }
  if (data.mode === 'link') {
    if (!isPersonalMenuLink(data.url)) return 'admin.personalMenu.invalidLink'
  } else {
    if (!hasContent.value) return 'admin.personalMenu.requireContent'
    if (Array.from(data.content).length > 30000 || Array.from(data.copy_text).length > 256) {
      return 'admin.personalMenu.tooLong'
    }
  }
}

async function save() {
  if (saving.value || reading.value) return
  const data = input.value
  const error = validationError(data)
  if (error) {
    appStore.showError(t(error))
    return
  }
  saving.value = true
  try {
    if (props.item) await adminPersonalMenuAPI.update(props.item.id, data)
    else await adminPersonalMenuAPI.create(data)
    emit('saved')
  } catch {
    appStore.showError(t('admin.personalMenu.saveFailed'))
  } finally {
    saving.value = false
  }
}
</script>
