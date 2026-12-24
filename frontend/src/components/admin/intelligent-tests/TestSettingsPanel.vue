<template>
  <div class="space-y-5">
    <div class="rounded-xl border border-primary-200 bg-primary-50/50 p-4 text-sm leading-relaxed text-gray-600 dark:border-dark-700 dark:bg-dark-800 dark:text-gray-300">鹈鹕测试关闭“启用测试功能”会停止新测试并隐藏用户入口和结果；关闭“用户可查看”只隐藏展示。自动测试需要单独开启并选择分组，管理员仍可手动测试。其他测试的管理员可用与用户可见性独立控制。检测不会自动修改账号策略。</div>
    <form v-for="setting in drafts" :key="setting.test_type" class="rounded-2xl border border-gray-200 bg-white p-5 dark:border-dark-700 dark:bg-dark-800" @submit.prevent="save(setting)">
      <fieldset :disabled="saving === setting.test_type" @input="markDirty(setting.test_type)" @change="markDirty(setting.test_type)">
      <div class="flex flex-wrap items-center justify-between gap-4 border-b border-gray-100 pb-4 dark:border-dark-700">
        <div><h2 class="font-semibold">{{ setting.name || testName(setting.test_type) }}</h2><p class="mt-1 text-xs text-gray-500">独立的题目、模型和评分规则</p></div>
        <div class="flex flex-wrap gap-5 text-sm">
          <label class="flex items-center gap-2"><input v-model="setting.enabled" type="checkbox" class="rounded text-primary-600" /> {{ setting.test_type === 'pelican' ? '启用测试功能' : '管理员可用' }}</label>
          <label class="flex items-center gap-2"><input v-model="setting.user_visible" type="checkbox" class="rounded text-primary-600" /> 用户可查看</label>
        </div>
      </div>
      <div v-if="setting.test_type === 'pelican'" class="mt-4 space-y-3 rounded-xl bg-gray-50 p-4 dark:bg-dark-900">
        <label class="flex items-center gap-2 text-sm"><input v-model="setting.config.schedule_enabled" data-testid="pelican-schedule" type="checkbox" class="rounded text-primary-600" :disabled="!setting.enabled" /> 自动测试</label>
        <label class="block text-sm">测试分组
          <select v-model.number="setting.config.group_id" data-testid="pelican-group" class="input mt-2" :disabled="groupsLoading" :required="setting.enabled && setting.config.schedule_enabled">
            <option :value="0">请选择已有分组</option>
            <option v-for="group in groups" :key="group.id" :value="group.id" :disabled="group.status !== undefined && group.status !== 'active'">{{ group.name }}{{ group.status && group.status !== 'active' ? '（已停用）' : '' }}</option>
            <option v-if="setting.config.group_id && !groups.some(group => group.id === setting.config.group_id)" :value="setting.config.group_id" disabled>原分组已不可用，请重新选择</option>
          </select>
        </label>
        <fieldset class="text-sm">
          <legend class="mb-2">自动测试账号类型</legend>
          <div class="flex flex-wrap gap-2">
            <label v-for="option in accountScopes" :key="option.value" class="flex cursor-pointer items-center gap-2 rounded-lg border px-3 py-2"
              :class="setting.config.account_scope === option.value ? 'border-primary-500 bg-primary-50 text-primary-800 dark:bg-primary-950 dark:text-primary-200' : 'border-gray-200 dark:border-dark-600'">
              <input v-model="setting.config.account_scope" type="radio" name="pelican-account-scope" :value="option.value" class="text-primary-600" />
              {{ option.label }}
            </label>
          </div>
        </fieldset>
        <p class="text-xs leading-relaxed text-gray-500">支持 OpenAI OAuth、Setup Token 和 API Key。北京时间每天 08:00–24:00 每半小时从所选分组抽取一个可用账号，包含 24:00 最后一轮，会消耗上游额度。用户页展示该组最近 24 小时的结果。关闭自动测试不影响手动测试或已开始的请求。</p>
        <div class="space-y-2">
          <div class="flex items-center justify-between gap-2 text-sm">
            <label for="pelican-animals">测试动物</label>
            <button v-if="setting.config.animals" type="button" class="text-xs text-primary-600 dark:text-primary-400" @click="setAnimals(setting, '')">恢复默认</button>
          </div>
          <input id="pelican-animals" v-model="setting.config.animals" class="input" placeholder="例如：鹈鹕、松鼠、赤狐" />
          <p class="text-xs leading-relaxed text-gray-500">
            {{ animalMode(setting) }}。手动和自动测试共用，可输入新动物名，每个名称限 1–24 个汉字或英文字母，多个用顿号或逗号分隔。
          </p>
          <details v-if="setting.default_animals?.length">
            <summary class="cursor-pointer text-xs text-primary-700 dark:text-primary-400">查看默认名单（{{ setting.default_animals.length }} 种），点击可选用</summary>
            <div class="mt-2 flex max-h-40 flex-wrap gap-1.5 overflow-y-auto">
              <button v-for="animal in setting.default_animals" :key="animal" type="button" :aria-pressed="animalNames(setting).includes(animal)"
                class="rounded-md border px-2 py-1 text-xs aria-pressed:border-primary-500 aria-pressed:bg-primary-50 aria-pressed:text-primary-800 dark:border-dark-600 dark:aria-pressed:bg-primary-950 dark:aria-pressed:text-primary-200"
                @click="toggleAnimal(setting, animal)">{{ animal }}</button>
            </div>
          </details>
        </div>
        <label class="flex items-center gap-2 text-sm">
          <input v-model="setting.config.visual_judge_enabled" type="checkbox" data-testid="pelican-visual-judge" class="rounded text-primary-600" :disabled="!setting.visual_judge_ready && !setting.config.visual_judge_enabled" @change="configureVisualJudge(setting)" />
          auto-pelican 多帧视觉评分
        </label>
        <p v-if="!setting.visual_judge_ready" class="text-xs text-amber-700">评分组件尚未配置，请先在服务器配置 Python 环境和支持图片的评审模型；已有评分仍可查看。</p>
        <template v-if="setting.config.visual_judge_enabled">
          <label class="block text-sm">画面通过分数（满分 100）<input v-model.number="setting.config.visual_pass_score" type="number" min="1" max="100" required class="input mt-2 max-w-40" data-testid="pelican-pass-score" /></label>
          <p class="text-xs leading-relaxed text-gray-500">按本次指定的动物评估骑车动画。独立视觉模型会截取 6 帧评分，额外消耗评审额度。分数仅展示，Astra 自动换组仍依据原来的 Astra 检测。渲染或评审失败不算画面异常。</p>
        </template>
      </div>
      <div class="mt-4 grid gap-4 sm:grid-cols-2">
        <label class="block text-sm">模型<input v-model.trim="setting.config.model" class="input mt-2" :list="`intelligent-models-${setting.test_type}`" :placeholder="setting.test_type === 'pelican' && setting.config.account_scope === 'apikey' ? '填写分组支持的文本模型或映射别名' : '留空：ChatGPT OAuth 使用 gpt-6-astra'" maxlength="200" />
          <datalist :id="`intelligent-models-${setting.test_type}`"><option v-for="model in modelSuggestions" :key="model" :value="model" /></datalist>
          <span class="mt-1 block text-xs text-gray-500">OpenAI 测试推理强度固定为 {{ setting.test_type === 'tibo' ? 'xhigh' : 'low' }}。</span>
          <span v-if="setting.test_type === 'pelican' && setting.config.account_scope !== 'oauth'" class="mt-1 block text-xs text-gray-500">自动测试优先使用这里填写的模型，跳过不支持该模型的 API Key 账号。留空时优先使用账号映射中的文本模型，否则沿用手动测试默认值。</span>
        </label>
        <label class="block text-sm">{{ setting.test_type === 'pelican' ? '生成超时' : '超时' }}（秒）
          <input v-model.number="setting.config.timeout_seconds" type="number" class="input mt-2" min="30" :max="setting.test_type === 'pelican' ? 1200 : 600" required />
          <span v-if="setting.test_type === 'pelican'" class="mt-1 block text-xs text-gray-500">默认 600 秒，最长 1200 秒。视觉评分另计，最多 120 秒。</span>
        </label>
        <label class="block text-sm sm:col-span-2">测试题目<textarea v-model="setting.config.prompt" class="input mt-2 min-h-32" maxlength="16000" required /></label>
        <label class="block text-sm">评分规则<select v-model="setting.config.evaluator" class="input mt-2" :disabled="setting.config.visual_judge_enabled"><option value="svg_structure">SVG 结构校验</option><option value="exact_answer">标准答案校验</option><option value="tibo_answer">tibo True/False</option></select></label>
        <template v-if="setting.config.evaluator === 'exact_answer'">
          <label class="block text-sm">标准答案<input v-model="setting.config.expected_answer" class="input mt-2" maxlength="200" required /></label>
          <label class="block text-sm">答案类型<select v-model="setting.config.answer_type" class="input mt-2"><option value="auto">自动识别数值或文本</option><option value="number">数值等价比较</option><option value="text">文本比较</option></select></label>
          <label class="block text-sm">单位规则<select v-model="setting.config.answer_unit_mode" class="input mt-2"><option value="none">不接受单位</option><option value="configured">只接受指定单位</option><option value="legacy">沿用旧题兼容规则</option></select></label>
          <label v-if="setting.config.answer_unit_mode !== 'none'" class="block text-sm">允许的数值单位<input v-model.trim="setting.config.answer_unit" class="input mt-2" maxlength="32" :required="setting.config.answer_unit_mode === 'configured'" placeholder="例如：颗（也接受颗糖）" /><span v-if="setting.config.answer_unit_mode === 'legacy'" class="mt-1 block text-xs text-gray-500">旧糖果题留空时兼容“颗”；选择“不接受单位”可明确关闭。</span></label>
          <label class="block text-sm">独立格式要求<select v-model="setting.config.answer_format" class="input mt-2"><option value="answer_line">唯一末行 ANSWER: 答案</option><option value="free_text">不要求固定格式</option></select></label>
        </template>
      </div>
      <p class="mt-3 text-xs leading-relaxed text-gray-500">{{ evaluatorHint(setting.config.evaluator) }}</p>
      <details class="mt-4 rounded-xl bg-gray-50 p-4 dark:bg-dark-900">
        <summary class="cursor-pointer text-sm">粘贴答复试判（使用当前草稿，不调用模型）</summary>
        <textarea v-model="trialOutputs[setting.test_type]" class="input mt-3 min-h-24" maxlength="131072" placeholder="粘贴模型答复或 SVG" />
        <button type="button" class="btn btn-secondary mt-2" :disabled="!!previewing || !trialOutputs[setting.test_type]" @click="preview(setting)">{{ previewing === setting.test_type ? '正在试判…' : '试判当前答复' }}</button>
        <div v-if="previews[setting.test_type]" class="mt-3 space-y-3">
          <TestAssessment :assessment="previews[setting.test_type]?.evaluation" :status="previews[setting.test_type]?.status" />
          <TestGeneratedImage v-if="previews[setting.test_type]?.result_image" :source="previews[setting.test_type]?.result_image" />
        </div>
      </details>
      <p v-if="errors[setting.test_type]" class="mt-3 text-sm text-red-600" role="alert">{{ errors[setting.test_type] }}</p>
      <div class="mt-4 flex items-center justify-end gap-3"><span v-if="saved === setting.test_type" class="text-sm text-emerald-600">已保存</span><button class="btn btn-primary" :disabled="!!saving">{{ saving === setting.test_type ? '保存中…' : '保存设置' }}</button></div>
      </fieldset>
    </form>
  </div>
</template>
<script setup lang="ts">
import { ref, watch } from 'vue'
import { intelligentTestsAPI, type TestSetting, type TestRecord } from '@/api/intelligentTests'
import { extractApiErrorMessage } from '@/utils/apiError'
import { testName } from './display'
import { usePelicanStore } from '@/stores/pelican'
import TestAssessment from './TestAssessment.vue'
import TestGeneratedImage from './TestGeneratedImage.vue'
function evaluatorHint(evaluator?: string) {
  if (evaluator === 'svg_structure') return '安全展示生成的 SVG，检查基本结构，不为图像内容或模型能力打分。'
  if (evaluator === 'tibo_answer') return '与路由探测同一道题，只看 True / False 答案。'
  return 'B 方案分别判断答案和格式。12、12.0、全角数字及允许单位可数值等价；Markdown 和格式差异不扣答案分。多个冲突答案显示无法判定。仅检查最终答案，不验证完整推导。修改题目时请同步标准答案与单位。'
}
const props = withDefaults(defineProps<{ settings: TestSetting[]; groups?: { id: number; name: string; status?: string }[]; groupsLoading?: boolean }>(), { groups: () => [], groupsLoading: false })
const pelican = usePelicanStore()
const emit = defineEmits<{ saved: [setting: TestSetting] }>()
const drafts = ref<TestSetting[]>([]), saving = ref(''), saved = ref(''), errors = ref<Record<string, string>>({})
const dirty = new Set<string>()
const accountScopes = [
  { value: 'both', label: '两者都选' },
  { value: 'oauth', label: '仅 OAuth（含 Setup Token）' },
  { value: 'apikey', label: '仅 API Key' }
] as const
function animalNames(setting: TestSetting) {
  return [...new Set((setting.config.animals || '').split(/[，,、;；\s]+/).filter(Boolean))]
}
function animalMode(setting: TestSetting) {
  const names = animalNames(setting)
  if (!names.length) return '当前使用默认名单随机抽取'
  return names.length === 1 ? `每次固定测试「${names[0]}」` : `从填写的 ${names.length} 种动物中随机抽取，避免连续重复`
}
function setAnimals(setting: TestSetting, animals: string) {
  setting.config.animals = animals
  markDirty(setting.test_type)
}
function toggleAnimal(setting: TestSetting, animal: string) {
  const names = animalNames(setting)
  setAnimals(setting, (names.includes(animal) ? names.filter(name => name !== animal) : [...names, animal]).join('、'))
}
const trialOutputs = ref<Record<string, string>>({}), previews = ref<Record<string, TestRecord | undefined>>({}), previewing = ref('')
function markDirty(type: string) { dirty.add(type); saved.value = ''; previews.value[type] = undefined }
// Suggestions remain editable; explicit choices are preserved by the runner.
const modelSuggestions = ['gpt-6-astra', 'gpt-5.2', 'gpt-5.3-codex', 'gpt-5.4', 'gpt-5.5', 'claude-sonnet-4-5-20250929', 'gemini-2.0-flash']
function configureVisualJudge(setting: TestSetting) {
  if (!setting.config.visual_judge_enabled) return
  setting.config.evaluator = 'svg_structure'
  setting.config.visual_pass_score ||= 70
}
watch(() => props.settings, value => {
  drafts.value = value.map(item => {
    const existing = drafts.value.find(draft => draft.test_type === item.test_type)
    if (existing && dirty.has(item.test_type)) return existing
    const config: TestSetting['config'] = { schedule_enabled: false, group_id: 0, answer_type: 'auto', answer_format: 'answer_line', answer_unit_mode: item.config.answer_unit ? 'configured' : 'legacy', ...item.config }
    if (item.test_type === 'pelican') config.account_scope ||= 'both'
    return { ...item, config }
  })
}, { immediate: true, deep: true })
async function preview(setting: TestSetting) {
  if (previewing.value) return
  const type = setting.test_type, output = trialOutputs.value[type] || '', config = { ...setting.config }
  previewing.value = type; errors.value[type] = ''
  try {
    const result = await intelligentTestsAPI.previewEvaluation(output, config)
    if (output === trialOutputs.value[type] && JSON.stringify(config) === JSON.stringify(setting.config)) previews.value[type] = result
  } catch (err) { errors.value[type] = extractApiErrorMessage(err, '试判失败') }
  finally { previewing.value = '' }
}
async function save(setting: TestSetting) {
  if (saving.value) return
  if (setting.test_type === 'pelican' && setting.enabled && setting.config.schedule_enabled && !setting.config.group_id) {
    errors.value[setting.test_type] = '请选择自动测试使用的分组'
    return
  }
  const snapshot: TestSetting = { ...setting, config: { ...setting.config } }
  if (setting.test_type === 'pelican') snapshot.config.animals = animalNames(setting).join('、')
  saving.value = setting.test_type; saved.value = ''; errors.value[setting.test_type] = ''
  try {
    const result = await intelligentTestsAPI.saveSetting(snapshot)
    if (snapshot.test_type === 'pelican') pelican.setVisible(snapshot.enabled && snapshot.user_visible)
    dirty.delete(snapshot.test_type); saved.value = snapshot.test_type; emit('saved', result)
  }
  catch (error) { errors.value[setting.test_type] = extractApiErrorMessage(error, '设置保存失败') }
  finally { saving.value = '' }
}
</script>
