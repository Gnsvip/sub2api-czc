import { ref, watch } from 'vue'
import { userGroupsAPI } from '@/api'
import { getLocale } from '@/i18n'
import type { Group } from '@/types'

// The server returns only the selected translation. Keep the previous options
// available while the new ones load so open forms retain their selection.
export function useLocalizedGroups() {
  const groups = ref<Group[]>([])
  watch(getLocale, async (_, __, onCleanup) => {
    let stale = false
    onCleanup(() => { stale = true })
    try {
      const available = await userGroupsAPI.getAvailable()
      if (!stale) groups.value = available
    } catch (error) {
      if (!stale) console.error('Failed to load groups:', error)
    }
  }, { immediate: true })
  return groups
}
