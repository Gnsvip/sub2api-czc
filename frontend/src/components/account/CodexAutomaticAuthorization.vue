<template>
  <section class="space-y-4" data-testid="codex-automatic-authorization">
    <label class="block">
      <span class="input-label">登录资料</span>
      <textarea v-model="content" class="input font-mono text-sm" rows="5" autocomplete="off" autocapitalize="off" :spellcheck="false" :disabled="submitting"
        placeholder="邮箱----密码----2FA 密钥&#10;每行一个，最多 50 个；未启用 2FA 可留空最后一项" data-testid="codex-login-content" />
      <span class="input-hint">填写 TOTP 密钥，不是 6 位验证码；账号名称留空时使用邮箱。</span>
    </label>
    <details class="text-sm">
      <summary class="cursor-pointer text-gray-500">首次授权工作空间</summary>
      <label class="mt-2 block"><span class="input-label">指定工作区 ID（选填）</span><input v-model="preferredWorkspaceID" class="input" maxlength="128" autocomplete="off" :disabled="submitting" data-testid="codex-preferred-workspace" placeholder="首次留空优先唯一的 Business Premium" /></label>
      <p class="input-hint">留空时优先选择唯一的 Business Premium。没有时可授权唯一的 Free 工作空间。多个同类工作空间需指定 ID。</p>
    </details>
    <label class="flex items-center gap-2 text-sm">
      <input v-model="autoRecover" type="checkbox" :disabled="submitting" /> 掉授权后自动恢复
    </label>
    <p class="text-xs text-gray-500">关闭页面后任务继续。启用自动恢复后，临时失败冷却 60 秒，由下一轮扫描重试，最多重试 3 次（共 4 次）。密码错误或需要额外验证时停止重试。</p>
    <p v-if="error" class="text-sm text-red-600" role="alert">{{ error }}</p>
    <p v-if="runtime?.state === 'preparing'" class="text-sm text-gray-500">正在准备登录运行环境…</p>
    <p v-if="runtime?.state === 'unavailable'" class="text-sm text-amber-600">登录运行环境暂不可用，任务尚未完成。请稍后检查。</p>
    <button v-if="!hideSubmit" type="button" class="btn btn-primary" :disabled="!canSubmit" data-testid="codex-login-submit" @click="submit">
      {{ submitting ? '正在提交…' : '开始自动授权' }}
    </button>
    <ul v-if="results.length" class="divide-y divide-gray-200 rounded-lg border border-gray-200 dark:divide-dark-600 dark:border-dark-600" aria-live="polite">
      <li v-for="result in results" :key="result.line" class="space-y-1 p-3 text-sm">
        <div class="flex flex-wrap justify-between gap-2"><span>{{ result.email }}<span v-if="result.account_id" class="ml-2 text-gray-400">#{{ result.account_id }}</span></span>
          <span :class="result.task?.status === 'succeeded' ? 'text-green-600' : result.error_code || result.task?.status === 'failed' ? 'text-red-600' : 'text-gray-500'">{{ result.error_code ? '未启动' : codexLoginTaskLabel(result.task) }}</span>
        </div>
        <p v-if="result.error_code || result.task?.error_code" class="text-xs text-red-600">{{ codexLoginError(result.error_code || result.task?.error_code) }}</p>
        <CodexLoginSettings v-if="result.account_id && result.task?.status === 'failed' && result.task.workspace_review?.choices?.length"
          :account-id="result.account_id" @authorized="onChoiceAuthorized(result)" />
      </li>
    </ul>
  </section>
</template>

<script setup lang="ts">
import CodexLoginSettings from './CodexLoginSettings.vue'
import { computed, onBeforeUnmount, ref } from 'vue'
import { createCodexLoginAccounts, getCodexLoginStatus, codexLoginTaskLabel, codexLoginError, type CodexLoginCreateOptions, type CodexLoginResult, type CodexLoginStatus } from '@/api/admin/codexLogin'

const props = defineProps<{ options: CodexLoginCreateOptions; hideSubmit?: boolean }>()
const emit = defineEmits<{ created: [] }>()
const content = ref('')
const autoRecover = ref(true)
const preferredWorkspaceID = ref('')
const submitting = ref(false)
const canSubmit = computed(() => !submitting.value && !!content.value.trim())
const error = ref('')
const results = ref<CodexLoginResult[]>([])
const runtime = ref<CodexLoginStatus['runtime']>()
let timer: ReturnType<typeof setTimeout> | undefined
let disposed = false
let generation = 0

async function onChoiceAuthorized(result: CodexLoginResult) {
  if (!result.account_id) return
  emit('created')
  try {
    result.task = (await getCodexLoginStatus(result.account_id)).task
  } catch {
    error.value = '授权已成功，暂时无法刷新任务状态。'
  }
}

async function poll() {
  const current = generation
  const pending = results.value.filter(result => result.account_id && !result.error_code && ['queued', 'running'].includes(result.task?.status || ''))
  if (disposed || !pending.length) return
  await Promise.all(pending.map(async result => {
    try {
      const state = await getCodexLoginStatus(result.account_id!)
      if (disposed || current !== generation) return
      const wasSucceeded = result.task?.status === 'succeeded'
      result.task = state.task
      runtime.value = state.runtime
      if (!wasSucceeded && state.task?.status === 'succeeded') emit('created')
    } catch { if (!disposed && current === generation) error.value = '进度暂时读取失败，后台任务仍会继续。' }
  }))
  if (!disposed && current === generation && results.value.some(result => ['queued', 'running'].includes(result.task?.status || ''))) timer = setTimeout(poll, 5000)
}
async function submit() {
  if (submitting.value || !content.value.trim()) return
  submitting.value = true
  generation++
  error.value = ''
  clearTimeout(timer)
  try {
    const response = await createCodexLoginAccounts({ ...props.options, ...(preferredWorkspaceID.value.trim() ? { preferred_workspace_id: preferredWorkspaceID.value.trim() } : {}) }, content.value, autoRecover.value)
    content.value = ''
    if (disposed) return
    results.value = response.results
    runtime.value = response.runtime
    if (response.results.some(result => result.account_id && !result.error_code)) emit('created')
    timer = setTimeout(poll, 1500)
  } catch (cause) {
    content.value = ''
    if (!disposed) error.value = (cause as { message?: string }).message || '提交失败，请检查资料后重试'
  } finally { submitting.value = false }
}
onBeforeUnmount(() => { disposed = true; generation++; clearTimeout(timer); content.value = '' })
defineExpose({ submit, canSubmit, submitting })
</script>
