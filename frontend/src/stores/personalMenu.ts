import { defineStore } from 'pinia'
import { ref } from 'vue'
import { personalMenuAPI, type PersonalMenuEntry } from '@/api/personalMenu'
import { useAuthStore } from './auth'

const THROTTLE_MS = 30_000

// Only keep menu labels in memory. Each open obtains a new authorized detail.
export const usePersonalMenuStore = defineStore('personalMenu', () => {
  const auth = useAuthStore()
  const entries = ref<PersonalMenuEntry[]>([])
  const loaded = ref(false)
  const failed = ref(false)
  let generation = 0
  let lastFetch = 0

  function clear() {
    generation++
    lastFetch = 0
    entries.value = []
    loaded.value = false
    failed.value = false
  }

  async function fetchMenu(force = false) {
    if (!auth.isAuthenticated) {
      clear()
      return
    }
    const now = Date.now()
    if (!force && lastFetch && now - lastFetch < THROTTLE_MS) return
    lastFetch = now
    const request = ++generation
    failed.value = false
    try {
      const list = await personalMenuAPI.list()
      if (request !== generation) return
      if (!Array.isArray(list)) throw new Error('Invalid personal menu response')
      entries.value = list
      loaded.value = true
    } catch {
      if (request !== generation) return
      clear()
      failed.value = true
    }
  }

  function removeEntry(id: number) {
    generation++
    lastFetch = 0
    entries.value = entries.value.filter(entry => entry.id !== id)
  }

  return { entries, loaded, failed, fetchMenu, removeEntry, clear }
})
