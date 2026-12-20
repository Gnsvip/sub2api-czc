import { defineStore } from 'pinia'
import { ref, watch } from 'vue'
import { usageAPI } from '@/api/usage'
import { useAuthStore } from './auth'

// AppLayout remounts on navigation. Keep only the current user's local day in memory.
export const useTodayUsageStore = defineStore('todayUsage', () => {
  const auth = useAuthStore()
  const cost = ref<number | null>(null)
  let day = ''
  let lastAttempt = 0
  let version = 0

  watch(() => auth.user?.id, () => {
    version++
    day = ''
    cost.value = null
  }, { flush: 'sync' })

  async function refresh() {
    if (!auth.user) return
    const now = new Date()
    const today = now.toDateString()
    if (day === today && now.getTime() - lastAttempt < 55_000) return
    if (day !== today) cost.value = null
    day = today
    lastAttempt = now.getTime()
    const request = ++version
    try {
      const stats = await usageAPI.getStats('today')
      if (version !== request || today !== new Date().toDateString()) return
      cost.value = Number.isFinite(stats.total_actual_cost) ? stats.total_actual_cost : null
    } catch {
      if (version === request) cost.value = null
    }
  }

  return { cost, refresh }
})
