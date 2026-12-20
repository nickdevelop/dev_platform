// Unit tests for the new session panel. 上下文选择区位于输入框下方、靠左对齐，
// 顺序为 Agent（或协同团队）→ 项目 → 工作树（仅 Git 项目显示），统一使用
// ContextLabelPicker（label 触发器 + 带搜索框下拉面板）。
//
// 其余不变：the send-shortcut hint lives inside the textarea as placeholder text,
// and the {backend, message?, model?} body is submitted with no title. A failed
// creation is reported without navigating.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createMemoryHistory, createRouter } from 'vue-router'
import NewSessionPanel from '../features/chat/composer/NewSessionPanel.vue'
import ContextLabelPicker from '../features/chat/composer/ContextLabelPicker.vue'
import { useAgentsStore } from '../stores/agents'
import { useProjectsStore } from '../stores/projects'
import { useSessionsStore } from '../stores/sessions'
import { usePromptsStore } from '../stores/prompts'
import { useDraftsStore } from '../stores/drafts'
import { clearModelCache } from '../shared/modelCache'
import type { AgentInstance } from '../api/agents'
import type { Project } from '../api/projects'
import type { Capabilities } from '../api/sessions'
import { installTestCSRF } from './csrf-fixture'

function pickerByTestId(wrapper: VueWrapper<any>, testId: string): VueWrapper<any> {
  const found = wrapper
    .findAllComponents(ContextLabelPicker)
    .find((entry) => entry.attributes('data-test') === testId)
  if (!found) throw new Error(`下拉未渲染：${testId}`)
  return found as VueWrapper<any>
}

async function openPickerMenu(wrapper: VueWrapper<any>, testId: string) {
  const picker = pickerByTestId(wrapper, testId)
  if (!picker.find(`[data-test="${testId}-menu"]`).exists()) {
    await picker.find(`[data-test="${testId}-trigger"]`).trigger('click')
    await flushPromises()
  }
  return picker
}

function selectedValue(wrapper: VueWrapper<any>, testId: string) {
  return pickerByTestId(wrapper, testId).props('modelValue')
}

async function pickOption(wrapper: VueWrapper<any>, testId: string, value: unknown) {
  const picker = await openPickerMenu(wrapper, testId)
  const option = picker.find(`[role="option"][data-value="${String(value)}"]`)
  if (!option.exists()) {
    throw new Error(`下拉 ${testId} 中找不到选项值：${String(value)}`)
  }
  await option.trigger('click')
  await flushPromises()
}

async function optionLabels(wrapper: VueWrapper<any>, testId: string) {
  const picker = await openPickerMenu(wrapper, testId)
  return picker
    .findAll('.context-option-title')
    .map((entry) => entry.text())
}

async function typeQuery(wrapper: VueWrapper<any>, testId: string, text: string) {
  const picker = await openPickerMenu(wrapper, testId)
  await picker.find(`[data-test="${testId}-search"]`).setValue(text)
  await flushPromises()
}

function capabilities(overrides: Partial<Capabilities> = {}): Capabilities {
  return {
    streaming: true,
    sessionDiscovery: false,
    sessionContinue: false,
    stop: true,
    interrupt: false,
    modelSelection: false,
    toolCallEvents: false,
    toolConfirmation: false,
    sessionHistory: false,
    rawEvents: false,
    ...overrides,
  }
}

function mountPanel(options: any = {}) {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/', component: { template: '<div />' } },
      { path: '/projects/:projectId/sessions/new', name: 'session-new', component: { template: '<div />' } },
      { path: '/sessions/new', name: 'session-new-global', component: { template: '<div />' } },
      { path: '/projects/:projectId/sessions/:sessionId', name: 'session', component: { template: '<div />' } },
      { path: '/groups', component: { template: '<div />' } },
    ],
  })
  return mount(NewSessionPanel, {
    ...options,
    global: {
      ...options.global,
      plugins: [router, ...(options.global?.plugins ?? [])],
    },
  })
}

// el-select 的浮层挂在 document.body 上：VTU 不会自动卸载组件，上一个用例留下的
// 浮层会被下一个用例的查询捞到，所以逐个卸载。
enableAutoUnmount(afterEach)

function setup(options: {
  piEnabled?: boolean
  instances?: AgentInstance[]
  modelSelection?: boolean
} = {}) {
  setActivePinia(createPinia())
  const agents = useAgentsStore()
  agents.backends = [
    {
      backend: 'opencode-v2',
      capabilities: capabilities({ modelSelection: options.modelSelection ?? false }),
      label: 'OpenCode',
      order: 1,
    },
    {
      backend: 'pi',
      capabilities: capabilities(),
      label: 'Pi Agent',
      order: 2,
      enabled: options.piEnabled !== false,
    },
  ]
  if (options.instances !== undefined) {
    agents.instances = options.instances
  }
  vi.spyOn(agents, 'loadBackends').mockResolvedValue(undefined as never)
  vi.spyOn(agents, 'loadInstances').mockResolvedValue(undefined as never)

  const sessions = useSessionsStore()
  const createSpy = vi.spyOn(sessions, 'createSession').mockResolvedValue({ id: 'sess-new' } as never)
  const wrapper = mountPanel({ props: { projectId: 1 } })
  return { wrapper, createSpy, sessions, agents }
}

async function selectBackend(wrapper: ReturnType<typeof mount>, backend: string) {
  await pickOption(wrapper, 'agent-picker', backend)
}

function backendButton(wrapper: ReturnType<typeof mount>, backend: string) {
  return wrapper.find(`[data-test="agent-picker-menu"] [data-backend="${backend}"]`)
}

describe('NewSessionPanel', () => {
  beforeEach(() => {
    localStorage.clear()
    vi.unstubAllGlobals()
    // The model list cache is module state: a list one test loaded would let
    // the next one's picker answer instantly and hide the loading it means to
    // assert.
    clearModelCache()
  })

  afterEach(() => {
    vi.restoreAllMocks()
  })

  it('renders label pickers for agent and project below the composer, without a title or legacy switch', async () => {
    const { wrapper } = setup()
    await flushPromises()

    expect(wrapper.find('[data-test="agent-picker"]').exists()).toBe(true)
    expect(wrapper.find('[data-test="agent-switch"]').exists()).toBe(false)
    expect(wrapper.find('#first-message').exists()).toBe(true)
    expect(wrapper.find('#session-title').exists()).toBe(false)
    expect(wrapper.find('#backend-select').exists()).toBe(false)
    expect(wrapper.find('#instance-select').exists()).toBe(false)
    expect(wrapper.find('#new-session-model').exists()).toBe(false)
    expect(wrapper.find('[data-test="discover-sessions"]').exists()).toBe(false)
    expect(wrapper.find('[data-test="project-select"]').exists()).toBe(true)

    await openPickerMenu(wrapper, 'agent-picker')
    expect(wrapper.find('[data-test="agent-picker-menu"] [data-backend="opencode-v2"]').exists()).toBe(true)
    expect(wrapper.find('[data-test="agent-picker-menu"] [data-backend="pi"]').exists()).toBe(true)
  })

  it('places the context picker row below the composer in Agent → Project order', async () => {
    const { wrapper } = setup()
    await flushPromises()

    const form = wrapper.find('form.create-session')
    const groups = Array.from(form.element.children)
      .slice(0, 2)
      .map((element) => element.className)
    expect(groups[0]).toContain('composer-frame')
    expect(groups[1]).toContain('context-picker-row')

    const row = form.find('[data-test="context-picker-row"]')
    const pickerIds = row
      .findAllComponents(ContextLabelPicker)
      .map((entry: any) => entry.attributes('data-test'))
    expect(pickerIds).toEqual(['agent-picker', 'project-select'])
    expect(wrapper.find('[data-test="prompt-select"]').exists()).toBe(false)
  })

  it('shows the send shortcut hint inside the textarea placeholder, not below it', async () => {
    const { wrapper } = setup()
    await flushPromises()

    const placeholder = () => wrapper.find('#first-message').attributes('placeholder') ?? ''
    expect(placeholder()).toContain('Enter 发送')
    expect(placeholder()).toContain('Shift+Enter 换行')
    expect(wrapper.find('.composer-hint').exists()).toBe(false)

    await wrapper.find('[data-test="send-shortcut-toggle"]').trigger('click')
    await wrapper.find('[data-test="shortcut-ctrl-enter"]').trigger('click')
    await flushPromises()
    expect(placeholder()).toContain('Ctrl+Enter 发送')
    expect(placeholder()).toContain('Enter 换行')
  })

  it('submits { backend, message } and never a title, instanceId', async () => {
    const { wrapper, createSpy } = setup()
    await flushPromises()

    await selectBackend(wrapper, 'pi')
    await wrapper.find('#first-message').setValue('帮我检查构建')
    await wrapper.find('form.create-session').trigger('submit')
    await flushPromises()

    expect(createSpy).toHaveBeenCalledWith(
      1,
      { backend: 'pi', message: '帮我检查构建' },
      { userMessage: '帮我检查构建' },
    )
    const body = createSpy.mock.calls[0][1]
    expect(body).not.toHaveProperty('title')
    expect(body).not.toHaveProperty('instanceId')
    expect(body).not.toHaveProperty('model')
    expect(wrapper.emitted('created')?.[0]?.[0]).toBe('sess-new')
  })

  it('creates an empty session without a message field', async () => {
    const { wrapper, createSpy } = setup()
    await flushPromises()

    await wrapper.find('form.create-session').trigger('submit')
    await flushPromises()

    expect(createSpy).toHaveBeenCalledTimes(1)
    const body = createSpy.mock.calls[0][1]
    expect(body).not.toHaveProperty('message')
    expect(body).not.toHaveProperty('title')
  })

  it('renders unified send button matching chat panel', async () => {
    const { wrapper } = setup()
    await flushPromises()

    expect(wrapper.find('[data-test="composer-send-btn"]').text()).toBe('发送')
  })

  it('sends the first message and model with the create request', async () => {
    // A backend's model list is scoped to the project, not to a running
    // instance, so the picker loads it here even though the project has no
    // instance at all — the create request is what starts one.
    vi.stubGlobal(
      'fetch',
      vi.fn(async () =>
        ({
          status: 200,
          json: async () => ({
            models: [{ id: 'p/m', provider: 'p', name: 'Model M' }],
            updatedAt: '2026-10-13T12:00:00Z',
            stale: false,
          }),
        }) as Response,
      ),
    )
    const { wrapper, createSpy } = setup({ modelSelection: true })
    await flushPromises()

    await selectBackend(wrapper, 'opencode-v2')
    await flushPromises()
    await wrapper.find('#first-message').setValue('帮我检查构建失败')
    await flushPromises()
    await wrapper.find('form.create-session').trigger('submit')
    await flushPromises()

    expect(createSpy).toHaveBeenCalledTimes(1)
    const body = createSpy.mock.calls[0][1]
    expect(body.backend).toBe('opencode-v2')
    expect(body.message).toBe('帮我检查构建失败')
    expect(body.model).toBe('p/m')
    expect(body).not.toHaveProperty('title')
    expect(body).not.toHaveProperty('instanceId')
    expect(wrapper.emitted('created')?.[0]?.[0]).toBe('sess-new')
  })

  it('sends the chosen model even when no first message is sent', async () => {
    // The model is the session's starting model, not only the first turn's: the
    // created conversation opens on it, so it rides the create request too.
    vi.stubGlobal(
      'fetch',
      vi.fn(async () =>
        ({
          status: 200,
          json: async () => ({
            models: [{ id: 'p/m', provider: 'p', name: 'Model M' }],
            updatedAt: '2026-10-13T12:00:00Z',
            stale: false,
          }),
        }) as Response,
      ),
    )
    const { wrapper, createSpy } = setup({ modelSelection: true })
    await flushPromises()

    await selectBackend(wrapper, 'opencode-v2')
    await flushPromises()
    await wrapper.find('form.create-session').trigger('submit')
    await flushPromises()

    expect(createSpy).toHaveBeenCalledTimes(1)
    const body = createSpy.mock.calls[0][1]
    expect(body.backend).toBe('opencode-v2')
    expect(body).not.toHaveProperty('message')
    expect(body.model).toBe('p/m')
  })

  it('holds a first message until the model list arrives', async () => {
    // Sending on a model the user never saw would be worse than waiting a
    // moment, so the create is held while the list is still loading and the
    // reason is shown.
    vi.stubGlobal(
      'fetch',
      vi.fn(
        () =>
          new Promise<Response>(() => {
            // never resolves: the list is still loading
          }),
      ),
    )
    const { wrapper, createSpy } = setup({ modelSelection: true })
    await flushPromises()

    await selectBackend(wrapper, 'opencode-v2')
    await flushPromises()
    await wrapper.find('#first-message').setValue('帮我检查构建失败')
    await flushPromises()

    expect(wrapper.find('[data-test="composer-send-btn"]').attributes('disabled')).toBeDefined()
    expect(wrapper.find('[data-test="model-required-hint"]').exists()).toBe(true)

    await wrapper.find('form.create-session').trigger('submit')
    await flushPromises()
    expect(createSpy).not.toHaveBeenCalled()
  })

  it('hides a backend disabled platform-wide from the agent picker', async () => {
    const { wrapper } = setup({ piEnabled: false })
    await flushPromises()

    await openPickerMenu(wrapper, 'agent-picker')
    expect(backendButton(wrapper, 'pi').exists()).toBe(false)
    expect(wrapper.findAll('[data-test="agent-picker-menu"] [role="option"]')).toHaveLength(1)
    expect(backendButton(wrapper, 'opencode-v2').exists()).toBe(true)
    expect(backendButton(wrapper, 'opencode-v2').attributes('disabled')).toBeUndefined()

    await backendButton(wrapper, 'opencode-v2').trigger('click')
    await flushPromises()
    expect(wrapper.find('[data-test="composer-send-btn"]').attributes('disabled')).toBeUndefined()
  })

  it('shows an error and does not report success when creation fails', async () => {
    setActivePinia(createPinia())
    const agents = useAgentsStore()
    agents.backends = [{ backend: 'pi', capabilities: capabilities(), label: 'Pi Agent', order: 2 }]
    vi.spyOn(agents, 'loadBackends').mockResolvedValue(undefined as never)
      vi.stubGlobal(
      'fetch',
      vi.fn(
        async () =>
          ({
            status: 502,
            json: async () => ({ error: 'instance_start_failed' }),
          }) as Response,
      ),
    )
    const sessions = useSessionsStore()
    const wrapper = mountPanel({ props: { projectId: 1 } })
    await flushPromises()

    await wrapper.find('form.create-session').trigger('submit')
    await flushPromises()

    expect(wrapper.find('[role="alert"]').exists()).toBe(true)
    expect(wrapper.emitted('created')).toBeUndefined()
    expect(sessions.sessions).toHaveLength(0)
  })

  it('renders a plus button to attach files or images in new session composer', async () => {
    const { wrapper } = setup()
    await flushPromises()

    const plusBtn = wrapper.find('[data-test="attach-image-btn"]')
    expect(plusBtn.exists()).toBe(true)
    expect(plusBtn.text()).toBe('+')
    expect(wrapper.find('input[data-test="file-input"]').exists()).toBe(true)
  })

  it('selects project automatically when projectId prop is provided and allows manual change', async () => {
    const { wrapper, createSpy } = setup()
    const projectsStore = useProjectsStore()
    projectsStore.projects = [
      { id: 1, name: '项目一', path: '/path/1', defaultBackend: 'pi' },
      { id: 2, name: '项目二', path: '/path/2', defaultBackend: 'opencode-v2' },
    ] as unknown as Project[]
    await flushPromises()

    // 初始传入 props: { projectId: 1 }，应自动选中项目 1
    expect(selectedValue(wrapper, 'project-select')).toBe(1)

    // 手动切换为项目 2
    await pickOption(wrapper, 'project-select', 2)
    expect(selectedValue(wrapper, 'project-select')).toBe(2)

    // 提交创建，应以项目 2 创建会话
    await wrapper.find('form.create-session').trigger('submit')
    await flushPromises()

    expect(createSpy).toHaveBeenCalledWith(
      2,
      expect.objectContaining({ backend: 'opencode-v2' }),
      { userMessage: '' },
    )
  })

  it('offers worktrees for a git project and sends the chosen worktreeId', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn(async (input: RequestInfo | URL) => {
        const url = String(input)
        if (url.endsWith('/api/projects/1/worktrees')) {
          return {
            status: 200,
            json: async () => ({
              worktrees: [
                {
                  id: 5,
                  projectId: 1,
                  path: '/data/alpha-worktrees/feature-login',
                  branch: 'feature/login',
                  baseBranch: 'main',
                  available: true,
                  createdAt: '2026-11-10T10:00:00Z',
                  updatedAt: '2026-11-10T10:00:00Z',
                },
              ],
            }),
          } as Response
        }
        return { status: 200, json: async () => ({}) } as Response
      }),
    )
    const { wrapper, createSpy } = setup()
    const projectsStore = useProjectsStore()
    projectsStore.projects = [
      { id: 1, name: 'alpha', path: '/data/alpha', isGit: true },
    ] as Project[]
    await flushPromises()

    expect(wrapper.find('[data-test="worktree-selector"]').exists()).toBe(true)
    expect(await optionLabels(wrapper, 'worktree-select')).toEqual(
      expect.arrayContaining(['主工作区', 'feature/login']),
    )
    await pickOption(wrapper, 'worktree-select', 5)

    await wrapper.find('form.create-session').trigger('submit')
    await flushPromises()
    const [projectId, body, options] = createSpy.mock.calls[0]
    expect(projectId).toBe(1)
    expect(body).toEqual(expect.objectContaining({ worktreeId: 5 }))
    expect(options).toEqual({ userMessage: body.message ?? '' })
  })

  it('hides the worktree selector for a non-git project', async () => {
    const { wrapper } = setup()
    const projectsStore = useProjectsStore()
    projectsStore.projects = [
      { id: 1, name: 'plain', path: '/data/plain', isGit: false },
    ] as Project[]
    await flushPromises()

    expect(wrapper.find('[data-test="worktree-selector"]').exists()).toBe(false)
  })

  it('synchronizes the route URL when the selected project changes', async () => {
    setActivePinia(createPinia())
    const agents = useAgentsStore()
    agents.backends = [
      {
        backend: 'opencode-v2',
        capabilities: capabilities(),
        label: 'OpenCode',
        order: 1,
      },
    ]
    vi.spyOn(agents, 'loadBackends').mockResolvedValue(undefined as never)
    const replaceMock = vi.fn()

    const projectsStore = useProjectsStore()
    projectsStore.projects = [
      { id: 1, name: '项目一', path: '/path/1', defaultBackend: 'opencode-v2' },
      { id: 3, name: '项目三', path: '/path/3', defaultBackend: 'opencode-v2' },
    ] as unknown as Project[]

    const wrapper = mountPanel({
      props: { projectId: 1 },
      global: {
        mocks: {
          $router: { replace: replaceMock },
        },
      },
    })
    await flushPromises()

    await pickOption(wrapper, 'project-select', 3)

    // selectedProjectId becomes 3
    expect(selectedValue(wrapper, 'project-select')).toBe(3)
  })

  async function pickMentionPrompt(wrapper: ReturnType<typeof mount>, promptName: string) {
    const textarea = wrapper.find('#first-message')
    const el = textarea.element as HTMLTextAreaElement
    el.value = '@'
    el.selectionStart = 1
    await textarea.setValue('@')
    await textarea.trigger('input')
    await flushPromises()

    const items = wrapper.findAll('.composer-dropdown .dropdown-item')
    const promptEntryIdx = items.findIndex((i) => i.text().includes('@提示词'))
    expect(promptEntryIdx).toBeGreaterThanOrEqual(0)
    await items[promptEntryIdx].trigger('mousedown')
    await flushPromises()

    const promptItems = wrapper.findAll('.composer-dropdown .dropdown-item')
    const target = promptItems.find((i) => i.text().includes(promptName))
    expect(target).toBeDefined()
    await target!.trigger('mousedown')
    await flushPromises()
  }

  it('wraps a role prompt attached via @提示词 and keeps the user message after it', async () => {
    const { wrapper, createSpy } = setup()
    const promptsStore = usePromptsStore()
    promptsStore.prompts = [
      {
        id: 10,
        name: '代码审查',
        type: 'role',
        description: '审查代码',
        content: '请审查 {user_prompt} 并给出优化建议。',
        createdAt: '',
        updatedAt: '',
      },
    ]
    await flushPromises()

    await pickMentionPrompt(wrapper, '代码审查')

    expect(wrapper.find('[data-test="attachment-tag-role"]').text()).toContain('角色|代码审查')
    await wrapper.find('#first-message').setValue('function add(a, b) { return a + b }')
    await wrapper.find('form.create-session').trigger('submit')
    await flushPromises()

    expect(createSpy).toHaveBeenCalledTimes(1)
    const body = createSpy.mock.calls[0][1]
    expect(body.message).toBe(
      '<Role name="代码审查">\n请审查 {user_prompt} 并给出优化建议。\n</Role>\n\nfunction add(a, b) { return a + b }',
    )
    expect(createSpy.mock.calls[0][2]).toEqual({ userMessage: 'function add(a, b) { return a + b }' })
  })

  it('wraps a flow prompt attached via @提示词 and sends the block alone without user input', async () => {
    const { wrapper, createSpy } = setup()
    const promptsStore = usePromptsStore()
    promptsStore.prompts = [
      {
        id: 20,
        name: '系统自检',
        type: 'flow',
        description: '系统体检',
        content: '执行完整自检。',
        createdAt: '',
        updatedAt: '',
      },
    ]
    await flushPromises()

    await pickMentionPrompt(wrapper, '系统自检')

    // Even without user input, hasContent is true because prompt tag is attached
    expect(wrapper.find('[data-test="attachment-tag-flow"]').text()).toContain('流程|系统自检')
    expect(wrapper.find('[data-test="composer-send-btn"]').text()).toBe('发送')

    await wrapper.find('form.create-session').trigger('submit')
    await flushPromises()

    expect(createSpy).toHaveBeenCalledTimes(1)
    const body = createSpy.mock.calls[0][1]
    expect(body.message).toBe('<Flow name="系统自检">\n执行完整自检。\n</Flow>')
    expect(createSpy.mock.calls[0][2]).toEqual({ userMessage: '' })
  })

  it('allows removing an attached prompt tag via × button', async () => {
    const { wrapper } = setup()
    const promptsStore = usePromptsStore()
    promptsStore.prompts = [
      {
        id: 10,
        name: '代码审查',
        type: 'flow',
        description: '审查代码',
        content: '审查代码。',
        createdAt: '',
        updatedAt: '',
      },
    ]
    await flushPromises()

    await pickMentionPrompt(wrapper, '代码审查')

    expect(wrapper.find('[data-test="remove-flow-tag"]').exists()).toBe(true)
    await wrapper.find('[data-test="remove-flow-tag"]').trigger('click')
    await flushPromises()

    expect(wrapper.find('[data-test="attachment-tag-flow"]').exists()).toBe(false)
  })

  it('offers both role and flow prompts under @提示词 for a new project session', async () => {
    const { wrapper } = setup()
    const promptsStore = usePromptsStore()
    promptsStore.prompts = [
      {
        id: 10,
        name: '角色：代码审查',
        type: 'role',
        description: '角色类提示词',
        content: '角色提示词。',
        createdAt: '',
        updatedAt: '',
      },
      {
        id: 11,
        name: '流程：并行评审',
        type: 'flow',
        description: '流程类提示词',
        content: '流程提示词。',
        createdAt: '',
        updatedAt: '',
      },
    ]
    await flushPromises()

    const textarea = wrapper.find('#first-message')
    const el = textarea.element as HTMLTextAreaElement
    el.value = '@'
    el.selectionStart = 1
    await textarea.setValue('@')
    await textarea.trigger('input')
    await flushPromises()

    const items = wrapper.findAll('.composer-dropdown .dropdown-item')
    const promptEntryIdx = items.findIndex((i) => i.text().includes('@提示词'))
    await items[promptEntryIdx].trigger('mousedown')
    await flushPromises()

    const labels = wrapper.findAll('.composer-dropdown .dropdown-item .item-label').map((n) => n.text())
    expect(labels).toContain('角色：代码审查')
    expect(labels).toContain('流程：并行评审')
  })

  it('restores attached role prompt draft across remounts', async () => {
    setActivePinia(createPinia())
    const agents = useAgentsStore()
    agents.backends = [
      {
        backend: 'opencode-v2',
        capabilities: capabilities(),
        label: 'OpenCode',
        order: 1,
      },
    ]
    vi.spyOn(agents, 'loadBackends').mockResolvedValue(undefined as never)
    vi.spyOn(agents, 'loadInstances').mockResolvedValue(undefined as never)

    const projectsStore = useProjectsStore()
    projectsStore.projects = [
      { id: 1, name: '项目一', path: '/path/1', defaultBackend: 'opencode-v2' },
    ] as unknown as Project[]

    const promptsStore = usePromptsStore()
    promptsStore.prompts = [
      {
        id: 10,
        name: '角色：代码审查',
        type: 'role',
        description: '角色类提示词',
        content: '角色提示词。',
        createdAt: '',
        updatedAt: '',
      },
    ]
    vi.spyOn(promptsStore, 'loadPrompts').mockResolvedValue(undefined as never)

    const draftsStore = useDraftsStore()
    draftsStore.setNewSessionDraft(
      {
        attachedRolePrompt: {
          id: 10,
          name: '角色：代码审查',
          type: 'role',
          content: '角色提示词。',
        },
      },
      1,
    )

    const wrapper = mountPanel({ props: { projectId: 1 } })
    await flushPromises()

    expect(wrapper.find('[data-test="attachment-tag-role"]').exists()).toBe(true)
    expect(wrapper.find('[data-test="attachment-tag-role"]').text()).toContain('角色：代码审查')
    expect(draftsStore.getNewSessionDraft(1).attachedRolePrompt?.id).toBe(10)
  })

  it('keeps the input of a project across a remount that comes back through its route', async () => {
    setActivePinia(createPinia())
    const agents = useAgentsStore()
    agents.backends = [
      {
        backend: 'opencode-v2',
        capabilities: capabilities(),
        label: 'OpenCode',
        order: 1,
      },
    ]
    vi.spyOn(agents, 'loadBackends').mockResolvedValue(undefined as never)
    const projectsStore = useProjectsStore()
    projectsStore.projects = [
      { id: 1, name: '项目一（首个项目）', path: '/path/1', defaultBackend: 'opencode-v2' },
      { id: 2, name: '项目二（用户目标项目）', path: '/path/2', defaultBackend: 'opencode-v2' },
    ] as unknown as Project[]

    // 1. 从空白入口开表单：不替用户选项目
    const wrapper1 = mountPanel({})
    await flushPromises()
    expect(selectedValue(wrapper1, 'project-select')).toBeNull()

    // 2. 用户自己选项目 2 并输入内容（选完 URL 会换带项目的地址）
    await pickOption(wrapper1, 'project-select', 2)
    await wrapper1.find('#first-message').setValue('Important question for Project 2')
    await flushPromises()
    wrapper1.unmount()

    // 3. 回到新建会话 Tab：恢复的是带项目的那条路由（AppShell 会拼出 projectId）
    const wrapper2 = mountPanel({ props: { projectId: 2 } })
    await flushPromises()
    expect(selectedValue(wrapper2, 'project-select')).toBe(2)
    expect(wrapper2.find<HTMLTextAreaElement>('#first-message').element.value).toBe(
      'Important question for Project 2',
    )
    wrapper2.unmount()

    // 4. 从空白入口重新开：项目仍为空，不会把上一个项目猜回来
    const wrapper3 = mountPanel({})
    await flushPromises()
    expect(selectedValue(wrapper3, 'project-select')).toBeNull()
  })

  it('blocks creating on the blank entry until the user picks a project', async () => {
    setActivePinia(createPinia())
    const agents = useAgentsStore()
    agents.backends = [
      {
        backend: 'opencode-v2',
        capabilities: capabilities(),
        label: 'OpenCode',
        order: 1,
      },
    ]
    vi.spyOn(agents, 'loadBackends').mockResolvedValue(undefined as never)
    const sessions = useSessionsStore()
    const createSpy = vi.spyOn(sessions, 'createSession').mockResolvedValue({ id: 'sess-new' } as never)
    const projectsStore = useProjectsStore()
    projectsStore.projects = [
      { id: 1, name: '项目一', path: '/path/1', defaultBackend: 'opencode-v2' },
      { id: 2, name: '项目二', path: '/path/2', defaultBackend: 'opencode-v2' },
    ] as unknown as Project[]

    const wrapper = mountPanel({})
    await flushPromises()

    expect(selectedValue(wrapper, 'project-select')).toBeNull()
    // 空态不写常驻解说文案：placeholder 已表达未选，缺项只靠发送按钮的 title 说明
    const sendBtn = wrapper.find('[data-test="composer-send-btn"]')
    expect(sendBtn.attributes('disabled')).toBeDefined()
    expect(sendBtn.attributes('title')).toBe('请先选择关联的项目')
    await wrapper.find('form.create-session').trigger('submit')
    await flushPromises()
    expect(createSpy).not.toHaveBeenCalled()
    expect(wrapper.find('.notice-bar').text()).toBe('请先选择关联的项目')

    // 选中项目后创建落到用户选的那个项目
    await pickOption(wrapper, 'project-select', 2)
    await flushPromises()
    expect(wrapper.find('[data-test="composer-send-btn"]').attributes('disabled')).toBeUndefined()
    await wrapper.find('form.create-session').trigger('submit')
    await flushPromises()
    expect(createSpy).toHaveBeenCalledTimes(1)
    expect(createSpy.mock.calls[0][0]).toBe(2)
  })

  it('does not preselect the first team in collaborative mode', async () => {
    const { wrapper } = setup()
    const { useGroupsStore } = await import('../stores/groups')
    const groupsStore = useGroupsStore()
    groupsStore.groups = [
      { id: 41, name: '前端组', orchestratorModel: 'm1', description: 'a' },
      { id: 42, name: '后端组', orchestratorModel: 'm2', description: 'b' },
    ] as never
    await flushPromises()

    await wrapper.find('[data-test="mode-collab"]').trigger('click')
    await flushPromises()

    expect(selectedValue(wrapper, 'group-select')).toBeNull()
    const sendBtn = wrapper.find('[data-test="composer-send-btn"]')
    expect(sendBtn.attributes('disabled')).toBeDefined()
    expect(sendBtn.attributes('title')).toBe('请先选择协同团队')
  })

  it('clears draft after session is successfully created', async () => {
    setActivePinia(createPinia())
    const agents = useAgentsStore()
    agents.backends = [
      {
        backend: 'opencode-v2',
        capabilities: capabilities(),
        label: 'OpenCode',
        order: 1,
      },
    ]
    vi.spyOn(agents, 'loadBackends').mockResolvedValue(undefined as never)
    const projectsStore = useProjectsStore()
    projectsStore.projects = [
      { id: 2, name: '项目二', path: '/path/2', defaultBackend: 'opencode-v2' },
    ] as unknown as Project[]
    const sessions = useSessionsStore()
    vi.spyOn(sessions, 'createSession').mockResolvedValue({ id: 'sess-created' } as never)

    const wrapper = mountPanel({ props: { projectId: 2 } })
    await flushPromises()

    await wrapper.find('#first-message').setValue('Message to send')
    await flushPromises()

    await wrapper.find('form.create-session').trigger('submit')
    await flushPromises()

    expect(wrapper.emitted('created')).toBeTruthy()

    // Now remount NewSessionPanel: draft should be empty
    wrapper.unmount()
    const freshWrapper = mountPanel({ props: { projectId: 2 } })
    await flushPromises()

    expect(freshWrapper.find<HTMLTextAreaElement>('#first-message').element.value).toBe('')
  })

  it('isolates input text when switching between different projects in new session', async () => {
    setActivePinia(createPinia())
    const agents = useAgentsStore()
    agents.backends = [
      {
        backend: 'opencode-v2',
        capabilities: capabilities(),
        label: 'OpenCode',
        order: 1,
      },
    ]
    vi.spyOn(agents, 'loadBackends').mockResolvedValue(undefined as never)
    const projectsStore = useProjectsStore()
    projectsStore.projects = [
      { id: 1, name: '项目一', path: '/path/1', defaultBackend: 'opencode-v2' },
      { id: 2, name: '项目二', path: '/path/2', defaultBackend: 'opencode-v2' },
    ] as unknown as Project[]

    const wrapper = mountPanel({ props: { projectId: 1 } })
    await flushPromises()

    // 1. User types in Project 1
    const textarea = wrapper.find<HTMLTextAreaElement>('#first-message')
    await textarea.setValue('Task description specifically for Project 1')
    await flushPromises()

    // 2. User switches project selector to Project 2
    await pickOption(wrapper, 'project-select', 2)

    // Text must NOT be leaked/carried over to Project 2!
    expect(wrapper.find<HTMLTextAreaElement>('#first-message').element.value).toBe('')

    // 3. User types in Project 2
    await wrapper.find<HTMLTextAreaElement>('#first-message').setValue('Task for Project 2')
    await flushPromises()

    // 4. User switches back to Project 1
    await pickOption(wrapper, 'project-select', 1)

    // Project 1 text is accurately restored
    expect(wrapper.find<HTMLTextAreaElement>('#first-message').element.value).toBe(
      'Task description specifically for Project 1',
    )

    // 5. User switches back to Project 2
    await pickOption(wrapper, 'project-select', 2)
    expect(wrapper.find<HTMLTextAreaElement>('#first-message').element.value).toBe(
      'Task for Project 2',
    )
  })

  it('renders comment cards synced via draftsStore and locates comment file in workspaceDock', async () => {
    const { wrapper, sessions } = setup()
    const createSpy = vi.spyOn(sessions, 'createSession').mockResolvedValue({ id: 'sess-new-1' } as never)
    const { useDraftsStore } = await import('../stores/drafts')
    const { useWorkspaceDockStore } = await import('../stores/workspaceDock')
    const drafts = useDraftsStore()
    const workspaceDock = useWorkspaceDockStore()
    const openFileSpy = vi.spyOn(workspaceDock, 'openFile')
    await flushPromises()

    drafts.setNewSessionDraft(
      {
        commentCards: [
          {
            id: 'c-1',
            filePath: 'src/main.ts',
            fileName: 'main.ts',
            startLine: 10,
            endLine: 20,
            codeSnippet: 'const x = 1\nconst y = 2',
            comment: '此处的常量命名规范',
            createdAt: 100,
          },
        ],
      },
      1,
    )
    await flushPromises()

    // Card should be rendered in composer
    expect(wrapper.find('[data-test="composer-comment-cards"]').exists()).toBe(true)
    expect(wrapper.find('.comment-text').text()).toBe('此处的常量命名规范')

    // Clicking the card locates the file in the top-level workspaceDock store
    await wrapper.find('[data-test="card-locate-btn"]').trigger('click')
    expect(openFileSpy).toHaveBeenCalledWith(
      expect.objectContaining({ projectId: 1, path: 'src/main.ts', initialLine: 10 }),
    )

    // Submit form
    await wrapper.find<HTMLTextAreaElement>('#first-message').setValue('请检查命名')
    await wrapper.find('form.create-session').trigger('submit')
    await flushPromises()

    expect(createSpy).toHaveBeenCalledTimes(1)
    const payload = createSpy.mock.calls[0][1]
    expect(payload.message).toContain('<CodeComment path="src/main.ts" line="10-20">')
    expect(payload.message).toContain('<Description>\n此处的常量命名规范\n</Description>')
    expect(payload.message).toContain('<Snippet>\nconst x = 1\nconst y = 2\n</Snippet>')
    expect(payload.message).toContain('请检查命名')
  })

  it('recognizes comment cards as content even when text area is empty', async () => {
    const { wrapper, sessions } = setup()
    const createSpy = vi.spyOn(sessions, 'createSession').mockResolvedValue({ id: 'sess-new-2' } as never)
    const { useDraftsStore } = await import('../stores/drafts')
    const drafts = useDraftsStore()
    await flushPromises()

    // Add comment card without typing message
    drafts.setNewSessionDraft(
      {
        commentCards: [
          {
            id: 'c-2',
            filePath: 'src/utils.ts',
            fileName: 'utils.ts',
            startLine: 5,
            endLine: 5,
            codeSnippet: 'export const PI = 3.14',
            comment: '精度问题',
            createdAt: 200,
          },
        ],
      },
      1,
    )
    await flushPromises()

    // Submitting creates session with the comment card XML
    await wrapper.find('form.create-session').trigger('submit')
    await flushPromises()

    expect(createSpy).toHaveBeenCalledTimes(1)
    const payload = createSpy.mock.calls[0][1]
    expect(payload.message).toContain('<CodeComment path="src/utils.ts" line="5">')
    expect(payload.message).toContain('<Description>\n精度问题\n</Description>')
    expect(payload.message).toContain('<Snippet>\nexport const PI = 3.14\n</Snippet>')
  })

  it('supports switching to collaborative session mode and creating collab session with group', async () => {
    const { wrapper } = setup()
    await flushPromises()

    // 1. Initially in agent mode: mode-agent is active, agent-picker exists
    expect(wrapper.find('[data-test="mode-agent"]').classes()).toContain('is-active')
    expect(wrapper.find('[data-test="agent-picker"]').exists()).toBe(true)
    expect(wrapper.find('[data-test="group-select"]').exists()).toBe(false)

    // 2. Click mode-collab button
    await wrapper.find('[data-test="mode-collab"]').trigger('click')
    await flushPromises()

    // Now in collab mode: agent picker is hidden, group-select is rendered
    expect(wrapper.find('[data-test="agent-picker"]').exists()).toBe(false)
    expect(wrapper.find('[data-test="group-select"]').exists()).toBe(true)

    // 3. Mock groupsStore.createCollabSession
    const { useGroupsStore } = await import('../stores/groups')
    const groupsStore = useGroupsStore()
    groupsStore.groups = [
      {
        id: 42,
        name: 'AI全栈团队',
        description: '敏捷协同',
        orchestratorModel: 'gpt-4o',
        orchestratorPrompt: '调度大脑',
        memberCount: 3,
        taskCount: 1,
        createdAt: '2026-01-01',
        updatedAt: '2026-01-01',
      },
    ]
    const collabSpy = vi.spyOn(groupsStore, 'createCollabSession').mockResolvedValue({
      session: {
        id: 'collab-sess-1',
        projectId: 1,
        kind: 'collab',
        backend: '' as any,
        instanceId: 'group-42',
        nativeSessionId: 'gt-10',
        title: '协同需求分析',
        status: 'active',
        turn: 'running',
        capabilities: capabilities(),
        createdAt: '2026-01-01',
        updatedAt: '2026-01-01',
      },
      task: { id: 10 } as any,
      run: { id: 1 } as any,
    })

    // Set group and message
    await pickOption(wrapper, 'group-select', 42)
    await wrapper.find<HTMLTextAreaElement>('#first-message').setValue('协同需求分析与落地')
    await flushPromises()

    // 4. Submit form
    await wrapper.find('form.create-session').trigger('submit')
    await flushPromises()

    expect(collabSpy).toHaveBeenCalledTimes(1)
    expect(collabSpy).toHaveBeenCalledWith(42, {
      projectId: 1,
      worktreeId: 0,
      prompt: '协同需求分析与落地',
    })
    expect(wrapper.emitted('created')).toBeTruthy()
    expect(wrapper.emitted('created')![0]).toEqual(['collab-sess-1', 1])
  })

  describe('下拉的搜索与命中高亮（搜索结果面板同款）', () => {
    // 每个用例自己 mount：setup() 已经注册了三个项目（见 projects fixture）。
    async function withProjects() {
      const ctx = setup()
      useProjectsStore().projects = [
        { id: 1, name: 'alpha', path: '/srv/dev_platform' },
        { id: 2, name: 'beta', path: '/srv/alpha-site' },
        { id: 3, name: 'gamma', path: '/srv/gamma' },
      ] as Project[]
      await flushPromises()
      return ctx
    }

    it('narrows the options as the query grows, matching the sub-label too', async () => {
      const { wrapper } = await withProjects()
      expect(await optionLabels(wrapper, 'project-select')).toEqual(['alpha', 'beta', 'gamma'])

      // 路径挂在次级说明上，命中它也得留下（beta 的路径含 alpha）。
      await typeQuery(wrapper, 'project-select', 'alpha')
      expect(await optionLabels(wrapper, 'project-select')).toEqual(['alpha', 'beta'])

      await typeQuery(wrapper, 'project-select', 'gamma')
      expect(await optionLabels(wrapper, 'project-select')).toEqual(['gamma'])

      await typeQuery(wrapper, 'project-select', '')
      expect(await optionLabels(wrapper, 'project-select')).toEqual(['alpha', 'beta', 'gamma'])
    })

    it('renders untrusted project names as plain text without injecting HTML', async () => {
      const { wrapper } = await withProjects()
      useProjectsStore().projects = [
        { id: 4, name: '<img src=x onerror=alert(1)>', path: '/srv/x' },
      ] as Project[]
      await flushPromises()
      await typeQuery(wrapper, 'project-select', 'img')
      const menuHtml = wrapper.find('[data-test="project-select-menu"]').element.innerHTML
      expect(menuHtml).not.toContain('<img')
      expect(menuHtml).toContain('&lt;img')
    })
  })

  it('prewarms draft session, intersects models, and promotes draftId on create', async () => {
    installTestCSRF()
    vi.stubGlobal(
      'fetch',
      vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
        const url = String(input)
        if (url.includes('/api/agent-backends/opencode-v2/models')) {
          return {
            status: 200,
            ok: true,
            json: async () => ({
              models: [
                { id: 'shared-model', provider: 'google', name: 'Shared Model', variants: ['low', 'high'], enabled: true },
                { id: 'stale-model', provider: 'google', name: 'Stale Model', enabled: true },
              ],
              updatedAt: '2026-12-07T10:00:00Z',
            }),
          } as Response
        }
        if (url.includes('/api/projects/1/sessions/prewarm') && init?.method === 'POST') {
          return {
            status: 200,
            ok: true,
            json: async () => ({
              supported: true,
              draftId: 'draft-prewarm-99',
              defaultModel: 'shared-model#high',
              models: [
                { id: 'shared-model', provider: 'google', name: 'Shared Model', variants: ['high'], enabled: true },
              ],
              commands: [
                { name: 'plan', description: 'Plan carefully', category: 'prompt' },
              ],
            }),
          } as Response
        }
        return { status: 200, ok: true, json: async () => ({ ok: true }) } as Response
      }),
    )

    setActivePinia(createPinia())
    const agents = useAgentsStore()
    agents.backends = [
      {
        backend: 'opencode-v2',
        capabilities: capabilities({ modelSelection: true, sessionPrewarm: true }),
        label: 'OpenCode',
        order: 1,
      },
    ]
    vi.spyOn(agents, 'loadBackends').mockResolvedValue(undefined as never)
    vi.spyOn(agents, 'loadInstances').mockResolvedValue(undefined as never)

    const sessions = useSessionsStore()
    const createSpy = vi.spyOn(sessions, 'createSession').mockResolvedValue({ id: 'sess-promoted' } as never)
    const wrapper = mountPanel({ props: { projectId: 1 } })
    await flushPromises()

    // ModelSelect only shows the intersected model ('Shared Model'), not 'Stale Model'
    expect(wrapper.find('.model-trigger').text()).toContain('Shared Model')
    await wrapper.find('.model-trigger').trigger('click')
    const options = wrapper.findAll('.model-option').map((n) => n.attributes('data-model-id'))
    expect(options).toEqual(['shared-model'])

    // Slash command /compact passes straight through, and draftId is promoted
    await wrapper.find('#first-message').setValue('/plan inspect tests')
    await flushPromises()
    await wrapper.find('form.create-session').trigger('submit')
    await flushPromises()

    expect(createSpy).toHaveBeenCalledTimes(1)
    const body = createSpy.mock.calls[0][1]
    expect(body.draftId).toBe('draft-prewarm-99')
    expect(body.message).toBe('/plan inspect tests')
  })
})
