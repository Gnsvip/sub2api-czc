import { defineComponent } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import {
  BUILTIN_PLATFORM_CATALOG,
  resetPlatformCatalog,
  setPlatformCatalog,
} from '@/constants/platformCatalog'

const {
  createAccountMock,
  probeUpstreamBillingMock,
  previewUpstreamGroup,
  syncUpstreamModelsMock,
  showWarningMock,
  importCodexSessionMock,
  createOpenAICodexPATMock,
  generateAuthUrlMock,
  exchangeCodeMock,
  refreshOpenAITokenMock,
  authIsSimpleMode,
  authUser,
  createCodexLoginMock,
  getCodexLoginStatusMock,
  saveCodexLoginMock,
  runCodexLoginMock,
} = vi.hoisted(() => ({
  createAccountMock: vi.fn(),
  probeUpstreamBillingMock: vi.fn(),
  previewUpstreamGroup: vi.fn(),
  syncUpstreamModelsMock: vi.fn(),
  showWarningMock: vi.fn(),
  importCodexSessionMock: vi.fn(),
  createOpenAICodexPATMock: vi.fn(),
  generateAuthUrlMock: vi.fn(),
  exchangeCodeMock: vi.fn(),
  refreshOpenAITokenMock: vi.fn(),
  authIsSimpleMode: { value: true },
  authUser: { value: undefined as { id: number } | undefined },
  createCodexLoginMock: vi.fn(),
  getCodexLoginStatusMock: vi.fn(),
  saveCodexLoginMock: vi.fn(),
  runCodexLoginMock: vi.fn(),
}))

vi.mock('@/stores/app', () => ({
  useAppStore: () => ({
    showError: vi.fn(),
    showSuccess: vi.fn(),
    showWarning: showWarningMock,
  }),
}))

vi.mock('@/stores/auth', () => ({
  useAuthStore: () => ({
    get user() { return authUser.value },
    get isSimpleMode() {
      return authIsSimpleMode.value
    },
  }),
}))

vi.mock('@/api/admin/codexLogin', async (importOriginal) => ({
  ...await importOriginal<typeof import('@/api/admin/codexLogin')>(),
  createCodexLoginAccounts: createCodexLoginMock,
  getCodexLoginStatus: getCodexLoginStatusMock,
  saveCodexLogin: saveCodexLoginMock,
  runCodexLogin: runCodexLoginMock,
}))

vi.mock('@/api/admin', () => ({
  adminAPI: {
    accounts: {
      create: createAccountMock,
      probeUpstreamBilling: probeUpstreamBillingMock,
      previewUpstreamGroup,
      syncUpstreamModels: syncUpstreamModelsMock,
      checkMixedChannelRisk: vi.fn().mockResolvedValue({ has_risk: false }),
      importCodexSession: importCodexSessionMock,
      createOpenAICodexPAT: createOpenAICodexPATMock,
      generateAuthUrl: generateAuthUrlMock,
      exchangeCode: exchangeCodeMock,
      refreshOpenAIToken: refreshOpenAITokenMock,
    },
    antigravity: {
      refreshAntigravityToken: vi.fn().mockResolvedValue({ access_token: 'test-access-token' }),
    },
    settings: {
      getWebSearchEmulationConfig: vi.fn().mockResolvedValue({ enabled: false, providers: [] }),
      getSettings: vi.fn().mockResolvedValue({}),
    },
    tlsFingerprintProfiles: {
      list: vi.fn().mockResolvedValue([]),
    },
  },
}))

vi.mock('vue-i18n', async () => {
  const actual = await vi.importActual<typeof import('vue-i18n')>('vue-i18n')
  return {
    ...actual,
    useI18n: () => ({ t: (key: string) => key }),
  }
})

import CreateAccountModal from '../CreateAccountModal.vue'
import CodexAutomaticAuthorization from '../CodexAutomaticAuthorization.vue'
import CodexLoginSettings from '../CodexLoginSettings.vue'
import { codexLoginTaskLabel } from '@/api/admin/codexLogin'
import { readAccountCreationDefaults, writeAccountCreationDefaults } from '../accountCreationDefaults'

const BaseDialogStub = defineComponent({
  name: 'BaseDialog',
  props: { show: { type: Boolean, default: false } },
  template: '<div v-if="show"><slot /><slot name="footer" /></div>',
})

const OAuthAuthorizationFlowStub = defineComponent({
  name: 'OAuthAuthorizationFlow',
  props: {
    showManualOption: Boolean,
    showCodexSessionImportOption: Boolean,
    showAgentIdentityOption: Boolean,
    showCodexPatOption: Boolean,
    initialInputMethod: String,
  },
  data: () => ({ inputMethod: 'manual', authCode: 'authorization-code', oauthState: 'oauth-state' }),
  emits: ['import-codex-session', 'import-codex-pat', 'generate-url', 'validate-refresh-token', 'validate-mobile-refresh-token'],
  template: `
    <div>
      <button data-testid="import-codex-session" @click="$emit('import-codex-session', 'session-json')">session</button>
      <button data-testid="import-codex-pat" @click="$emit('import-codex-pat', 'pat-token')">pat</button>
    </div>
  `,
})

const GroupSelectorStub = defineComponent({
  name: 'GroupSelector',
  props: {
    modelValue: {
      type: Array,
      default: () => [],
    },
  },
  emits: ['update:modelValue'],
  template: `
    <button
      type="button"
      data-testid="select-pricing-groups"
      @click="$emit('update:modelValue', [1, 2])"
    >
      groups
    </button>
  `,
})

const ModelWhitelistSelectorStub = defineComponent({
  name: 'ModelWhitelistSelector',
  props: {
    modelValue: {
      type: Array,
      default: () => [],
    },
    platform: String,
    syncCredentials: Object,
  },
  emits: ['update:modelValue', 'upstream-synced'],
  template: `<button
    type="button"
    data-testid="model-whitelist-selector"
    @click="$emit('update:modelValue', ['public-glm']); $emit('upstream-synced')"
  >models</button>`,
})

function mountModal(groups: any[] = [], proxies: any[] = [], attachTo?: HTMLElement) {
  return mount(CreateAccountModal, {
    attachTo,
    props: { show: true, proxies, groups },
    global: {
      stubs: {
        BaseDialog: BaseDialogStub,
        OAuthAuthorizationFlow: OAuthAuthorizationFlowStub,
        ConfirmDialog: true,
        Select: true,
        Icon: true,
        PlatformIcon: true,
        ProxySelector: true,
        ProxyAdBanner: true,
        GroupSelector: GroupSelectorStub,
        ModelWhitelistSelector: ModelWhitelistSelectorStub,
        QuotaLimitCard: true,
      },
    },
  })
}

async function selectButtonByText(wrapper: ReturnType<typeof mountModal>, text: string) {
  const button = wrapper.findAll('button').find((candidate) => candidate.text().includes(text))
  expect(button).toBeDefined()
  await button?.trigger('click')
}

async function submitApiKeyAccount(
  platform: 'openai' | 'anthropic',
  enableLongContextBilling = false,
  disableUpstreamBillingProbe = false
) {
  const wrapper = mountModal()
  await selectButtonByText(wrapper, platform === 'openai' ? 'OpenAI' : 'Anthropic')
  if (platform === 'anthropic') await selectButtonByText(wrapper, 'admin.accounts.claudeConsole')
  if (platform === 'openai') {
    await selectButtonByText(wrapper, 'API Key')
  }
  await wrapper.get('form#create-account-form input[type="text"]').setValue(`${platform} account`)
  await wrapper.get('form#create-account-form input[type="password"]').setValue('test-api-key')
  if (enableLongContextBilling) {
    await wrapper.get('[data-testid="openai-long-context-billing-toggle"]').trigger('click')
  }
  if (disableUpstreamBillingProbe) {
    await wrapper.get('[data-testid="upstream-billing-auto-probe"]').trigger('click')
  }
  await wrapper.get('form#create-account-form').trigger('submit.prevent')
  await flushPromises()
  return wrapper
}

async function openCodexImportStep(toggleClicks = 0) {
  const wrapper = mountModal()
  await selectButtonByText(wrapper, 'OpenAI')
  for (let click = 0; click < toggleClicks; click += 1) {
    await wrapper.get('[data-testid="openai-long-context-billing-toggle"]').trigger('click')
  }
  await wrapper.get('form#create-account-form input[type="text"]').setValue('Codex import')
  await wrapper.get('form#create-account-form').trigger('submit.prevent')
  return wrapper
}

type OpenAICreateMethod = 'code' | 'refresh-token' | 'mobile-refresh-token' | 'session' | 'pat' | 'agent-identity'

async function submitOpenAIOAuthMethod(wrapper: ReturnType<typeof mountModal>, method: OpenAICreateMethod) {
  const flow = wrapper.getComponent(OAuthAuthorizationFlowStub)
  if (method === 'code') {
    flow.vm.$emit('generate-url')
    await flushPromises()
    await selectButtonByText(wrapper, 'admin.accounts.oauth.completeAuth')
  } else if (method === 'refresh-token' || method === 'mobile-refresh-token') {
    flow.vm.$emit(method === 'refresh-token' ? 'validate-refresh-token' : 'validate-mobile-refresh-token', 'refresh-token')
  } else if (method === 'pat') {
    flow.vm.$emit('import-codex-pat', 'pat-token')
  } else {
    if (method === 'agent-identity') flow.vm.inputMethod = 'agent_identity'
    flow.vm.$emit('import-codex-session', method === 'agent-identity'
      ? JSON.stringify({ auth_mode: 'agentIdentity', agent_identity: { agent_runtime_id: 'runtime' } })
      : 'session-json')
  }
  await flushPromises()
  const mock = method === 'pat' ? createOpenAICodexPATMock
    : method === 'session' || method === 'agent-identity' ? importCodexSessionMock : createAccountMock
  expect(mock).toHaveBeenCalledTimes(1)
  return mock.mock.calls[0]?.[0]
}

describe('Codex automatic authorization and remembered settings', () => {
  it.each([
    ['succeeded', '已授权'],
    ['succeeded_personal_workspace_only', '已授权 · 仅个人工作区'],
    ['succeeded_astra_degraded', '已授权 · 降智'],
    ['succeeded_astra_unknown', '已授权 · 检测未完成，未恢复调度'],
    ['succeeded_free_plan', '已授权 · Free 套餐'],
    ['succeeded_personal_workspace_only_free_plan', '已授权 · Free 套餐'],
    ['succeeded_personal_workspace_only_astra_degraded', '已授权 · 仅个人工作区 · 降智'],
    ['succeeded_personal_workspace_astra_unknown', '已授权 · 个人工作区 · 检测未完成，未恢复调度'],
  ])('shows the authorization and scheduling outcome for %s', (stage, label) => {
    expect(codexLoginTaskLabel({ id: 9, account_id: 42, status: 'succeeded', stage })).toBe(label)
  })

  const runtime = { mode: 'managed', state: 'running' }
  const config = { enabled: false, login_email: 'example@example.com', password_configured: true, totp_configured: true, revision: 1 }
  beforeEach(() => {
    authUser.value = { id: 7 }
    authIsSimpleMode.value = false
    localStorage.clear()
    createAccountMock.mockReset()
    createCodexLoginMock.mockReset().mockResolvedValue({ results: [{ line: 1, email: 'example@example.com', account_id: 42, task: { id: 9, account_id: 42, status: 'queued', stage: 'queued' } }], runtime })
    getCodexLoginStatusMock.mockReset().mockResolvedValue({ config, task: { id: 9, account_id: 42, status: 'succeeded', stage: 'succeeded' }, runtime })
    saveCodexLoginMock.mockReset().mockResolvedValue({ config, task: null, runtime })
    runCodexLoginMock.mockReset().mockResolvedValue({ id: 9, account_id: 42, status: 'queued', stage: 'queued' })
  })
  afterEach(() => { authUser.value = undefined; localStorage.clear(); vi.useRealTimers() })

  it('opens with OpenAI first and selected again after reopening', async () => {
    const wrapper = mountModal()
    await flushPromises()
    const first = () => wrapper.get('[data-tour="account-form-platform"]').findAll('button')[0]!
    expect(first().text()).toBe('OpenAI')
    expect(first().classes()).toContain('text-green-600')
    expect(wrapper.find('[data-testid="openai-automatic-mode"]').exists()).toBe(true)
    await selectButtonByText(wrapper, 'Anthropic')
    await wrapper.setProps({ show: false })
    await wrapper.setProps({ show: true })
    await flushPromises()
    expect(first().classes()).toContain('text-green-600')
    wrapper.unmount()
  })

  it('keeps only non-secret defaults, separated by administrator and platform', () => {
    const value = { group_ids: [1, 2, 2, -1], proxy_ids: [8], concurrency: 25, priority: 3, authorization_mode: 'automatic' as const, password: 'never-store-password', totp_secret: 'never-store-totp' }
    writeAccountCreationDefaults(7, 'openai', 'oauth', true, value)
    expect(readAccountCreationDefaults(7, 'openai', 'oauth').settings).toEqual({ group_ids: [1, 2], proxy_ids: [8], concurrency: 25, priority: 3, authorization_mode: 'automatic' })
    expect(readAccountCreationDefaults(8, 'openai', 'oauth').settings).toBeUndefined()
    expect(readAccountCreationDefaults(7, 'anthropic', 'oauth').settings).toBeUndefined()
    expect(readAccountCreationDefaults(7, 'openai', 'apikey').settings).toBeUndefined()
    expect(localStorage.getItem('sub2api.account-create.v1.7.openai.oauth')).not.toContain('never-store')
    localStorage.setItem('sub2api.account-create.v1.7.openai.oauth', JSON.stringify({ ...value, authorization_mode: 'invalid-mode' }))
    expect(readAccountCreationDefaults(7, 'openai', 'oauth').settings?.authorization_mode).toBeUndefined()
    writeAccountCreationDefaults(7, 'openai', 'oauth', false, value)
    expect(readAccountCreationDefaults(7, 'openai', 'oauth')).toEqual({ remember: false })
    expect(localStorage.getItem('sub2api.account-create.v1.7.openai.oauth')).toBe('{"remember":false}')
    localStorage.setItem('sub2api.account-create.v1.7.openai.oauth', '{invalid json')
    expect(readAccountCreationDefaults(7, 'openai', 'oauth')).toEqual({ remember: true })
  })

  it('keeps compatible Gemini group preferences separate from ordinary OpenAI keys', async () => {
    const groups = [
      { id: 66, name: 'Images', platform: 'openai', status: 'active' },
      { id: 99, name: 'Gemini', platform: 'gemini', status: 'active' }
    ]
    const prefs = { group_ids: [66], proxy_ids: [], concurrency: 4, priority: 1 }
    writeAccountCreationDefaults(7, 'openai', 'apikey', true, prefs)
    for (const expected of [[], [99]]) {
      const wrapper = mountModal(groups)
      await selectButtonByText(wrapper, 'Gemini')
      await wrapper.get('[data-testid="gemini-openai-compatible"]').trigger('click')
      await flushPromises()
      expect(wrapper.getComponent(GroupSelectorStub).props('modelValue')).toEqual(expected)
      wrapper.unmount()
      writeAccountCreationDefaults(7, 'gemini-openai', 'apikey', true, { ...prefs, group_ids: [99] })
    }
    expect(readAccountCreationDefaults(7, 'openai', 'apikey').settings?.group_ids).toEqual([66])
  })

  it('restores available groups after asynchronous loading and honors clearing', async () => {
    writeAccountCreationDefaults(7, 'openai', 'oauth', true, { group_ids: [1, 2, 3, 404], proxy_ids: [8, 9], concurrency: 27, priority: 4 })
    // Keep computed visibility live in jsdom while v-show toggles the settings.
    const wrapper = mountModal([], [], document.body)
    await selectButtonByText(wrapper, 'OpenAI')
    await wrapper.get('[data-testid="openai-automatic-mode"]').trigger('click')
    expect(readAccountCreationDefaults(7, 'openai', 'oauth').settings).toMatchObject({
      group_ids: [1, 2, 3, 404], proxy_ids: [8, 9], authorization_mode: 'automatic',
    })
    await wrapper.setProps({
      groups: [{ id: 1, name: 'GPT', platform: 'openai', status: 'active' }, { id: 2, name: 'Disabled', platform: 'openai', status: 'inactive' }, { id: 3, name: 'Claude', platform: 'anthropic', status: 'active' }] as any,
      proxies: [{ id: 8, name: 'Proxy', status: 'active' }, { id: 9, name: 'Disabled', status: 'inactive' }] as any,
    })
    expect(wrapper.getComponent(GroupSelectorStub).props('modelValue')).toEqual([1])
    await flushPromises()
    const automatic = wrapper.getComponent(CodexAutomaticAuthorization)
    expect(automatic.props('options')).toMatchObject({ group_ids: [1], proxy_ids: [8], concurrency: 27, priority: 4 })
    expect(wrapper.get('[data-testid="automatic-settings-summary"]').text()).toBe('GPT · 1 个代理 · 并发 27 · 优先级 4')
    expect(wrapper.get('#account-creation-settings').isVisible()).toBe(false)
    expect(wrapper.find('[data-tour="account-form-submit"]').exists()).toBe(false)
    await wrapper.get('[data-testid="automatic-settings-toggle"]').trigger('click')
    expect(wrapper.get('#account-creation-settings').isVisible()).toBe(true)
    expect(wrapper.get('[data-testid="automatic-settings-toggle"]').attributes('aria-expanded')).toBe('true')
    await wrapper.get('[data-testid="automatic-settings-toggle"]').trigger('click')
    expect(wrapper.get('#account-creation-settings').isVisible()).toBe(false)
    wrapper.unmount()

    const reopened = mountModal([{ id: 1, name: 'GPT', platform: 'openai', status: 'active' }])
    await selectButtonByText(reopened, 'OpenAI')
    expect(reopened.getComponent(GroupSelectorStub).props('modelValue')).toEqual([1])
    expect(reopened.findComponent(CodexAutomaticAuthorization).exists()).toBe(true)
    expect(reopened.get('#account-creation-settings').isVisible()).toBe(false)
    await selectButtonByText(reopened, '清除已记住设置')
    expect(readAccountCreationDefaults(7, 'openai', 'oauth')).toEqual({ remember: false })
    reopened.unmount()
  })

  it('queues automatic login with selected settings, clears pasted secrets and stops polling when closed', async () => {
    vi.useFakeTimers()
    const wrapper = mountModal([{ id: 1, name: 'GPT', platform: 'openai', status: 'active' }, { id: 2, name: 'Other GPT', platform: 'openai', status: 'active' }])
    await selectButtonByText(wrapper, 'OpenAI')
    await wrapper.get('[data-testid="select-pricing-groups"]').trigger('click')
    await wrapper.get('[data-testid="openai-automatic-mode"]').trigger('click')
    await flushPromises()
    expect(wrapper.findAll('[data-testid="codex-login-submit"]')).toHaveLength(1)
    expect(wrapper.get('[data-testid="codex-login-submit"]').attributes('disabled')).toBeDefined()
    const pasted = 'example@example.com----synthetic-password----JBSWY3DPEHPK3PXP'
    await wrapper.get('[data-testid="codex-login-content"]').setValue(pasted)
    await wrapper.get('[data-testid="codex-login-submit"]').trigger('click')
    await flushPromises()
    expect(createCodexLoginMock).toHaveBeenCalledWith(expect.objectContaining({ group_ids: [1, 2], concurrency: 50 }), pasted, true)
    expect(createAccountMock).not.toHaveBeenCalled()
    expect((wrapper.get('[data-testid="codex-login-content"]').element as HTMLTextAreaElement).value).toBe('')
    expect(localStorage.getItem('sub2api.account-create.v1.7.openai.oauth')).not.toContain('synthetic-password')
    expect(readAccountCreationDefaults(7, 'openai', 'oauth').settings?.group_ids).toEqual([1, 2])
    expect(readAccountCreationDefaults(7, 'openai', 'oauth').settings?.authorization_mode).toBe('automatic')
    await vi.advanceTimersByTimeAsync(1500)
    expect(wrapper.text()).toContain('已授权')
    wrapper.unmount()
    const calls = getCodexLoginStatusMock.mock.calls.length
    await vi.advanceTimersByTimeAsync(10000)
    expect(getCodexLoginStatusMock).toHaveBeenCalledTimes(calls)
  })

  it('defaults new automatic accounts to recovery enabled and permits opting out', async () => {
    const wrapper = mount(CodexAutomaticAuthorization, { props: { options: { group_ids: [], proxy_ids: [], concurrency: 50, priority: 1 } } })
    const checkbox = wrapper.get('input[type="checkbox"]')
    expect((checkbox.element as HTMLInputElement).checked).toBe(true)
    await checkbox.setValue(false)
    const content = 'example@example.com----synthetic-password----'
    await wrapper.get('textarea').setValue(content)
    await wrapper.get('[data-testid="codex-preferred-workspace"]').setValue(' workspace-id ')
    await wrapper.get('button').trigger('click')
    await flushPromises()
    expect(createCodexLoginMock).toHaveBeenCalledWith(expect.objectContaining({ preferred_workspace_id: 'workspace-id' }), content, false)
    wrapper.unmount()
  })

  it.each([true, false])('keeps an existing recovery choice of %s when editing', async (enabled) => {
    const savedState = { config: { ...config, enabled, preferred_workspace_id: 'workspace-id' }, task: null, runtime }
    getCodexLoginStatusMock.mockResolvedValue(savedState)
    saveCodexLoginMock.mockResolvedValue(savedState)
    const wrapper = mount(CodexLoginSettings, { props: { accountId: 42 } })
    const details = wrapper.get('details')
    ;(details.element as HTMLDetailsElement).open = true
    await details.trigger('toggle')
    await flushPromises()
    expect((wrapper.findAll('input[type="checkbox"]')[0]!.element as HTMLInputElement).checked).toBe(enabled)
    await wrapper.get('[data-testid="codex-login-save"]').trigger('click')
    await flushPromises()
    expect(saveCodexLoginMock).toHaveBeenCalledWith(42, expect.objectContaining({ enabled, revision: 1, preferred_workspace_id: 'workspace-id' }))
    expect(runCodexLoginMock).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  it('offers an expiry on the automatic authorization page without expanding settings', async () => {
    const wrapper = mountModal([], [], document.body)
    expect(wrapper.get('[data-testid="codex-account-expiry"]').text()).toContain('到期后仍可调用')
    expect(wrapper.findAll('input[type="datetime-local"]')).toHaveLength(1)
    await wrapper.get('[data-testid="openai-automatic-mode"]').trigger('click')
    const expiry = wrapper.get('[data-testid="codex-expiry-input"]')
    expect(expiry.isVisible()).toBe(true)
    expect(wrapper.findAll('input[type="datetime-local"]')).toHaveLength(1)
    await expiry.setValue('2030-04-15T09:20')
    await wrapper.get('[data-testid="codex-login-content"]').setValue('example@example.com----synthetic-password----')
    await wrapper.get('[data-testid="codex-login-submit"]').trigger('click')
    await flushPromises()
    expect(createCodexLoginMock).toHaveBeenCalledWith(expect.objectContaining({
      expires_at: new Date('2030-04-15T09:20').getTime() / 1000,
      auto_pause_on_expired: false,
    }), expect.any(String), true)
    expect(readAccountCreationDefaults(7, 'openai', 'oauth').settings).not.toHaveProperty('expires_at')
    wrapper.unmount()
  })

  it('edits and clears the authorization expiry while leaving an untouched date unchanged', async () => {
    const savedDate = new Date('2030-04-15T09:20').getTime() / 1000
    const savedState = { config, task: null, runtime, expires_at: savedDate, auto_pause_on_expired: true }
    getCodexLoginStatusMock.mockResolvedValue(savedState)
    saveCodexLoginMock.mockImplementation(async (_id, input) => ({ ...savedState, expires_at: input.expires_at === undefined ? savedDate : input.expires_at || null, auto_pause_on_expired: input.expires_at === undefined }))
    const wrapper = mount(CodexLoginSettings, { props: { accountId: 42 } })
    const details = wrapper.get('details')
    ;(details.element as HTMLDetailsElement).open = true
    await details.trigger('toggle')
    await flushPromises()
    expect(wrapper.get<HTMLInputElement>('[data-testid="codex-expiry-input"]').element.value).toBe('2030-04-15T09:20')
    expect(wrapper.get('[data-testid="codex-account-expiry"]').text()).toContain('到期后停止调度')
    await wrapper.get('[data-testid="codex-login-save"]').trigger('click')
    await flushPromises()
    expect(saveCodexLoginMock.mock.calls[0][1]).not.toHaveProperty('expires_at')
    await wrapper.get('[data-testid="codex-expiry-input"]').setValue('2030-05-16T10:30')
    expect(wrapper.get('[data-testid="codex-account-expiry"]').text()).toContain('到期后仍可调用')
    await wrapper.get('[data-testid="codex-login-save"]').trigger('click')
    await flushPromises()
    expect(saveCodexLoginMock.mock.calls[1][1].expires_at).toBe(new Date('2030-05-16T10:30').getTime() / 1000)
    expect(wrapper.emitted('expiry-saved')?.[0]).toEqual([new Date('2030-05-16T10:30').getTime() / 1000])
    await wrapper.get('[data-testid="codex-expiry-input"]').setValue('')
    await wrapper.get('[data-testid="codex-login-save"]').trigger('click')
    await flushPromises()
    expect(saveCodexLoginMock.mock.calls[2][1].expires_at).toBe(0)
    expect(wrapper.emitted('expiry-saved')?.[1]).toEqual([null])
    expect(runCodexLoginMock).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  it('blocks duplicate footer and form submissions while automatic creation is pending', async () => {
    let finish!: (value: unknown) => void
    createCodexLoginMock.mockReturnValueOnce(new Promise(resolve => { finish = resolve }))
    const wrapper = mountModal()
    await selectButtonByText(wrapper, 'OpenAI')
    await wrapper.get('[data-testid="openai-automatic-mode"]').trigger('click')
    await wrapper.get('[data-testid="codex-login-content"]').setValue('example@example.com----synthetic-password----')
    await wrapper.get('[data-testid="codex-login-submit"]').trigger('click')
    expect(wrapper.get('[data-testid="codex-login-submit"]').attributes('disabled')).toBeDefined()
    expect(wrapper.get('[data-testid="openai-manual-mode"]').attributes('disabled')).toBeDefined()
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    expect(createCodexLoginMock).toHaveBeenCalledTimes(1)
    expect(createAccountMock).not.toHaveBeenCalled()
    finish({ results: [], runtime })
    await flushPromises()
    expect((wrapper.get('[data-testid="codex-login-content"]').element as HTMLTextAreaElement).value).toBe('')
    wrapper.unmount()
  })

  it('clears pasted credentials when switching to manual authorization and restores the manual flow', async () => {
    const wrapper = mountModal()
    await selectButtonByText(wrapper, 'OpenAI')
    await wrapper.get('[data-testid="openai-automatic-mode"]').trigger('click')
    await wrapper.get('[data-testid="codex-login-content"]').setValue('example@example.com----synthetic-password----JBSWY3DPEHPK3PXP')
    await wrapper.get('[data-testid="openai-manual-mode"]').trigger('click')
    expect(wrapper.findComponent(CodexAutomaticAuthorization).exists()).toBe(false)
    expect(wrapper.get('#account-creation-settings').isVisible()).toBe(true)
    expect(wrapper.get('[data-tour="account-form-submit"]').text()).toBe('common.next')
    await wrapper.get('[data-testid="openai-automatic-mode"]').trigger('click')
    expect((wrapper.get('[data-testid="codex-login-content"]').element as HTMLTextAreaElement).value).toBe('')
    await wrapper.get('[data-testid="openai-manual-mode"]').trigger('click')
    expect(readAccountCreationDefaults(7, 'openai', 'oauth').settings?.authorization_mode).toBe('manual')
    await wrapper.get('[data-tour="account-form-name"]').setValue('Manual authorization')
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    expect(wrapper.findComponent(OAuthAuthorizationFlowStub).exists()).toBe(true)
    expect(createCodexLoginMock).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  it.each([
    ['totp_rejected', '2FA 验证失败，请检查 TOTP 密钥'],
    ['phone_verification_required', '需要接码'],
    ['additional_verification', '需要额外验证'],
    ['identity_mismatch', '登录身份或所选工作区校验失败'],
    ['security_check', '登录被上游安全校验拦截，请通过账号菜单“重新授权”完成验证'],
    ['workspace_unavailable', '未找到可用或指定的工作区，请检查设置或手动授权'],
    ['workspace_selection_required', '请明确选择工作空间后重新授权'],
    ['workspace_plan_pending', '工作空间或套餐待确认，未更新账号'],
    ['browser_unavailable', '旧版浏览器授权失败，请重新发起授权'],
    ['browser_start_failed', '旧版浏览器授权失败，请重新发起授权'],
  ])('shows the specific %s failure without claiming authorization succeeded', async (code, message) => {
    createCodexLoginMock.mockResolvedValueOnce({ results: [{ line: 1, email: 'example@example.com', account_id: 42, task: { id: 9, account_id: 42, status: 'failed', stage: 'failed', error_code: code } }], runtime })
    const wrapper = mount(CodexAutomaticAuthorization, { props: { options: { group_ids: [], proxy_ids: [], concurrency: 50, priority: 1 } } })
    await wrapper.get('textarea').setValue('example@example.com----synthetic-password----JBSWY3DPEHPK3PXP')
    await wrapper.get('[data-testid="codex-login-submit"]').trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain(message)
    if (code === 'phone_verification_required') {
      expect(wrapper.text()).not.toMatch(/人工|手动|前往网站|去网站|重新授权/)
    }
    expect(wrapper.text()).toContain('授权失败')
    expect(wrapper.text()).not.toContain('已授权')
    wrapper.unmount()
  })

  it.each([
    ['succeeded_personal_workspace_only', '已授权 · 仅个人工作区'],
    ['succeeded_personal_workspace', '已授权 · 个人工作区'],
    ['succeeded_free_plan', '已授权 · Free 套餐'],
  ])('shows the %s result as a successful authorization with the correct workspace notice', async (stage, label) => {
    createCodexLoginMock.mockResolvedValueOnce({ results: [{ line: 1, email: 'example@example.com', account_id: 42, task: { id: 9, account_id: 42, status: 'succeeded', stage } }], runtime })
    const wrapper = mount(CodexAutomaticAuthorization, { props: { options: { group_ids: [], proxy_ids: [], concurrency: 50, priority: 1 } } })
    await wrapper.get('textarea').setValue('example@example.com----synthetic-password----')
    await wrapper.get('[data-testid="codex-login-submit"]').trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain(label)
    expect(wrapper.text()).not.toContain('授权失败')
    wrapper.unmount()
  })

  it.each([
    ['succeeded_personal_workspace_only', '已授权 · 仅个人工作区'],
    ['succeeded_free_plan', '已授权 · Free 套餐'],
  ])('shows the %s notice before closing the completed account editor', async (stage, label) => {
    vi.useFakeTimers()
    showWarningMock.mockClear()
    getCodexLoginStatusMock.mockResolvedValueOnce({ config, task: { id: 9, account_id: 42, status: 'running', stage: 'exchanging_token' }, runtime })
      .mockResolvedValue({ config, task: { id: 9, account_id: 42, status: 'succeeded', stage }, runtime })
    const wrapper = mount(CodexLoginSettings, { props: { accountId: 42 } })
    const details = wrapper.get('details')
    ;(details.element as HTMLDetailsElement).open = true
    await details.trigger('toggle')
    await flushPromises()
    await vi.advanceTimersByTimeAsync(5000)
    await flushPromises()
    expect(showWarningMock).toHaveBeenCalledWith(label, 8000)
    expect(wrapper.emitted('authorized')).toHaveLength(1)
    wrapper.unmount()
  })

  it('clears pasted secrets even when account creation fails', async () => {
    createCodexLoginMock.mockRejectedValueOnce(new Error('network'))
    const wrapper = mount(CodexAutomaticAuthorization, { props: { options: { group_ids: [], proxy_ids: [], concurrency: 50, priority: 1 } } })
    await wrapper.get('textarea').setValue('example@example.com----synthetic-password----')
    await wrapper.get('[data-testid="codex-login-submit"]').trigger('click')
    await flushPromises()
    expect((wrapper.get('textarea').element as HTMLTextAreaElement).value).toBe('')
    expect(wrapper.emitted('created')).toBeUndefined()
    wrapper.unmount()
  })

  it('does not run or expose old secrets after the edit panel changes account', async () => {
    const wrapper = mount(CodexLoginSettings, { props: { accountId: 42 } })
    const details = wrapper.get('details')
    ;(details.element as HTMLDetailsElement).open = true
    await details.trigger('toggle')
    await flushPromises()
    const passwords = wrapper.findAll('input[type="password"]')
    expect((passwords[0]!.element as HTMLInputElement).value).toBe('')
    await passwords[0]!.setValue('synthetic-new-password')
    let resolveSave!: (value: unknown) => void
    saveCodexLoginMock.mockReturnValueOnce(new Promise(resolve => { resolveSave = resolve }))
    await wrapper.get('[data-testid="codex-login-run"]').trigger('click')
    await wrapper.setProps({ accountId: 43 })
    resolveSave({ config, task: null, runtime })
    await flushPromises()
    expect(runCodexLoginMock).not.toHaveBeenCalled()
    expect((wrapper.findAll('input[type="password"]')[0]!.element as HTMLInputElement).value).toBe('')
    wrapper.unmount()
  })
})

describe('CreateAccountModal OpenAI long-context billing', () => {
  beforeEach(() => {
    authIsSimpleMode.value = true
    createAccountMock.mockReset().mockResolvedValue({ id: 42, platform: 'openai', type: 'apikey' })
    probeUpstreamBillingMock.mockReset().mockResolvedValue({})
    syncUpstreamModelsMock.mockReset().mockResolvedValue({ models: [], metadata: {} })
    showWarningMock.mockReset()
    importCodexSessionMock.mockReset().mockResolvedValue({
      created: 1,
      updated: 0,
      skipped: 0,
      failed: 0,
      errors: [],
      warnings: [],
    })
    createOpenAICodexPATMock.mockReset().mockResolvedValue({})
    generateAuthUrlMock.mockReset().mockResolvedValue({
      auth_url: 'https://auth.example/authorize?state=oauth-state',
      session_id: 'oauth-session',
    })
    const tokenInfo = { access_token: 'access-token', refresh_token: 'refresh-token', email: 'test@example.com' }
    exchangeCodeMock.mockReset().mockResolvedValue(tokenInfo)
    refreshOpenAITokenMock.mockReset().mockResolvedValue(tokenInfo)
  })

  afterEach(() => vi.useRealTimers())

  it.each<OpenAICreateMethod>(['code', 'refresh-token', 'mobile-refresh-token', 'session', 'pat', 'agent-identity'])(
    'defaults %s OAuth creation to concurrency 50 and Hosted image bridge', async (method) => {
      const wrapper = await openCodexImportStep()
      const payload = await submitOpenAIOAuthMethod(wrapper, method)
      expect(payload.concurrency).toBe(50)
      expect(payload.extra.openai_oauth_responses_websockets_v2_mode).toBe('off')
      expect(payload.extra.openai_oauth_responses_websockets_v2_enabled).toBe(false)
      expect(payload.extra.codex_image_generation_bridge).toBe(true)
      expect(payload.extra).not.toHaveProperty('codex_image_generation_bridge_enabled')
      expect(payload.extra).not.toHaveProperty('codex_image_generation_explicit_tool_policy')
      wrapper.unmount()
    },
  )

  it.each([
    ['enabled', true, undefined],
    ['disabled', false, undefined],
    ['inherit', null, undefined],
    ['block', undefined, 'strip'],
  ])('preserves the explicit %s image policy and concurrency on OAuth import', async (mode, bridge, toolPolicy) => {
    const wrapper = mountModal()
    await selectButtonByText(wrapper, 'OpenAI')
    await wrapper.get('[data-testid="create-account-concurrency"]').setValue(23)
    await wrapper.get('[data-testid="create-codex-image-tool-mode"]').setValue(mode)
    await wrapper.get('form#create-account-form input[type="text"]').setValue('Custom OAuth settings')
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    const payload = await submitOpenAIOAuthMethod(wrapper, 'session')
    expect(payload.concurrency).toBe(23)
    if (mode === 'block') {
      expect(payload.extra).not.toHaveProperty('codex_image_generation_bridge')
    } else {
      expect(payload.extra.codex_image_generation_bridge).toBe(bridge)
    }
    if (toolPolicy) {
      expect(payload.extra.codex_image_generation_explicit_tool_policy).toBe(toolPolicy)
    } else {
      expect(payload.extra).not.toHaveProperty('codex_image_generation_explicit_tool_policy')
    }
    expect(payload.extra).not.toHaveProperty('codex_image_generation_bridge_enabled')
    wrapper.unmount()
  })

  it('changes untouched defaults only for GPT OAuth and keeps explicit concurrency', async () => {
    const wrapper = mountModal()
    const concurrency = () => wrapper.get<HTMLInputElement>('[data-testid="create-account-concurrency"]')
    expect(concurrency().element.value).toBe('50')
    await selectButtonByText(wrapper, 'Anthropic')
    expect(concurrency().element.value).toBe('10')
    await selectButtonByText(wrapper, 'OpenAI')
    expect(concurrency().element.value).toBe('50')
    expect(wrapper.get<HTMLSelectElement>('[data-testid="create-codex-image-tool-mode"]').element.value).toBe('enabled')
    await selectButtonByText(wrapper, 'API Key')
    expect(concurrency().element.value).toBe('10')
    expect(wrapper.find('[data-testid="create-codex-image-tool-mode"]').exists()).toBe(false)
    await selectButtonByText(wrapper, 'Anthropic')
    expect(concurrency().element.value).toBe('10')
    await selectButtonByText(wrapper, 'Grok')
    expect(concurrency().element.value).toBe('1')
    await selectButtonByText(wrapper, 'OpenAI')
    expect(concurrency().element.value).toBe('50')
    await concurrency().setValue(17)
    await selectButtonByText(wrapper, 'API Key')
    expect(concurrency().element.value).toBe('17')
    wrapper.unmount()
  })

  it('restores GPT OAuth defaults when reopening the create dialog', async () => {
    const wrapper = mountModal()
    await selectButtonByText(wrapper, 'OpenAI')
    await wrapper.get('[data-testid="create-account-concurrency"]').setValue(23)
    await wrapper.get('[data-testid="create-codex-image-tool-mode"]').setValue('block')
    await wrapper.setProps({ show: false })
    await wrapper.setProps({ show: true })
    await selectButtonByText(wrapper, 'OpenAI')
    expect(wrapper.get<HTMLInputElement>('[data-testid="create-account-concurrency"]').element.value).toBe('50')
    expect(wrapper.get<HTMLSelectElement>('[data-testid="create-codex-image-tool-mode"]').element.value).toBe('enabled')
    wrapper.unmount()
  })

  it.each(['openai', 'anthropic'] as const)('keeps %s API key creation defaults unchanged', async (platform) => {
    const wrapper = await submitApiKeyAccount(platform)
    const payload = createAccountMock.mock.calls[0]?.[0]
    expect(payload.concurrency).toBe(10)
    expect(payload.extra ?? {}).not.toHaveProperty('codex_image_generation_bridge')
    expect(payload.extra ?? {}).not.toHaveProperty('codex_image_generation_explicit_tool_policy')
    wrapper.unmount()
  })

  it('new OpenAI OAuth accounts hide policy copy and manual model controls', async () => {
    const wrapper = mountModal()
    await selectButtonByText(wrapper, 'OpenAI')
    expect(wrapper.find('[data-testid="astra-oauth-model-policy"]').exists()).toBe(false)
    expect(wrapper.text()).not.toContain('admin.accounts.openai.astraPolicyTitle')
    expect(wrapper.find('[data-testid="model-whitelist-selector"]').exists()).toBe(false)
    await selectButtonByText(wrapper, 'API Key')
    expect(wrapper.find('[data-testid="astra-oauth-model-policy"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="model-whitelist-selector"]').exists()).toBe(true)
  })

  it('fills the name and notes from the unsaved API key and its adaptive Chat URL', async () => {
    const wrapper = mountModal()
    await selectButtonByText(wrapper, 'Kimi')
    await wrapper.get('[data-testid="cn-adaptive-base-url-chat_completions"]').setValue('https://relay.example/v1')
    await wrapper.get('form input[type="password"]').setValue('test-key')
    previewUpstreamGroup.mockResolvedValue({ name: '标准组', notes: '共享账号' })

    await selectButtonByText(wrapper, 'admin.accounts.upstreamBilling.syncGroup')
    await flushPromises()

    expect(previewUpstreamGroup).toHaveBeenCalledWith({
      platform: 'kimi', base_url: 'https://relay.example/v1', api_key: 'test-key', proxy_id: null
    }, expect.anything())
    expect(wrapper.get<HTMLInputElement>('[data-tour="account-form-name"]').element.value).toBe('标准组')
    expect(wrapper.get<HTMLTextAreaElement>('textarea').element.value).toBe('共享账号')
    expect(createAccountMock).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  it('creates an API key account with group sync only after opt-in', async () => {
    const wrapper = mountModal()
    await selectButtonByText(wrapper, 'OpenAI')
    await selectButtonByText(wrapper, 'API Key')
    await wrapper.get('[data-tour="account-form-name"]').setValue('local')
    await wrapper.get('form input[type="password"]').setValue('synthetic-key')
    const group = wrapper.get('[data-testid="upstream-billing-group-sync"]')
    const probe = wrapper.get('[data-testid="upstream-billing-auto-probe"]')
    expect(group.attributes('aria-checked')).toBe('false')
    await probe.trigger('click')
    await group.trigger('click')
    expect(probe.attributes('aria-checked')).toBe('true')
    await wrapper.get('#create-account-form').trigger('submit.prevent')
    await flushPromises()
    expect(createAccountMock.mock.calls[0]?.[0]).toMatchObject({
      upstream_billing_group_sync_enabled: true, upstream_billing_probe_enabled: true
    })
    wrapper.unmount()
  })

  it('can create a passthrough account with model filtering enabled', async () => {
    const wrapper = mountModal()
    await selectButtonByText(wrapper, 'OpenAI')
    await selectButtonByText(wrapper, 'API Key')
    await wrapper.get('form#create-account-form input[type="text"]').setValue('filtered passthrough')
    await wrapper.get('form#create-account-form input[type="password"]').setValue('synthetic-key')
    await wrapper.get('[data-testid="create-openai-passthrough-toggle"]').trigger('click')
    await wrapper.get('[data-testid="create-openai-passthrough-model-filter"]').setValue(true)
    wrapper.getComponent(ModelWhitelistSelectorStub).vm.$emit('update:modelValue', ['qwen3.8-max'])
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    await flushPromises()

    const payload = createAccountMock.mock.calls[0]?.[0]
    expect(payload.extra.openai_passthrough).toBe(true)
    expect(payload.extra.openai_passthrough_model_filter).toBe(true)
    expect(payload.credentials.model_mapping).toEqual({ 'qwen3.8-max': 'qwen3.8-max' })
    wrapper.unmount()
  })

  it('sets month and year expiry presets without submitting the account form', async () => {
    vi.useFakeTimers({ toFake: ['Date'] })
    vi.setSystemTime(new Date('2026-01-31T12:34:00'))
    const wrapper = mountModal()
    await selectButtonByText(wrapper, 'OpenAI')
    await selectButtonByText(wrapper, 'API Key')
    await wrapper.get('form#create-account-form input[type="text"]').setValue('expiry account')
    await wrapper.get('form#create-account-form input[type="password"]').setValue('test-api-key')
    const input = wrapper.get<HTMLInputElement>('input[type="datetime-local"]')

    for (const [label, expected] of [
      ['payment.oneMonth', '2026-02-28T12:34'],
      ['payment.oneYear', '2027-01-31T12:34'],
    ]) {
      const button = wrapper.findAll('button').find((candidate) => candidate.text() === label)!
      expect(button.attributes('type')).toBe('button')
      await button.trigger('click')
      expect(input.element.value).toBe(expected)
      expect(createAccountMock).not.toHaveBeenCalled()
    }

    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    await flushPromises()
    expect(createAccountMock.mock.calls[0]?.[0]?.expires_at).toBe(new Date('2027-01-31T12:34:00').getTime() / 1000)
    wrapper.unmount()
  })

  it('allows a manually entered expiry to override a preset before account creation', async () => {
    const wrapper = mountModal()
    await selectButtonByText(wrapper, 'OpenAI')
    await selectButtonByText(wrapper, 'API Key')
    await wrapper.get('form#create-account-form input[type="text"]').setValue('custom expiry account')
    await wrapper.get('form#create-account-form input[type="password"]').setValue('test-api-key')
    await selectButtonByText(wrapper, 'payment.oneMonth')
    await wrapper.get('input[type="datetime-local"]').setValue('2030-04-15T09:20')

    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    await flushPromises()
    expect(createAccountMock.mock.calls[0]?.[0]?.expires_at).toBe(new Date('2030-04-15T09:20:00').getTime() / 1000)
    wrapper.unmount()
  })

  it('keeps the account opt-in when every selected group enables tier pricing', async () => {
    authIsSimpleMode.value = false
    const wrapper = mountModal([
      { id: 1, long_context_pricing_enabled: true },
      { id: 2, long_context_pricing_enabled: true },
    ])

    await selectButtonByText(wrapper, 'OpenAI')
    await wrapper.get('[data-testid="select-pricing-groups"]').trigger('click')

    const toggle = wrapper.get('[data-testid="openai-long-context-billing-toggle"]')
    expect(toggle.attributes('aria-checked')).toBe('true')
    expect(wrapper.find('[data-testid="create-openai-ws-mode"]').exists()).toBe(true)
  })

  it('keeps the account toggle when any selected group disables tier pricing', async () => {
    authIsSimpleMode.value = false
    const wrapper = mountModal([
      { id: 1, long_context_pricing_enabled: true },
      { id: 2, long_context_pricing_enabled: false },
    ])

    await selectButtonByText(wrapper, 'OpenAI')
    await wrapper.get('[data-testid="select-pricing-groups"]').trigger('click')

    expect(wrapper.find('[data-testid="openai-long-context-billing-toggle"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="create-openai-ws-mode"]').exists()).toBe(true)
  })

  it('uses Gemini suggestions with OpenAI API key routing and existing groups', async () => {
    authIsSimpleMode.value = false
    const wrapper = mountModal()
    await selectButtonByText(wrapper, 'Gemini')
    await wrapper.get('[data-testid="gemini-openai-compatible"]').trigger('click')
    expect(wrapper.find('[data-testid="openai-provider-preset-custom"]').exists()).toBe(false)
    expect(wrapper.get('[data-testid="select-pricing-groups"]').attributes('platform')).toBe('openai')
    await wrapper.get('[data-testid="select-pricing-groups"]').trigger('click')
    await wrapper.get('form#create-account-form input[type="text"]').setValue('Compatible Gemini')
    await wrapper.get('form#create-account-form input[type="password"]').setValue('example-key')
    const url = wrapper.get<HTMLInputElement>('[data-testid="api-key-base-url"]')
    expect(url.element.value).toBe('')
    const models = wrapper.getComponent(ModelWhitelistSelectorStub)
    expect(models.props('platform')).toBe('gemini')
    expect(models.props('modelValue')).toContain('gemini-3-flash')
    expect(models.props('syncCredentials')).toBeUndefined()
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    await flushPromises()
    expect(createAccountMock).not.toHaveBeenCalled()

    await url.setValue('https://relay.example/v1')
    expect(models.props('syncCredentials')).toMatchObject({ platform: 'openai', base_url: 'https://relay.example/v1' })
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    await flushPromises()
    const payload = createAccountMock.mock.calls[0]?.[0]
    expect(payload).toMatchObject({
      platform: 'openai', type: 'apikey', group_ids: [1, 2],
      credentials: { base_url: 'https://relay.example/v1', api_key: 'example-key' },
      extra: { openai_display_provider: 'gemini' }
    })
    expect(payload.extra).not.toHaveProperty('openai_compatible_provider')
    expect(payload.credentials.model_mapping).toMatchObject({ 'gemini-3-flash': 'gemini-3-flash' })
  })

  it('clears compatibility, the custom endpoint and key on switching to native Gemini or OpenAI', async () => {
    const wrapper = mountModal()
    await selectButtonByText(wrapper, 'Gemini')
    for (const native of ['admin.accounts.gemini.accountType.apiKeyTitle', 'OpenAI']) {
      await wrapper.get('[data-testid="gemini-openai-compatible"]').trigger('click')
      await wrapper.get('[data-testid="api-key-base-url"]').setValue('https://relay.example/v1')
      await wrapper.get('form#create-account-form input[type="password"]').setValue('example-key')
      await selectButtonByText(wrapper, native)
      const url = wrapper.get<HTMLInputElement>('[data-testid="api-key-base-url"]').element
      expect(url.value).toBe(native === 'OpenAI' ? 'https://api.openai.com' : 'https://generativelanguage.googleapis.com')
      expect(wrapper.get<HTMLInputElement>('form#create-account-form input[type="password"]').element.value).toBe('')
    }
    expect(wrapper.find('[data-testid="openai-provider-preset-custom"]').exists()).toBe(true)
    expect(wrapper.getComponent(ModelWhitelistSelectorStub).props('modelValue')).not.toContain('gemini-3-flash')
  })

  it('sends true explicitly for normal OpenAI account creation by default', async () => {
    await submitApiKeyAccount('openai')

    expect(createAccountMock).toHaveBeenCalledTimes(1)
    expect(createAccountMock.mock.calls[0]?.[0]?.extra?.openai_long_context_billing_enabled).toBe(true)
    expect(createAccountMock.mock.calls[0]?.[0]?.extra).not.toHaveProperty('openai_display_provider')
    expect(createAccountMock.mock.calls[0]?.[0]?.extra).not.toHaveProperty(
      'openai_compatible_provider'
    )
  })

  it.each([
    {
      provider: 'mimo',
      baseUrl: 'https://api.xiaomimimo.com/v1',
      modelMapping: { 'mimo-v2.5': 'mimo-v2.5' },
      responsesMode: 'force_responses'
    },
    {
      provider: 'zhipu_glm',
      baseUrl: 'https://open.bigmodel.cn/api/paas/v4',
      modelMapping: {
        'glm-4.7-flash': 'glm-4.7-flash',
        'glm-4.7-flashx': 'glm-4.7-flashx'
      },
      responsesMode: 'force_chat_completions'
    },
    {
      provider: 'alibaba_qwen',
      baseUrl: 'https://dashscope.aliyuncs.com/compatible-mode/v1',
      modelMapping: { 'qwen3.7-flash': 'qwen3.7-flash' },
      responsesMode: 'force_responses'
    }
  ])('applies and submits the $provider provider preset', async ({
    provider,
    baseUrl,
    modelMapping,
    responsesMode
  }) => {
    const wrapper = mountModal()
    await selectButtonByText(wrapper, 'OpenAI')
    await selectButtonByText(wrapper, 'API Key')
    await wrapper.get(`[data-testid="openai-provider-preset-${provider}"]`).trigger('click')

    const baseUrlInput = wrapper.get<HTMLInputElement>('[data-testid="api-key-base-url"]')
    expect(baseUrlInput.element.value).toBe(baseUrl)
    expect(baseUrlInput.element.disabled).toBe(true)
    expect(wrapper.get('[data-testid="openai-provider-force-non-reasoning"]').exists()).toBe(true)

    await wrapper.get('form#create-account-form input[type="text"]').setValue(`${provider} account`)
    await wrapper.get('form#create-account-form input[type="password"]').setValue('test-api-key')
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    await flushPromises()

    const payload = createAccountMock.mock.calls[0]?.[0]
    expect(payload?.credentials?.base_url).toBe(baseUrl)
    expect(payload?.credentials?.model_mapping).toEqual(modelMapping)
    expect(payload?.credentials?.openai_capabilities).toEqual(['chat_completions'])
    expect(payload?.extra?.openai_compatible_provider).toBe(provider)
    expect(payload?.extra?.openai_responses_mode).toBe(responsesMode)
  })

  it('keeps provider-populated values editable when switching back to custom', async () => {
    const wrapper = mountModal()
    await selectButtonByText(wrapper, 'OpenAI')
    await selectButtonByText(wrapper, 'API Key')
    await wrapper.get('[data-testid="openai-provider-preset-mimo"]').trigger('click')
    await wrapper.get('[data-testid="openai-provider-preset-custom"]').trigger('click')

    const baseUrlInput = wrapper.get<HTMLInputElement>('[data-testid="api-key-base-url"]')
    expect(baseUrlInput.element.disabled).toBe(false)
    expect(baseUrlInput.element.value).toBe('https://api.xiaomimimo.com/v1')
    await baseUrlInput.setValue('https://relay.example/v1')

    await wrapper.get('form#create-account-form input[type="text"]').setValue('custom account')
    await wrapper.get('form#create-account-form input[type="password"]').setValue('test-api-key')
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    await flushPromises()

    const payload = createAccountMock.mock.calls[0]?.[0]
    expect(payload?.credentials?.base_url).toBe('https://relay.example/v1')
    expect(payload?.extra).not.toHaveProperty('openai_compatible_provider')
  })

  it('omits the upstream request id header from extra when left empty', async () => {
    await submitApiKeyAccount('openai')

    expect(createAccountMock).toHaveBeenCalledTimes(1)
    expect(createAccountMock.mock.calls[0]?.[0]?.extra).not.toHaveProperty('upstream_request_id_header')
  })

  it('sends the trimmed upstream request id header in extra when filled', async () => {
    const wrapper = mountModal()
    await selectButtonByText(wrapper, 'OpenAI')
    await selectButtonByText(wrapper, 'API Key')
    await wrapper.get('form#create-account-form input[type="text"]').setValue('openai account')
    await wrapper.get('form#create-account-form input[type="password"]').setValue('test-api-key')
    await wrapper.get('[data-testid="upstream-request-id-header"]').setValue('  X-Oneapi-Request-Id  ')
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    await flushPromises()

    expect(createAccountMock).toHaveBeenCalledTimes(1)
    expect(createAccountMock.mock.calls[0]?.[0]?.extra?.upstream_request_id_header).toBe('X-Oneapi-Request-Id')
  })

  it('omits images_url_to_b64_json from extra by default', async () => {
    await submitApiKeyAccount('openai')

    expect(createAccountMock).toHaveBeenCalledTimes(1)
    expect(createAccountMock.mock.calls[0]?.[0]?.extra).not.toHaveProperty('images_url_to_b64_json')
  })

  it('sends images_url_to_b64_json in extra when the toggle is enabled', async () => {
    const wrapper = mountModal()
    await selectButtonByText(wrapper, 'OpenAI')
    await selectButtonByText(wrapper, 'API Key')
    await wrapper.get('form#create-account-form input[type="text"]').setValue('openai account')
    await wrapper.get('form#create-account-form input[type="password"]').setValue('test-api-key')
    await wrapper.get('[data-testid="openai-images-url-to-b64-json-toggle"]').trigger('click')
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    await flushPromises()

    expect(createAccountMock).toHaveBeenCalledTimes(1)
    expect(createAccountMock.mock.calls[0]?.[0]?.extra?.images_url_to_b64_json).toBe(true)
  })

  it('omits image size tiers by default and sends restricted tiers when set', async () => {
    await submitApiKeyAccount('openai')
    expect(createAccountMock.mock.calls[0]?.[0]?.extra).not.toHaveProperty('openai_image_size_tiers')

    createAccountMock.mockClear()
    const wrapper = mountModal()
    await selectButtonByText(wrapper, 'OpenAI')
    await selectButtonByText(wrapper, 'API Key')
    await wrapper.get('form#create-account-form input[type="text"]').setValue('openai account')
    await wrapper.get('form#create-account-form input[type="password"]').setValue('test-api-key')
    await wrapper.get('[data-testid="openai-image-size-tier-1K"]').setValue(false)
    await wrapper.get('[data-testid="openai-image-size-tier-2K"]').setValue(false)
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    await flushPromises()

    expect(createAccountMock).toHaveBeenCalledTimes(1)
    expect(createAccountMock.mock.calls[0]?.[0]?.extra?.openai_image_size_tiers).toEqual(['4K'])
  })

  it('persists upstream model metadata after creating an account from preview', async () => {
    const wrapper = mountModal()
    await selectButtonByText(wrapper, 'OpenAI')
    await selectButtonByText(wrapper, 'API Key')
    await wrapper.get('form#create-account-form input[type="text"]').setValue('OpenCode account')
    await wrapper.get('form#create-account-form input[type="password"]').setValue('test-api-key')
    await wrapper.get('[data-testid="model-whitelist-selector"]').trigger('click')
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    await flushPromises()

    expect(createAccountMock).toHaveBeenCalledOnce()
    expect(syncUpstreamModelsMock).toHaveBeenCalledWith(42)
  })

  it('includes the current concrete model mapping in preview credentials', async () => {
    const wrapper = mountModal()
    await selectButtonByText(wrapper, 'OpenAI')
    await selectButtonByText(wrapper, 'API Key')
    await wrapper.get('form#create-account-form input[type="password"]').setValue('test-api-key')
    await wrapper.get('[data-testid="model-whitelist-selector"]').trigger('click')
    await flushPromises()

    expect(wrapper.getComponent(ModelWhitelistSelectorStub).props('syncCredentials')).toMatchObject({
      model_mapping: { 'public-glm': 'public-glm' }
    })
  })

  it('runs formal capability sync after creating an account with explicit mappings', async () => {
    const wrapper = mountModal()
    await selectButtonByText(wrapper, 'OpenAI')
    await selectButtonByText(wrapper, 'API Key')
    await wrapper.get('form#create-account-form input[type="text"]').setValue('Mapped account')
    await wrapper.get('form#create-account-form input[type="password"]').setValue('test-api-key')
    await selectButtonByText(wrapper, 'admin.accounts.modelMapping')
    await selectButtonByText(wrapper, 'admin.accounts.addMapping')
    await wrapper.get('input[placeholder="admin.accounts.requestModel"]').setValue('public-glm')
    await wrapper.get('input[placeholder="admin.accounts.actualModel"]').setValue('glm-5.3')
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    await flushPromises()

    expect(createAccountMock.mock.calls[0]?.[0]?.credentials?.model_mapping).toEqual({
      'public-glm': 'glm-5.3'
    })
    expect(syncUpstreamModelsMock).toHaveBeenCalledWith(42)
  })

  it('warns when post-create capability metadata remains incomplete', async () => {
    syncUpstreamModelsMock.mockResolvedValue({
      models: ['x-preview-f-free'],
      warnings: [{ code: 'upstream_model_metadata_incomplete', message: 'metadata incomplete' }],
    })
    const wrapper = mountModal()
    await selectButtonByText(wrapper, 'OpenAI')
    await selectButtonByText(wrapper, 'API Key')
    await wrapper.get('form#create-account-form input[type="text"]').setValue('OpenCode account')
    await wrapper.get('form#create-account-form input[type="password"]').setValue('test-api-key')
    await wrapper.get('[data-testid="model-whitelist-selector"]').trigger('click')
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    await flushPromises()

    expect(showWarningMock).toHaveBeenCalledWith(
      'admin.accounts.syncUpstreamModelsMetadataIncomplete'
    )
  })

  // namespace 摊平是仅 OAuth 的兼容开关：API Key 走 chat completions 回退桥时由桥自行摊平
  it('shows the Codex namespace flatten toggle only for OpenAI OAuth accounts', async () => {
    const wrapper = mountModal()
    await selectButtonByText(wrapper, 'OpenAI')

    expect(wrapper.find('[data-testid="create-openai-flatten-namespaces-toggle"]').exists()).toBe(
      true
    )

    await selectButtonByText(wrapper, 'API Key')
    expect(wrapper.find('[data-testid="create-openai-flatten-namespaces-toggle"]').exists()).toBe(
      false
    )
  })

  it('shows the Codex request compression toggle only for OpenAI OAuth accounts', async () => {
    const wrapper = mountModal()
    await selectButtonByText(wrapper, 'OpenAI')
    expect(wrapper.find('[data-testid="account-first-token-relay"]').exists()).toBe(false)
    expect((wrapper.get('[data-testid="account-first-token-disconnect"]').element as HTMLSelectElement).value).toBe('')

    expect(wrapper.find('[data-testid="create-codex-request-compression-toggle"]').exists()).toBe(
      true
    )

    await selectButtonByText(wrapper, 'API Key')
    expect((wrapper.get('[data-testid="account-first-token-relay"]').element as HTMLInputElement).checked).toBe(false)
    expect(wrapper.find('[data-testid="create-codex-request-compression-toggle"]').exists()).toBe(
      false
    )
  })

  it('sends Codex request compression only after the toggle is enabled', async () => {
    const untouched = await openCodexImportStep()
    await untouched.get('[data-testid="import-codex-session"]').trigger('click')
    await flushPromises()
    expect(importCodexSessionMock.mock.calls[0]?.[0]?.extra).not.toHaveProperty(
      'codex_request_compression'
    )
    expect(importCodexSessionMock.mock.calls[0]?.[0]?.extra).not.toHaveProperty('codex_long_session_compression')

    importCodexSessionMock.mockClear()
    const wrapper = mountModal()
    await selectButtonByText(wrapper, 'OpenAI')
    await wrapper.get('[data-testid="create-codex-request-compression-toggle"]').trigger('click')
    await wrapper.get('[data-testid="codex-long-session-compression"]').setValue('off')
    await wrapper.get('form#create-account-form input[type="text"]').setValue('Codex import')
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    await wrapper.get('[data-testid="import-codex-session"]').trigger('click')
    await flushPromises()

    expect(importCodexSessionMock.mock.calls[0]?.[0]?.extra?.codex_request_compression).toBe(true)
    expect(importCodexSessionMock.mock.calls[0]?.[0]?.extra?.codex_long_session_compression).toBe('off')
  })

  it('keeps long session compression specific to the chosen OpenAI account type', async () => {
    const wrapper = mountModal()
    await selectButtonByText(wrapper, 'OpenAI')
    const selector = '[data-testid="codex-long-session-compression"]'
    await wrapper.get(selector).setValue('auto')
    await selectButtonByText(wrapper, 'API Key')
    expect(wrapper.get<HTMLSelectElement>(selector).element.value).toBe('inherit')
    await wrapper.get(selector).setValue('gzip')
    await wrapper.get('[data-testid="account-first-token-disconnect"]').setValue('before_first')
    await wrapper.get('[data-testid="account-first-token-relay"]').setValue(true)
    expect(wrapper.text()).toContain('admin.accounts.openai.longSessionEncodingWarning')
    await wrapper.get('form#create-account-form input[type="text"]').setValue('compatible')
    await wrapper.get('form#create-account-form input[type="password"]').setValue('test-key')
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    await flushPromises()
    expect(createAccountMock.mock.calls[0]?.[0]?.extra).toMatchObject({
      codex_long_session_compression: 'gzip',
      first_token_disconnect_policy: 'before_first',
      first_token_relay_enabled: true
    })
    expect(createAccountMock.mock.calls[0]?.[0]?.extra).not.toHaveProperty('codex_request_compression')
    wrapper.unmount()
  })

  it('shows and submits Codex video_read bridge override for OpenAI OAuth and explicit opt-in for OpenAI API Key accounts', async () => {
    const untouched = await openCodexImportStep()
    await untouched.get('[data-testid="import-codex-session"]').trigger('click')
    await flushPromises()
    expect(importCodexSessionMock.mock.calls[0]?.[0]?.extra).not.toHaveProperty('codex_video_read_bridge')
    untouched.unmount()

    importCodexSessionMock.mockClear()
    const wrapper = mountModal()
    await selectButtonByText(wrapper, 'OpenAI')
    expect(wrapper.find('[data-testid="create-codex-video-read-bridge-select"]').exists()).toBe(true)

    await wrapper.findComponent('[data-testid="create-codex-video-read-bridge-select"]').vm.$emit('update:modelValue', 'enabled')
    await wrapper.get('form#create-account-form input[type="text"]').setValue('Codex Video OAuth')
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    await wrapper.get('[data-testid="import-codex-session"]').trigger('click')
    await flushPromises()
    expect(importCodexSessionMock.mock.calls[0]?.[0]?.extra?.codex_video_read_bridge).toBe(true)
    wrapper.unmount()

    // OpenAI API Key defaults to disabled (omits codex_video_read_bridge) and supports explicit opt-in.
    createAccountMock.mockClear()
    const apiKeyDefaultWrapper = await submitApiKeyAccount('openai')
    expect(createAccountMock.mock.calls[0]?.[0]?.extra).not.toHaveProperty('codex_video_read_bridge')
    apiKeyDefaultWrapper.unmount()

    createAccountMock.mockClear()
    const apiKeyWrapper = mountModal()
    await selectButtonByText(apiKeyWrapper, 'OpenAI')
    await selectButtonByText(apiKeyWrapper, 'API Key')
    const apiKeySelect = apiKeyWrapper.findComponent('[data-testid="create-codex-video-read-bridge-select"]')
    expect(apiKeySelect.exists()).toBe(true)
    expect((apiKeySelect.props('options') as Array<{ value: string }>).map(o => o.value)).toEqual(['disabled', 'enabled'])
    await apiKeySelect.vm.$emit('update:modelValue', 'enabled')
    await apiKeyWrapper.get('form#create-account-form input[type="text"]').setValue('Codex Video Relay APIKey')
    await apiKeyWrapper.get('form#create-account-form input[type="password"]').setValue('sk-relay-video')
    await apiKeyWrapper.get('form#create-account-form').trigger('submit.prevent')
    await flushPromises()
    expect(createAccountMock.mock.calls[0]?.[0]?.extra?.codex_video_read_bridge).toBe(true)
    apiKeyWrapper.unmount()

    // Non-OpenAI API Key does not show the control.
    const anthropicWrapper = mountModal()
    await selectButtonByText(anthropicWrapper, 'Anthropic')
    await selectButtonByText(anthropicWrapper, 'admin.accounts.claudeConsole')
    expect(anthropicWrapper.find('[data-testid="create-codex-video-read-bridge-select"]').exists()).toBe(false)
    expect(anthropicWrapper.find('[data-testid="codex-long-session-compression"]').exists()).toBe(false)
    anthropicWrapper.unmount()
  })

  it('enables upstream billing probes by default for new OpenAI API key accounts', async () => {
    await submitApiKeyAccount('openai')

    expect(createAccountMock.mock.calls[0]?.[0]?.upstream_billing_probe_enabled).toBe(true)
  })

  it('waits for the initial upstream billing probe before refreshing the account list', async () => {
    let resolveProbe: (() => void) | undefined
    probeUpstreamBillingMock.mockImplementationOnce(
      () => new Promise<void>((resolve) => {
        resolveProbe = resolve
      })
    )

    const wrapper = await submitApiKeyAccount('openai')

    expect(probeUpstreamBillingMock).toHaveBeenCalledWith(42)
    expect(wrapper.emitted('created')).toBeUndefined()

    resolveProbe?.()
    await flushPromises()

    expect(wrapper.emitted('created')).toHaveLength(1)
  })

  it('sends an explicit disabled state when the create toggle is turned off', async () => {
    await submitApiKeyAccount('openai', false, true)

    expect(createAccountMock.mock.calls[0]?.[0]?.upstream_billing_probe_enabled).toBe(false)
    expect(probeUpstreamBillingMock).not.toHaveBeenCalled()
  })

  describe('account scheduling threshold override', () => {
    const toggleSelector = '[data-testid="create-account-scheduling-threshold"]'
    const enabledSelector = '[data-testid="create-account-scheduling-threshold-enabled"]'
    const valueSelector = '[data-testid="create-account-scheduling-threshold-value"]'

    it('is hidden for OAuth-based creation, which never writes the threshold', async () => {
      const wrapper = mountModal()
      await selectButtonByText(wrapper, 'OpenAI')
      expect(wrapper.find(toggleSelector).exists()).toBe(false)

      await selectButtonByText(wrapper, 'API Key')
      expect(wrapper.find(toggleSelector).exists()).toBe(true)
    })

    it('writes the threshold into credentials for API key accounts', async () => {
      const wrapper = mountModal()
      await selectButtonByText(wrapper, 'OpenAI')
      await selectButtonByText(wrapper, 'API Key')
      await wrapper.get(enabledSelector).setValue(true)
      await wrapper.get(valueSelector).setValue(80)
      await wrapper.get('form#create-account-form input[type="text"]').setValue('threshold account')
      await wrapper.get('form#create-account-form input[type="password"]').setValue('test-api-key')
      await wrapper.get('form#create-account-form').trigger('submit.prevent')
      await flushPromises()

      expect(createAccountMock).toHaveBeenCalledTimes(1)
      expect(createAccountMock.mock.calls[0]?.[0]?.credentials?.account_scheduling_threshold).toBe(80)
    })

    it('does not carry the previous value over to the next created account', async () => {
      const wrapper = mountModal()
      await selectButtonByText(wrapper, 'OpenAI')
      await selectButtonByText(wrapper, 'API Key')
      await wrapper.get(enabledSelector).setValue(true)
      await wrapper.get(valueSelector).setValue(80)

      await wrapper.setProps({ show: false })
      await wrapper.setProps({ show: true })
      await selectButtonByText(wrapper, 'OpenAI')
      await selectButtonByText(wrapper, 'API Key')

      expect((wrapper.get(enabledSelector).element as HTMLInputElement).checked).toBe(false)
      await wrapper.get(enabledSelector).setValue(true)
      expect((wrapper.get(valueSelector).element as HTMLInputElement).value).toBe('100')
    })
  })

  it('submits OpenCode Zen default protocol rules with adaptive endpoints', async () => {
    const wrapper = mountModal()
    await selectButtonByText(wrapper, 'OpenCode')
    await wrapper.get('form#create-account-form input[type="text"]').setValue('oc')
    await wrapper.get('form#create-account-form input[type="password"]').setValue('sk-opencode-zen')

    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    await flushPromises()

    expect(createAccountMock).toHaveBeenCalledTimes(1)
    expect(createAccountMock.mock.calls[0]?.[0]?.credentials).toMatchObject({
      account_mode: 'zen',
      api_protocol: 'adaptive',
      base_url: 'https://opencode.ai/zen/v1',
      api_base_urls: {
        chat_completions: 'https://opencode.ai/zen/v1',
        anthropic: 'https://opencode.ai/zen',
        responses: 'https://opencode.ai/zen/v1'
      },
      protocol_rules: [
        { pattern: 'grok-*', protocol: 'responses' },
        { pattern: 'gpt-*', protocol: 'responses' },
        { pattern: 'muse-spark-*', protocol: 'responses' },
        { pattern: 'claude-*', protocol: 'anthropic' },
        { pattern: 'qwen3.8-max', protocol: 'chat_completions' },
        { pattern: 'qwen*', protocol: 'anthropic' }
      ]
    })
  })

  it('submits OpenCode GO endpoints after switching account type', async () => {
    const wrapper = mountModal()
    await selectButtonByText(wrapper, 'OpenCode')
    await selectButtonByText(wrapper, 'admin.accounts.opencodeGo.accountMode.go')
    await wrapper.get('form#create-account-form input[type="text"]').setValue('oc-go')
    await wrapper.get('form#create-account-form input[type="password"]').setValue('sk-opencode-go')

    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    await flushPromises()

    expect(createAccountMock).toHaveBeenCalledTimes(1)
    expect(createAccountMock.mock.calls[0]?.[0]?.credentials).toMatchObject({
      account_mode: 'go',
      api_protocol: 'adaptive',
      base_url: 'https://opencode.ai/zen/go/v1',
      api_base_urls: {
        chat_completions: 'https://opencode.ai/zen/go/v1',
        anthropic: 'https://opencode.ai/zen/go',
        responses: 'https://opencode.ai/zen/go/v1'
      },
      protocol_rules: [
        { pattern: 'grok-*', protocol: 'responses' },
        { pattern: 'gpt-*', protocol: 'responses' },
        { pattern: 'muse-spark-*', protocol: 'responses' },
        { pattern: 'minimax-*', protocol: 'anthropic' },
        { pattern: 'qwen*', protocol: 'anthropic' }
      ]
    })
  })

  describe('providers using the generic form', () => {
    const serverOnlyProviders = {
      platforms: [
        ...BUILTIN_PLATFORM_CATALOG.platforms,
        {
          id: 'acme_router',
          display_name: 'Acme Router',
          gateway: 'openai',
          cn_provider: false,
          multi_protocol: {
            default_mode: 'standard',
            routing: 'by_model',
            modes: [
              {
                mode: 'standard',
                base_urls: {
                  chat_completions: 'https://api.acme-router.example/provider/v1',
                  anthropic: 'https://api.acme-router.example/provider',
                },
                protocol_rules: [{ pattern: 'claude-*', protocol: 'anthropic' }],
              },
              {
                mode: 'team',
                base_urls: {
                  chat_completions: 'https://team.acme-router.example/provider/v1',
                  anthropic: 'https://team.acme-router.example/provider',
                },
                protocol_rules: [{ pattern: 'sonnet-*', protocol: 'anthropic' }],
              },
            ],
          },
        },
        {
          id: 'acme_chat',
          display_name: 'Acme Chat',
          gateway: 'openai',
          cn_provider: false,
          multi_protocol: {
            default_mode: 'pass',
            routing: 'by_inbound',
            modes: [{ mode: 'pass', base_urls: { chat_completions: 'https://api.acme-chat.example/v1' } }],
          },
        },
      ],
      composite_precedence: [...BUILTIN_PLATFORM_CATALOG.composite_precedence, 'acme_router', 'acme_chat'],
    }

    beforeEach(() => {
      setPlatformCatalog(serverOnlyProviders)
    })

    afterEach(() => {
      resetPlatformCatalog()
    })

    it('creates a by-model provider account from its profile defaults', async () => {
      const wrapper = mountModal()
      await wrapper.get('[data-testid="platform-button-acme_router"]').trigger('click')
      await wrapper.get('form#create-account-form input[type="text"]').setValue('cc')
      await wrapper.get('form#create-account-form input[type="password"]').setValue('sk-cc')

      await wrapper.get('form#create-account-form').trigger('submit.prevent')
      await flushPromises()

      expect(createAccountMock).toHaveBeenCalledTimes(1)
      const payload = createAccountMock.mock.calls[0]?.[0]
      expect(payload?.platform).toBe('acme_router')
      expect(payload?.type).toBe('apikey')
      expect(payload?.credentials).toMatchObject({
        api_key: 'sk-cc',
        account_mode: 'standard',
        api_protocol: 'adaptive',
        base_url: 'https://api.acme-router.example/provider/v1',
        api_base_urls: {
          chat_completions: 'https://api.acme-router.example/provider/v1',
          anthropic: 'https://api.acme-router.example/provider',
        },
        protocol_rules: [{ pattern: 'claude-*', protocol: 'anthropic' }],
      })
      // 该供应商没有原生 Responses 端点，不下发 responses 基址。
      expect(payload?.credentials?.api_base_urls).not.toHaveProperty('responses')
      // 没有内置模型列表时不预填白名单，新账号不限制模型。
      expect(payload?.credentials).not.toHaveProperty('model_mapping')
    })

    it('switches endpoints and default rules with the provider mode', async () => {
      const wrapper = mountModal()
      await wrapper.get('[data-testid="platform-button-acme_router"]').trigger('click')
      await wrapper.get('[data-testid="generic-account-mode"]').findAll('button')[1].trigger('click')
      await wrapper.get('form#create-account-form input[type="text"]').setValue('cc-team')
      await wrapper.get('form#create-account-form input[type="password"]').setValue('sk-cc')

      await wrapper.get('form#create-account-form').trigger('submit.prevent')
      await flushPromises()

      expect(createAccountMock.mock.calls[0]?.[0]?.credentials).toMatchObject({
        account_mode: 'team',
        base_url: 'https://team.acme-router.example/provider/v1',
        api_base_urls: {
          chat_completions: 'https://team.acme-router.example/provider/v1',
          anthropic: 'https://team.acme-router.example/provider',
        },
        protocol_rules: [{ pattern: 'sonnet-*', protocol: 'anthropic' }],
      })
    })

    it('creates a by-inbound provider account without protocol rules', async () => {
      const wrapper = mountModal()
      await wrapper.get('[data-testid="platform-button-acme_chat"]').trigger('click')
      // 单一接入模式时不显示模式选择。
      expect(wrapper.find('[data-testid="generic-account-mode"]').exists()).toBe(false)
      await wrapper.get('form#create-account-form input[type="text"]').setValue('acme-chat')
      await wrapper.get('form#create-account-form input[type="password"]').setValue('sk-acme-chat')

      await wrapper.get('form#create-account-form').trigger('submit.prevent')
      await flushPromises()

      const credentials = createAccountMock.mock.calls[0]?.[0]?.credentials
      expect(credentials).toMatchObject({
        account_mode: 'pass',
        api_protocol: 'adaptive',
        base_url: 'https://api.acme-chat.example/v1',
        api_base_urls: { chat_completions: 'https://api.acme-chat.example/v1' },
      })
      expect(credentials).not.toHaveProperty('protocol_rules')
    })

    it('falls back to the Kimi default mode after a server-only provider', async () => {
      const wrapper = mountModal()
      await wrapper.get('[data-testid="platform-button-acme_router"]').trigger('click')
      await selectButtonByText(wrapper, 'Kimi')
      await wrapper.get('form#create-account-form input[type="text"]').setValue('kimi')
      await wrapper.get('form#create-account-form input[type="password"]').setValue('sk-kimi')

      await wrapper.get('form#create-account-form').trigger('submit.prevent')
      await flushPromises()

      expect(createAccountMock.mock.calls[0]?.[0]?.credentials).toMatchObject({
        account_mode: 'payg',
        base_url: 'https://api.moonshot.cn/v1',
      })
      expect(createAccountMock.mock.calls[0]?.[0]?.credentials).not.toHaveProperty('protocol_rules')
    })
  })

  it('groups the aggregators on their own row below the CN providers', () => {
    const wrapper = mountModal()
    const labels = (testid: string) =>
      wrapper.get(`[data-testid="${testid}"]`).findAll('button').map(button => button.text().trim())
    expect(labels('platform-row-cn')).toEqual(['Kimi', 'Zhipu GLM', 'DeepSeek', 'MiniMax'])
    expect(labels('platform-row-aggregators')).toEqual(['OpenCode', 'Command Code', 'Cline', 'Ollama'])
    // Ollama Cloud 有专属表单（双额度模式），不得再由平台清单生成一个通用按钮。
    expect(wrapper.find('[data-testid="platform-button-ollama_cloud"]').exists()).toBe(false)
  })

  it('creates a Cline account without an account type and with only the Chat Completions endpoint', async () => {
    const wrapper = mountModal()
    await wrapper.get('[data-testid="platform-button-cline"]').trigger('click')
    // 积分与 ClinePass 共用同一个 Key，按模型计费，不需要选择账号类型。
    expect(wrapper.find('[data-testid="generic-account-mode"]').exists()).toBe(false)
    await wrapper.get('form#create-account-form input[type="text"]').setValue('cline')
    await wrapper.get('form#create-account-form input[type="password"]').setValue('sk-cline')

    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    await flushPromises()

    const payload = createAccountMock.mock.calls[0]?.[0]
    expect(payload?.platform).toBe('cline')
    expect(payload?.credentials).toMatchObject({
      account_mode: 'payg',
      api_protocol: 'adaptive',
      base_url: 'https://api.cline.bot/api/v1',
      api_base_urls: { chat_completions: 'https://api.cline.bot/api/v1' },
    })
    expect(payload?.credentials).not.toHaveProperty('protocol_rules')
    expect(payload?.credentials?.api_base_urls).not.toHaveProperty('responses')
    expect(payload?.credentials?.api_base_urls).not.toHaveProperty('anthropic')
  })

  it('submits adaptive Kimi protocol endpoints', async () => {
    const wrapper = mountModal()
    await selectButtonByText(wrapper, 'Kimi')
    await wrapper.get('form#create-account-form input[type="text"]').setValue('Kimi adaptive')
    await wrapper.get('form#create-account-form input[type="password"]').setValue('sk-kimi')

    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    await flushPromises()

    expect(createAccountMock).toHaveBeenCalledTimes(1)
    expect(createAccountMock.mock.calls[0]?.[0]?.credentials).toMatchObject({
      account_mode: 'payg',
      api_protocol: 'adaptive',
      base_url: 'https://api.moonshot.cn/v1',
      api_base_urls: {
        chat_completions: 'https://api.moonshot.cn/v1',
        anthropic: 'https://api.moonshot.cn/anthropic',
        responses: 'https://api.moonshot.cn/v1'
      }
    })
  })

  it('submits adaptive Kimi Coding Plan Responses endpoint', async () => {
    const wrapper = mountModal()
    await selectButtonByText(wrapper, 'Kimi')
    await selectButtonByText(wrapper, 'admin.accounts.cnProviders.accountMode.coding')
    await wrapper.get('form#create-account-form input[type="text"]').setValue('Kimi coding')
    await wrapper.get('form#create-account-form input[type="password"]').setValue('sk-kimi-coding')

    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    await flushPromises()

    expect(createAccountMock).toHaveBeenCalledTimes(1)
    expect(createAccountMock.mock.calls[0]?.[0]?.credentials).toMatchObject({
      account_mode: 'coding',
      api_protocol: 'adaptive',
      base_url: 'https://api.kimi.com/coding/v1',
      api_base_urls: {
        chat_completions: 'https://api.kimi.com/coding/v1',
        anthropic: 'https://api.kimi.com/coding',
        responses: 'https://api.kimi.com/coding/v1'
      }
    })
  })

  it('submits adaptive MiniMax protocol endpoints', async () => {
    const wrapper = mountModal()
    await selectButtonByText(wrapper, 'MiniMax')
    await wrapper.get('form#create-account-form input[type="text"]').setValue('MiniMax adaptive')
    await wrapper.get('form#create-account-form input[type="password"]').setValue('sk-minimax')

    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    await flushPromises()

    expect(createAccountMock).toHaveBeenCalledTimes(1)
    expect(createAccountMock.mock.calls[0]?.[0]?.credentials).toMatchObject({
      account_mode: 'payg',
      api_protocol: 'adaptive',
      base_url: 'https://api.minimaxi.com/v1',
      api_base_urls: {
        chat_completions: 'https://api.minimaxi.com/v1',
        anthropic: 'https://api.minimaxi.com/anthropic',
        responses: 'https://api.minimaxi.com/v1'
      }
    })
  })

  it('uses the edited adaptive Chat endpoint when previewing upstream models', async () => {
    const wrapper = mountModal()
    await selectButtonByText(wrapper, 'Kimi')
    await wrapper
      .get('[data-testid="cn-adaptive-base-url-chat_completions"]')
      .setValue('https://relay.example.com/v1')
    await wrapper.get('form#create-account-form input[type="password"]').setValue('sk-relay')

    expect(wrapper.getComponent(ModelWhitelistSelectorStub).props('syncCredentials')).toMatchObject({
      platform: 'kimi',
      type: 'apikey',
      base_url: 'https://relay.example.com/v1',
      api_key: 'sk-relay'
    })
  })

  it('exposes Agent Identity in the OpenAI authorization methods', async () => {
    const wrapper = mountModal()
    await selectButtonByText(wrapper, 'OpenAI')
    await wrapper.get('form#create-account-form input[type="text"]').setValue('OpenAI account')
    await wrapper.get('form#create-account-form').trigger('submit.prevent')

    const flow = wrapper.getComponent(OAuthAuthorizationFlowStub)
    expect(flow.props('showManualOption')).toBe(true)
    expect(flow.props('showCodexSessionImportOption')).toBe(true)
    expect(flow.props('showAgentIdentityOption')).toBe(true)
    expect(flow.props('showCodexPatOption')).toBe(true)
    expect(flow.props('initialInputMethod')).toBe('manual')
  })

  it.each([
    ['camelCase', { authMode: 'agentIdentity', agentIdentity: { agentRuntimeId: 'runtime' } }],
    ['nested identity without auth_mode', { agent_identity: { agent_runtime_id: 'runtime' } }],
  ])('accepts backend-compatible %s Agent Identity imports', async (_name, content) => {
    const wrapper = await openCodexImportStep()
    const flow = wrapper.getComponent(OAuthAuthorizationFlowStub)
    flow.vm.inputMethod = 'agent_identity'

    flow.vm.$emit('import-codex-session', JSON.stringify(content))
    await flushPromises()

    expect(importCodexSessionMock).toHaveBeenCalledTimes(1)
  })

  it('sends false explicitly when OpenAI long-context billing is turned off', async () => {
    await submitApiKeyAccount('openai', true)

    expect(createAccountMock).toHaveBeenCalledTimes(1)
    expect(createAccountMock.mock.calls[0]?.[0]?.extra?.openai_long_context_billing_enabled).toBe(false)
  })

  it('omits the OpenAI setting for non-OpenAI account creation', async () => {
    await submitApiKeyAccount('anthropic')

    expect(createAccountMock).toHaveBeenCalledTimes(1)
    expect(createAccountMock.mock.calls[0]?.[0]?.extra?.openai_long_context_billing_enabled).toBeUndefined()
    // 上游倍率探测已放宽到全部 API-key 平台：非 OpenAI 平台与 OpenAI 一致，默认开启。
    expect(createAccountMock.mock.calls[0]?.[0]?.upstream_billing_probe_enabled).toBe(true)
  })

  it('sends an explicit disabled state when the non-OpenAI create toggle is turned off', async () => {
    await submitApiKeyAccount('anthropic', false, true)

    expect(createAccountMock.mock.calls[0]?.[0]?.upstream_billing_probe_enabled).toBe(false)
  })

  it('preserves Antigravity account options for every refresh token imported', async () => {
    const wrapper = mountModal()
    await selectButtonByText(wrapper, 'Antigravity')
    await wrapper.get('[data-tour="account-form-name"]').setValue('Antigravity import')
    for (const option of ['mixedScheduling', 'allowOverages']) {
      const label = wrapper.findAll('label').find(label => label.text() === `admin.accounts.${option}`)
      if (!label) throw new Error(`Missing ${option} checkbox`)
      await label.get('input').setValue(true)
    }
    await wrapper.get('[data-testid="upstream-request-id-header"]').setValue('x-trace-id')
    await wrapper.get('#create-account-form').trigger('submit.prevent')
    await flushPromises()
    wrapper.getComponent(OAuthAuthorizationFlowStub).vm.$emit('validate-refresh-token', 'test-one\ntest-two')
    await flushPromises()

    expect(createAccountMock).toHaveBeenCalledTimes(2)
    for (const [payload] of createAccountMock.mock.calls) {
      expect(payload.extra).toEqual({
        mixed_scheduling: true,
        allow_overages: true,
        upstream_request_id_header: 'x-trace-id',
      })
    }
    wrapper.unmount()
  })

  it('leaves Codex session import billing ownership to the backend', async () => {
    const wrapper = await openCodexImportStep()
    await wrapper.get('[data-testid="import-codex-session"]').trigger('click')
    await flushPromises()

    expect(importCodexSessionMock).toHaveBeenCalledTimes(1)
    expect(importCodexSessionMock.mock.calls[0]?.[0]?.extra?.openai_long_context_billing_enabled).toBeUndefined()
  })

  it('defaults new OpenAI OAuth accounts to the off WS v2 mode', async () => {
    const wrapper = await openCodexImportStep()
    await wrapper.get('[data-testid="import-codex-session"]').trigger('click')
    await flushPromises()

    const extra = importCodexSessionMock.mock.calls[0]?.[0]?.extra
    expect(extra?.openai_oauth_responses_websockets_v2_mode).toBe('off')
    expect(extra?.openai_oauth_responses_websockets_v2_enabled).toBe(false)
  })

  it('keeps new OpenAI API key accounts on the off WS v2 mode', async () => {
    await submitApiKeyAccount('openai')

    const extra = createAccountMock.mock.calls[0]?.[0]?.extra
    expect(extra?.openai_apikey_responses_websockets_v2_mode).toBe('off')
    expect(extra?.openai_apikey_responses_websockets_v2_enabled).toBe(false)
    expect(extra?.openai_oauth_responses_websockets_v2_mode).toBeUndefined()
  })

  it('leaves Codex PAT import billing ownership to the backend', async () => {
    const wrapper = await openCodexImportStep()
    await wrapper.get('[data-testid="import-codex-pat"]').trigger('click')
    await flushPromises()

    expect(createOpenAICodexPATMock).toHaveBeenCalledTimes(1)
    expect(createOpenAICodexPATMock.mock.calls[0]?.[0]?.extra?.openai_long_context_billing_enabled).toBeUndefined()
  })

  it('sends explicit false for Codex session import after the toggle is turned off', async () => {
    const wrapper = await openCodexImportStep(1)
    await wrapper.get('[data-testid="import-codex-session"]').trigger('click')
    await flushPromises()

    expect(importCodexSessionMock.mock.calls[0]?.[0]?.extra?.openai_long_context_billing_enabled).toBe(false)
  })

  it('sends explicit true for Codex session import after the toggle is changed back', async () => {
    const wrapper = await openCodexImportStep(2)
    await wrapper.get('[data-testid="import-codex-session"]').trigger('click')
    await flushPromises()

    expect(importCodexSessionMock.mock.calls[0]?.[0]?.extra?.openai_long_context_billing_enabled).toBe(true)
  })

  it('sends explicit false for Codex PAT import after the toggle is turned off', async () => {
    const wrapper = await openCodexImportStep(1)
    await wrapper.get('[data-testid="import-codex-pat"]').trigger('click')
    await flushPromises()

    expect(createOpenAICodexPATMock.mock.calls[0]?.[0]?.extra?.openai_long_context_billing_enabled).toBe(false)
  })

  it('sends explicit true for Codex PAT import after the toggle is changed back', async () => {
    const wrapper = await openCodexImportStep(2)
    await wrapper.get('[data-testid="import-codex-pat"]').trigger('click')
    await flushPromises()

    expect(createOpenAICodexPATMock.mock.calls[0]?.[0]?.extra?.openai_long_context_billing_enabled).toBe(true)
  })
})

describe('CreateAccountModal Vertex service account', () => {
  it('keeps Anthropic Vertex accounts on Service Account JSON only', async () => {
    const wrapper = mountModal()
    await selectButtonByText(wrapper, 'Anthropic')
    await selectButtonByText(wrapper, 'admin.accounts.vertexLabel')
    expect(wrapper.find('[data-testid="vertex-auth-mode-apikey"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="vertex-api-key-input"]').exists()).toBe(false)
  })
})

describe('CreateAccountModal Ollama Cloud protocol and quota mode', () => {
  beforeEach(() => {
    createAccountMock.mockReset().mockResolvedValue({ id: 42, platform: 'ollama_cloud', type: 'apikey' })
  })

  afterEach(() => {
    vi.clearAllMocks()
  })

  async function selectOllamaCloudPlatform(wrapper: ReturnType<typeof mountModal>) {
    await selectButtonByText(wrapper, 'Ollama')
  }

  it('shows the protocol selector with adaptive defaults when Ollama Cloud is selected', async () => {
    const wrapper = mountModal()
    await selectOllamaCloudPlatform(wrapper)

    // 协议选择器出现且默认 adaptive（adaptive 区渲染三个原生端点输入框）
    expect(wrapper.findAll('button').some((b) => b.text().includes('admin.accounts.cnProviders.apiProtocol.adaptive'))).toBe(true)
    expect(wrapper.find('[data-testid="cn-adaptive-base-url-chat_completions"]').exists()).toBe(true)
    expect((wrapper.get('[data-testid="cn-adaptive-base-url-chat_completions"]').element as HTMLInputElement).value).toBe('https://ollama.com/v1')
    // anthropic 端点预设不带 /v1（/v1/v1 静默 404 坑）
    const anthropicUrl = (wrapper.get('[data-testid="cn-adaptive-base-url-anthropic"]').element as HTMLInputElement).value
    expect(anthropicUrl).toBe('https://ollama.com')
    expect(anthropicUrl.includes('/v1')).toBe(false)
    expect((wrapper.get('[data-testid="cn-adaptive-base-url-responses"]').element as HTMLInputElement).value).toBe('https://ollama.com/v1')
  })

  it('submits adaptive ollama_cloud credentials with api_protocol and api_base_urls', async () => {
    const wrapper = mountModal()
    await selectOllamaCloudPlatform(wrapper)
    await wrapper.get('form#create-account-form input[type="text"]').setValue('ollama cloud')
    await wrapper.get('form#create-account-form input[type="password"]').setValue('sk-ollama')
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    await flushPromises()

    expect(createAccountMock).toHaveBeenCalledTimes(1)
    const credentials = createAccountMock.mock.calls[0]?.[0]?.credentials
    expect(credentials).toMatchObject({
      account_mode: 'ollama_legacy',
      api_protocol: 'adaptive',
      base_url: 'https://ollama.com/v1',
      api_base_urls: {
        chat_completions: 'https://ollama.com/v1',
        anthropic: 'https://ollama.com',
        responses: 'https://ollama.com/v1'
      }
    })
    expect('monthly_credit_usd' in credentials).toBe(false)
    // 默认预填平台已定价模型白名单，对齐后端 validateOllamaCloudAccountModelPricingGate 门禁
    expect(credentials?.model_mapping).toBeDefined()
    expect(Object.keys(credentials?.model_mapping as Record<string, string>).length).toBeGreaterThan(0)
  })

  it('prefills the locked anthropic protocol endpoint without the /v1 suffix', async () => {
    const wrapper = mountModal()
    await selectOllamaCloudPlatform(wrapper)
    await selectButtonByText(wrapper, 'admin.accounts.cnProviders.apiProtocol.anthropic')

    const baseUrlInput = wrapper
      .findAll('form#create-account-form input[type="text"]')
      .map((input) => input.element as HTMLInputElement)
      .find((input) => input.value.startsWith('https://ollama.com'))
    expect(baseUrlInput).toBeDefined()
    expect(baseUrlInput?.value).toBe('https://ollama.com')
    expect(baseUrlInput?.value.includes('/v1')).toBe(false)
  })

  it('submits ollama_credits mode with the monthly credit amount', async () => {
    const wrapper = mountModal()
    await selectOllamaCloudPlatform(wrapper)
    await selectButtonByText(wrapper, 'admin.accounts.ollamaCloud.accountMode.credits')
    await wrapper.get('form#create-account-form input[type="text"]').setValue('ollama credits')
    await wrapper.get('form#create-account-form input[type="password"]').setValue('sk-ollama')
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    await flushPromises()

    expect(createAccountMock).toHaveBeenCalledTimes(1)
    const credentials = createAccountMock.mock.calls[0]?.[0]?.credentials
    expect(credentials).toMatchObject({
      account_mode: 'ollama_credits',
      api_protocol: 'adaptive',
      monthly_credit_usd: 60
    })
  })

  it('rejects ollama_credits mode without a positive monthly credit', async () => {
    const wrapper = mountModal()
    await selectOllamaCloudPlatform(wrapper)
    await selectButtonByText(wrapper, 'admin.accounts.ollamaCloud.accountMode.credits')
    await wrapper.get('[data-testid="ollama-monthly-credit-usd"]').setValue('0')
    await wrapper.get('form#create-account-form input[type="text"]').setValue('ollama credits')
    await wrapper.get('form#create-account-form input[type="password"]').setValue('sk-ollama')
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    await flushPromises()

    expect(createAccountMock).not.toHaveBeenCalled()
  })

  it('applies the 300 USD quick preset to the monthly credit input', async () => {
    const wrapper = mountModal()
    await selectOllamaCloudPlatform(wrapper)
    await selectButtonByText(wrapper, 'admin.accounts.ollamaCloud.accountMode.credits')
    await wrapper.get('[data-testid="ollama-credit-preset-300"]').trigger('click')
    await wrapper.get('form#create-account-form input[type="text"]').setValue('ollama credits 300')
    await wrapper.get('form#create-account-form input[type="password"]').setValue('sk-ollama')
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    await flushPromises()

    const credentials = createAccountMock.mock.calls[0]?.[0]?.credentials
    expect(credentials).toMatchObject({
      account_mode: 'ollama_credits',
      monthly_credit_usd: 300
    })
  })

  it('submits a locked protocol with the legacy mode and no credit field', async () => {
    const wrapper = mountModal()
    await selectOllamaCloudPlatform(wrapper)
    await selectButtonByText(wrapper, 'admin.accounts.cnProviders.apiProtocol.chatCompletions')
    await wrapper.get('form#create-account-form input[type="text"]').setValue('ollama cc')
    await wrapper.get('form#create-account-form input[type="password"]').setValue('sk-ollama')
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    await flushPromises()

    expect(createAccountMock).toHaveBeenCalledTimes(1)
    const credentials = createAccountMock.mock.calls[0]?.[0]?.credentials
    expect(credentials).toMatchObject({
      account_mode: 'ollama_legacy',
      api_protocol: 'chat_completions',
      base_url: 'https://ollama.com/v1'
    })
    expect('monthly_credit_usd' in credentials).toBe(false)
    expect('api_base_urls' in credentials).toBe(false)
  })
})

describe('CreateAccountModal OpenAI ignore default service_tier downgrade', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    createAccountMock.mockResolvedValue({ id: 1 })
  })

  it('defaults OpenAI API key default-tier downgrade override to off and omits it from extra', async () => {
    const wrapper = mountModal()
    await selectButtonByText(wrapper, 'OpenAI')
    await selectButtonByText(wrapper, 'API Key')

    const toggle = wrapper.get('[data-testid="openai-ignore-default-service-tier-downgrade-toggle"]')
    expect(toggle.attributes('disabled')).toBeDefined()
    expect(toggle.attributes('aria-checked')).toBe('false')
    expect(
      wrapper.find('[data-testid="openai-ignore-default-service-tier-downgrade-custom-base-url-hint"]').exists()
    ).toBe(false)

    await wrapper.get('form#create-account-form input[type="text"]').setValue('Official OpenAI')
    await wrapper.get('form#create-account-form input[type="password"]').setValue('sk-official')
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    await flushPromises()

    expect(createAccountMock).toHaveBeenCalledTimes(1)
    expect(createAccountMock.mock.calls[0]?.[0]?.extra).not.toHaveProperty(
      'openai_ignore_default_service_tier_downgrade'
    )
  })

  it('shows custom Base URL hint and submits openai_ignore_default_service_tier_downgrade when enabled', async () => {
    const wrapper = mountModal()
    await selectButtonByText(wrapper, 'OpenAI')
    await selectButtonByText(wrapper, 'API Key')

    await wrapper.get('input[placeholder="https://api.openai.com"]').setValue('http://127.0.0.1:8080/v1')
    expect(
      wrapper.find('[data-testid="openai-ignore-default-service-tier-downgrade-custom-base-url-hint"]').exists()
    ).toBe(true)

    const toggle = wrapper.get('[data-testid="openai-ignore-default-service-tier-downgrade-toggle"]')
    await toggle.trigger('click')
    expect(toggle.attributes('aria-checked')).toBe('true')
    expect(
      wrapper.find('[data-testid="openai-ignore-default-service-tier-downgrade-custom-base-url-hint"]').exists()
    ).toBe(false)

    await wrapper.get('form#create-account-form input[type="text"]').setValue('Codex Relay')
    await wrapper.get('form#create-account-form input[type="password"]').setValue('sk-relay')
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    await flushPromises()

    expect(createAccountMock).toHaveBeenCalledTimes(1)
    expect(
      createAccountMock.mock.calls[0]?.[0]?.extra?.openai_ignore_default_service_tier_downgrade
    ).toBe(true)
  })

  it('hides default-tier downgrade override for OpenAI OAuth and non-OpenAI platforms and resets on platform switch', async () => {
    const anthropicWrapper = mountModal()
    expect(
      anthropicWrapper.find('[data-testid="openai-ignore-default-service-tier-downgrade-toggle"]').exists()
    ).toBe(false)
    anthropicWrapper.unmount()

    const wrapper = mountModal()
    await selectButtonByText(wrapper, 'OpenAI')
    expect(
      wrapper.find('[data-testid="openai-ignore-default-service-tier-downgrade-toggle"]').exists()
    ).toBe(false)

    await selectButtonByText(wrapper, 'API Key')
    await wrapper.get('input[placeholder="https://api.openai.com"]').setValue('https://relay.example/v1')
    await wrapper.get('[data-testid="openai-ignore-default-service-tier-downgrade-toggle"]').trigger('click')
    expect(
      wrapper.get('[data-testid="openai-ignore-default-service-tier-downgrade-toggle"]').attributes('aria-checked')
    ).toBe('true')

    await selectButtonByText(wrapper, 'Kimi')
    expect(
      wrapper.find('[data-testid="openai-ignore-default-service-tier-downgrade-toggle"]').exists()
    ).toBe(false)

    await selectButtonByText(wrapper, 'OpenAI')
    await selectButtonByText(wrapper, 'API Key')
    expect(
      wrapper.get('[data-testid="openai-ignore-default-service-tier-downgrade-toggle"]').attributes('aria-checked')
    ).toBe('false')
  })

  it('resets and omits default-tier downgrade override when switching from OpenAI API Key to OAuth', async () => {
    const wrapper = mountModal()
    await selectButtonByText(wrapper, 'OpenAI')
    await selectButtonByText(wrapper, 'API Key')
    await wrapper.get('input[placeholder="https://api.openai.com"]').setValue('https://relay.example/v1')
    await wrapper.get('[data-testid="openai-ignore-default-service-tier-downgrade-toggle"]').trigger('click')
    expect(
      wrapper.get('[data-testid="openai-ignore-default-service-tier-downgrade-toggle"]').attributes('aria-checked')
    ).toBe('true')

    await selectButtonByText(wrapper, 'OAuth')
    expect(
      wrapper.find('[data-testid="openai-ignore-default-service-tier-downgrade-toggle"]').exists()
    ).toBe(false)

    await selectButtonByText(wrapper, 'API Key')
    expect(
      wrapper.get('[data-testid="openai-ignore-default-service-tier-downgrade-toggle"]').attributes('aria-checked')
    ).toBe('false')

    await wrapper.get('form#create-account-form input[type="text"]').setValue('Reset Check')
    await wrapper.get('form#create-account-form input[type="password"]').setValue('sk-reset')
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    await flushPromises()

    expect(createAccountMock).toHaveBeenCalledTimes(1)
    expect(createAccountMock.mock.calls[0]?.[0]?.extra).not.toHaveProperty(
      'openai_ignore_default_service_tier_downgrade'
    )
  })
})
