import { defineStore } from 'pinia'
import { ref, computed } from 'vue'
import { announcementsAPI } from '@/api'
import type { UserAnnouncement } from '@/types'

const THROTTLE_MS = 20 * 60 * 1000 // 20 minutes

export const useAnnouncementStore = defineStore('announcements', () => {
  // State
  const announcements = ref<UserAnnouncement[]>([])
  const loading = ref(false)
  const loadFailed = ref(false)
  const lastFetchTime = ref(0)
  const popupQueue = ref<UserAnnouncement[]>([])
  const currentPopup = ref<UserAnnouncement | null>(null)

  // Session-scoped dedup set — not reactive, used as plain lookup only
  let shownPopupIds = new Set<number>()
  let fetchGeneration = 0
  let sessionGeneration = 0
  let nextPopupTimer: ReturnType<typeof setTimeout> | undefined

  // Getters
  const unreadCount = computed(() =>
    announcements.value.filter((a) => !a.read_at).length
  )

  // Actions
  async function fetchAnnouncements(force = false) {
    const now = Date.now()
    if (!force && lastFetchTime.value > 0 && now - lastFetchTime.value < THROTTLE_MS) {
      return
    }

    // Set immediately to prevent concurrent duplicate requests
    lastFetchTime.value = now
    const generation = ++fetchGeneration

    try {
      loading.value = true
      loadFailed.value = false
      const all = await announcementsAPI.list(false)
      if (generation !== fetchGeneration) return
      announcements.value = all.slice(0, 20)
      syncPopups()
    } catch (err: any) {
      if (generation !== fetchGeneration) return
      loadFailed.value = true
      // Revert throttle timestamp on failure so retry is allowed
      lastFetchTime.value = 0
      console.error('Failed to fetch announcements:', err)
    } finally {
      if (generation === fetchGeneration) loading.value = false
    }
  }

  function syncPopups() {
    // Rebuild from the latest eligible set, including a popup that is already open.
    const eligible = announcements.value.filter(
      (a) => a.notify_mode === 'popup' && !a.read_at
    )
    const currentID = currentPopup.value?.id
    currentPopup.value = eligible.find((a) => a.id === currentID) ?? null
    popupQueue.value = eligible.filter((a) => !shownPopupIds.has(a.id))
    if (!currentPopup.value && nextPopupTimer === undefined) {
      showNextPopup()
    }
  }

  function showNextPopup() {
    if (popupQueue.value.length === 0) {
      currentPopup.value = null
      return
    }
    currentPopup.value = popupQueue.value.shift()!
    shownPopupIds.add(currentPopup.value.id)
  }

  async function dismissPopup() {
    if (!currentPopup.value) return
    const id = currentPopup.value.id
    currentPopup.value = null

    // Mark as read (fire-and-forget, UI already updated)
    markAsRead(id)

    // Show next popup after a short delay
    if (popupQueue.value.length > 0) {
      nextPopupTimer = setTimeout(() => {
        nextPopupTimer = undefined
        showNextPopup()
      }, 300)
    }
  }

  async function markRead(id: number) {
    const session = sessionGeneration
    try {
      await announcementsAPI.markRead(id)
    } catch (err: any) {
      if (session !== sessionGeneration) return false
      if (err?.status === 404) {
        announcements.value = announcements.value.filter((a) => a.id !== id)
        syncPopups()
      }
      throw err
    }
    if (session !== sessionGeneration) return false
    const ann = announcements.value.find((a) => a.id === id)
    if (ann) ann.read_at = new Date().toISOString()
    return true
  }

  async function markAsRead(id: number) {
    try {
      const marked = await markRead(id)
      if (marked) syncPopups()
      return marked
    } catch (err: any) {
      console.error('Failed to mark announcement as read:', err)
      return false
    }
  }

  async function markAllAsRead() {
    const session = sessionGeneration
    const generation = fetchGeneration
    const unread = announcements.value.filter((a) => !a.read_at)
    if (unread.length === 0) return

    try {
      loading.value = true
      const results = await Promise.allSettled(unread.map((a) => markRead(a.id)))
      if (session !== sessionGeneration) return
      syncPopups()
      const failure = results.find((result) => result.status === 'rejected')
      if (failure) throw failure.reason
    } catch (err: any) {
      console.error('Failed to mark all as read:', err)
      throw err
    } finally {
      if (generation === fetchGeneration) loading.value = false
    }
  }

  function reset() {
    fetchGeneration++
    sessionGeneration++
    clearTimeout(nextPopupTimer)
    nextPopupTimer = undefined
    loadFailed.value = false
    announcements.value = []
    lastFetchTime.value = 0
    shownPopupIds = new Set()
    popupQueue.value = []
    currentPopup.value = null
    loading.value = false
  }

  return {
    // State
    announcements,
    loading,
    loadFailed,
    currentPopup,
    // Getters
    unreadCount,
    // Actions
    fetchAnnouncements,
    dismissPopup,
    markAsRead,
    markAllAsRead,
    reset,
  }
})
