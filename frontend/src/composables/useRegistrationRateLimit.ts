import { computed, onScopeDispose, ref } from 'vue'
import { extractApiErrorCode, extractApiErrorMetadata } from '@/utils/apiError'

// The send-code and register routes have independent one-minute rate limits.
// Each caller owns its own timer so a registration retry never delays a resend.
export function useRegistrationRateLimit() {
  const countdown = ref(0)
  const unavailable = ref(false)
  const submitMessage = computed(() => unavailable.value ? 'auth.registrationRetryLater' : 'auth.registrationSubmitLimited')
  let timer: ReturnType<typeof setInterval> | undefined
  let disposed = false

  onScopeDispose(() => {
    disposed = true
    clearInterval(timer)
  })

  function startCountdown(seconds: number): void {
    if (disposed) return
    clearInterval(timer)
    countdown.value = Math.ceil(seconds)
    if (countdown.value <= 0) return
    const deadline = Date.now() + countdown.value * 1000
    timer = setInterval(() => {
      countdown.value = Math.max(0, Math.ceil((deadline - Date.now()) / 1000))
      if (!countdown.value) clearInterval(timer)
    }, 1000)
  }

  function applyRateLimit(error: unknown): boolean {
    const reason = extractApiErrorCode(error)
    const response = error as { retry_after_seconds?: number; status?: number } | null
    // A spent code needs replacing. Waiting will not restore its attempts.
    if (reason === 'VERIFY_CODE_MAX_ATTEMPTS') return false
    if (response?.status !== 429 && reason !== 'VERIFY_CODE_TOO_FREQUENT') return false
    unavailable.value = reason === 'RATE_LIMIT_UNAVAILABLE'
    const metadata = extractApiErrorMetadata(error)
    const seconds = [metadata?.retry_after, response?.retry_after_seconds]
      .map(Number)
      .find(value => Number.isFinite(value) && value > 0)
    startCountdown(seconds ?? 60)
    return true
  }

  return { countdown, startCountdown, applyRateLimit, submitMessage, unavailable }
}
