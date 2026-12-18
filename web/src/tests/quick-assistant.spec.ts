// Quick-assistant launcher and popover: opens without a route change, renders
// the latest reserved-group conversation, creates new conversations in that
// group, and keeps the 480x600 footprint.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import StandaloneQuickAssistantView from '../features/chat/quick/StandaloneQuickAssistantView.vue'
import { useModelsStore } from '../stores/models'
import { useQuickAssistantStore } from '../stores/quickAssistant'
import { useSettingsStore } from '../stores/settings'
import { installTestCSRF } from './csrf-fixture'
import * as chatsApi from '../api/chats'
import * as knowledgeApi from '../api/knowledge'
import type { Chat, ChatMessage, ChatSnapshot } from '../api/chats'
import { closeChatBus, resetChatBusId } from '../features/chat/pure/ChatEventBusClient'

class FakeEventSource {
  static instances: FakeEventSource[] = []
  static readonly CONNECTING = 0
  static readonly OPEN = 1
  static readonly CLOSED = 2

  readonly url: string
  readyState = FakeEventSource.CONNECTING
  onopen: (() => void) | null = null
  onerror: (() => void) | null = null
  private readonly listeners = new Map<string, Array<(event: MessageEvent) => void>>()

  constructor(url: string) {
    this.url = url
    FakeEventSource.instances.push(this)
  }

  addEventListener(type: string, listener: (event: MessageEvent) => void) {
    this.listeners.set(type, [...(this.listeners.get(type) ?? []), listener])
  }

  dispatch(type: string, data: unknown) {
    this.onopen?.()
    for (const listener of this.listeners.get(type) ?? []) {
      listener({ data: JSON.stringify(data) } as MessageEvent)
    }
  }

  close() {}
}

const GROUP = {
  id: 7,
  name: '快捷助手',
  systemKey: 'quick-assistant',
  createdAt: '2026-10-23T00:00:00Z',
  updatedAt: '2026-10-23T00:00:00Z',
}

function chat(overrides: Partial<Chat> = {}): Chat {
  return {
    id: 1,
    groupId: 7,
    title: '快捷对话',
    modelId: 1,
    modelName: 'Test Model',
    running: false,
    createdAt: '2026-10-23T00:00:00Z',
    updatedAt: '2026-10-23T00:00:00Z',
    ...overrides,
  }
}

function message(overrides: Partial<ChatMessage> = {}): ChatMessage {
  return {
    id: 10,
    chatId: 1,
    role: 'assistant',
    text: '你好，我在。',
    status: 'complete',
    modelId: 1,
    modelName: 'Test Model',
    createdAt: '2026-10-23T00:00:00Z',
    updatedAt: '2026-10-23T00:00:00Z',
    ...overrides,
  }
}

function snapshot(overrides: Partial<ChatSnapshot> = {}): ChatSnapshot {
  return {
    conversation: chat(),
    messages: [message({ id: 9, role: 'user', text: '你好' }), message()],
    running: false,
    truncated: false,
    ...overrides,
  }
}

function setupModels() {
  const models = useModelsStore()
  models.services = [
    {
      id: 1,
      name: '测试服务',
      baseUrl: 'http://example.invalid/v1',
      hasKey: true,
      secretRef: 'sec',
      enabled: true,
      models: [
        {
          id: 1,
          serviceId: 1,
          modelId: 'test-model',
          name: 'Test Model',
          modelType: 'llm',
          supportsText: true,
          supportsImage: true,
          supportsTools: false,
          contextTokens: 128000,
          outputTokens: 4096,
          dimensions: 0,
          enabled: true,
          usable: true,
        },
        {
          id: 2,
          serviceId: 1,
          modelId: 'bge-m3',
          name: 'BGE M3',
          modelType: 'embedding',
          supportsText: true,
          supportsImage: false,
          supportsTools: false,
          contextTokens: 8192,
          outputTokens: 0,
          dimensions: 1024,
          enabled: true,
          usable: true,
        },
      ],
    },
  ]
}

function stubFetch(options: { existing?: boolean; chats?: Chat[]; promptPolish?: { enabled: boolean; modelId: number } } = {}) {
  const defaultChats = options.chats ?? (options.existing ? [chat()] : [])
  const calls: Array<{ url: string; init?: RequestInit }> = []
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input)
      calls.push({ url, init })
      if (url === '/api/settings/prompt-polish') {
        return {
          status: 200,
          json: async () => options.promptPolish ?? { enabled: false, modelId: 0 },
        } as Response
      }
      if (url === '/api/chat-groups') {
        return { status: 200, json: async () => ({ groups: [GROUP] }) } as Response
      }
      if (url === '/api/chats?limit=5&groupId=7' || url === '/api/chats?limit=1&groupId=7') {
        return {
          status: 200,
          json: async () => ({ chats: defaultChats, total: defaultChats.length }),
        } as Response
      }
      const matchChat = url.match(/^\/api\/chats\/(\d+)$/)
      if (matchChat && (init?.method ?? 'GET') === 'GET') {
        const id = Number(matchChat[1])
        const found = defaultChats.find((c) => c.id === id) ?? chat({ id })
        return { status: 200, json: async () => found } as Response
      }
      if (url === '/api/chats' && init?.method === 'POST') {
        return { status: 201, json: async () => chat() } as Response
      }
      if (url.match(/^\/api\/chats\/\d+\/messages$/) && init?.method === 'POST') {
        return { status: 202, json: async () => chat({ running: true }) } as Response
      }
      return { status: 200, json: async () => ({}) } as Response
    }),
  )
  return calls
}

async function mountStandalone() {
  const pinia = createPinia()
  setActivePinia(pinia)
  useSettingsStore().quickAssistant.enabled = true
  setupModels()
  const wrapper = mount(StandaloneQuickAssistantView, { global: { plugins: [pinia] } })
  await flushPromises()
  return { wrapper, quick: useQuickAssistantStore() }
}

beforeEach(() => {
  resetChatBusId()
  closeChatBus()
  localStorage.clear()
  FakeEventSource.instances = []
  vi.stubGlobal('EventSource', FakeEventSource)
  installTestCSRF()
})

afterEach(() => {
  closeChatBus()
  vi.unstubAllGlobals()
})

describe('standalone quick assistant', () => {
  it('opens a fresh draft instead of restoring the latest conversation', async () => {
    const calls = stubFetch({ existing: true })
    const { wrapper, quick } = await mountStandalone()

    expect(quick.chatId).toBeNull()
    expect(wrapper.text()).toContain('你好，我是快捷助手')
    expect(calls.some((call) => call.url === '/api/chats/1')).toBe(false)
  })

  it('creates the first message inside the reserved group', async () => {
    const calls = stubFetch()
    const { wrapper } = await mountStandalone()

    await wrapper.find('[data-test="chat-input"]').setValue('帮我写一个函数')
    await wrapper.find('[data-test="chat-send-btn"]').trigger('click')
    await flushPromises()

    const create = calls.find((call) => call.url === '/api/chats' && call.init?.method === 'POST')
    expect(create).toBeTruthy()
    expect(JSON.parse(String(create?.init?.body))).toMatchObject({
      groupId: 7,
      modelId: 1,
      text: '帮我写一个函数',
    })
  })

  it('renders recent 5 conversations in the history dropdown without opening one', async () => {
    const historyChats = [
      chat({ id: 101, title: '对话 1' }),
      chat({ id: 102, title: '对话 2' }),
      chat({ id: 103, title: '对话 3' }),
      chat({ id: 104, title: '对话 4' }),
      chat({ id: 105, title: '对话 5' }),
    ]
    stubFetch({ chats: historyChats })
    const { wrapper, quick } = await mountStandalone()

    const select = wrapper.find('[data-test="quick-assistant-history-select"]')
    expect(select.exists()).toBe(true)

    const options = select.findAll('option')
    // 1 placeholder ("最近对话…") + 5 conversations
    expect(options).toHaveLength(6)
    expect(options[0].text()).toContain('最近对话')
    expect(options[1].text()).toBe('对话 1')
    expect(options[2].text()).toBe('对话 2')
    expect(options[5].text()).toBe('对话 5')

    // Starts on a blank draft; history is opt-in.
    expect(quick.chatId).toBeNull()
    expect((select.element as HTMLSelectElement).value).toBe('')
  })

  it('switches conversation when selecting an item from the history dropdown', async () => {
    const historyChats = [
      chat({ id: 201, title: '对话 A' }),
      chat({ id: 202, title: '对话 B' }),
    ]
    stubFetch({ chats: historyChats })
    const { wrapper, quick } = await mountStandalone()

    expect(quick.chatId).toBeNull()

    const select = wrapper.find('[data-test="quick-assistant-history-select"]')
    await select.setValue('202')
    await flushPromises()

    expect(quick.chatId).toBe(202)
    expect(FakeEventSource.instances).toHaveLength(1)
    expect(FakeEventSource.instances[0]?.url).toContain('/api/events/bus/')

    FakeEventSource.instances[0].dispatch('snapshot', {
      type: 'snapshot',
      chatId: 202,
      timestamp: '',
      snapshot: snapshot({ conversation: chat({ id: 202, title: '对话 B' }) }),
    })
    await flushPromises()
    expect(wrapper.text()).toContain('你好，我在。')
  })

  it('starts a new draft after sending the first message and pressing Escape', async () => {
    stubFetch()
    const { wrapper, quick } = await mountStandalone()

    expect(quick.chatId).toBeNull()

    await wrapper.find('[data-test="chat-input"]').setValue('Hello new chat')
    await wrapper.find('[data-test="chat-send-btn"]').trigger('click')
    await flushPromises()
    expect(quick.chatId).toBe(1)

    // Simulate stream completion before pressing Escape
    quick.running = false
    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }))
    await flushPromises()
    expect(quick.chatId).toBeNull()
    expect(wrapper.text()).toContain('你好，我是快捷助手')
  })

  it('loads prompt-polish settings and applies polished prompt into quick assistant input', async () => {
    vi.spyOn(chatsApi, 'streamEphemeralChat').mockImplementation(async (_groupId, _messages, opts) => {
      opts.onDelta('请帮我编写一个完整的自动化部署脚本，并附带错误处理与日志输出。')
    })
    stubFetch({ promptPolish: { enabled: true, modelId: 1 } })
    const { wrapper } = await mountStandalone()

    const polishBtn = wrapper.find('[data-test="prompt-polish-btn"]')
    expect(polishBtn.exists()).toBe(true)

    const input = wrapper.find<HTMLTextAreaElement>('[data-test="chat-input"]')
    await input.setValue('写一个部署脚本')
    await polishBtn.trigger('click')
    await flushPromises()

    const confirmBtn = document.querySelector<HTMLButtonElement>('[data-test="prompt-polish-confirm"]')
    expect(confirmBtn).toBeTruthy()
    confirmBtn!.click()
    await flushPromises()

    expect(input.element.value).toBe('请帮我编写一个完整的自动化部署脚本，并附带错误处理与日志输出。')
    wrapper.unmount()
  })

  it('supports @ knowledge doc mention, capsule tag, and sends <knowledge_doc /> tag', async () => {
    vi.spyOn(knowledgeApi, 'listKnowledgeBases').mockResolvedValue({
      bases: [{ id: 1, slug: 'inbox', name: '收集箱', description: '', isInbox: true, sortOrder: 0, docCount: 1, createdAt: '', updatedAt: '' }],
    })
    vi.spyOn(knowledgeApi, 'getKnowledgeTree').mockResolvedValue({
      kbSlug: 'inbox',
      docCount: 1,
      nodes: [{ name: 'api.md', path: 'specs/api.md', type: 'file' }],
    })

    const calls = stubFetch()
    const { wrapper } = await mountStandalone()

    const input = wrapper.find<HTMLTextAreaElement>('[data-test="chat-input"]')
    input.element.value = '@'
    input.element.selectionStart = 1
    input.element.selectionEnd = 1
    await input.trigger('input')
    await flushPromises()
    await new Promise((r) => setTimeout(r, 20))
    await flushPromises()

    const dropdownItem = wrapper.find('[role="option"]')
    expect(dropdownItem.exists()).toBe(true)
    expect(dropdownItem.text()).toContain('api.md')

    await dropdownItem.trigger('mousedown')
    await flushPromises()

    expect(wrapper.find('[data-test="composer-attachment-tags"]').exists()).toBe(true)
    expect(wrapper.text()).toContain('收集箱 / api.md')

    await input.setValue('总结一下这份文档')
    await wrapper.find('[data-test="chat-send-btn"]').trigger('click')
    await flushPromises()

    const createCall = calls.find(
      (c) => c.url.endsWith('/api/chats') && c.init?.method === 'POST',
    )
    expect(createCall).toBeTruthy()
    const body = JSON.parse(String(createCall!.init?.body))
    expect(body.text).toContain('总结一下这份文档')
    expect(body.text).toContain('<knowledge_doc kb="inbox" path="specs/api.md" title="收集箱 / api.md" />')
    expect(wrapper.find('[data-test="composer-attachment-tags"]').exists()).toBe(false)

    wrapper.unmount()
  })
})
