import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createMemoryHistory, createRouter } from 'vue-router'
import ChatPanel from '../features/chat/pure/ChatPanel.vue'

function makeJsonResponse(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  })
}

describe('ChatPanel three-column workbench', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    localStorage.clear()
  })

  afterEach(() => {
    vi.unstubAllGlobals()
  })

  it('renders left assistants column, center conversation column, and right sessions column and scopes chats by assistant', async () => {
    const requestedUrls: string[] = []

    vi.stubGlobal(
      'fetch',
      vi.fn(async (input: RequestInfo | URL) => {
        const url = String(input)
        requestedUrls.push(url)

        if (url.includes('/api/chat-groups')) {
          return makeJsonResponse({
            groups: [
              {
                id: 1,
                name: '代码助手',
                systemPrompt: '专注代码分析',
                createdAt: '2026-12-01T10:00:00Z',
                updatedAt: '2026-12-01T10:00:00Z',
              },
              {
                id: 2,
                name: '写作助手',
                systemPrompt: '专注文档润色',
                createdAt: '2026-12-01T10:00:00Z',
                updatedAt: '2026-12-01T10:00:00Z',
              },
            ],
          })
        }

        if (url.includes('/api/chats?limit=20&groupId=1')) {
          return makeJsonResponse({
            chats: [
              {
                id: 101,
                groupId: 1,
                title: '排查内存泄漏',
                modelId: 1,
                modelName: 'test-model',
                running: false,
                createdAt: '2026-12-02T09:00:00Z',
                updatedAt: '2026-12-02T09:30:00Z',
              },
            ],
            total: 1,
          })
        }

        if (url.includes('/api/chats?')) {
          return makeJsonResponse({
            chats: [
              {
                id: 101,
                groupId: 1,
                title: '排查内存泄漏',
                modelId: 1,
                modelName: 'test-model',
                running: false,
                createdAt: '2026-12-02T09:00:00Z',
                updatedAt: '2026-12-02T09:30:00Z',
              },
              {
                id: 102,
                groupId: 2,
                title: '周报润色',
                modelId: 1,
                modelName: 'test-model',
                running: false,
                createdAt: '2026-12-02T10:00:00Z',
                updatedAt: '2026-12-02T10:30:00Z',
              },
            ],
            total: 2,
          })
        }

        if (url.includes('/api/model-services')) {
          return makeJsonResponse({ services: [] })
        }

        return makeJsonResponse({})
      }),
    )

    const router = createRouter({
      history: createMemoryHistory(),
      routes: [
        { path: '/chat', name: 'chat', component: ChatPanel },
        { path: '/chat/:chatId', name: 'chat-detail', component: ChatPanel, props: (r) => ({ chatId: Number(r.params.chatId) }) },
      ],
    })
    await router.push('/chat')
    await router.isReady()

    const wrapper = mount(ChatPanel, {
      global: {
        plugins: [router],
        stubs: {
          MessageView: true,
          ChatComposer: true,
        },
      },
    })
    await flushPromises()

    // Three columns exist
    expect(wrapper.find('[data-test="chat-assistants-col"]').exists()).toBe(true)
    expect(wrapper.find('[data-test="chat-main-col"]').exists()).toBe(true)
    expect(wrapper.find('[data-test="chat-sessions-col"]').exists()).toBe(true)

    // Left column lists only real assistants (no virtual "all" or "ungrouped")
    expect(wrapper.find('[data-test="assistant-item-all"]').exists()).toBe(false)
    expect(wrapper.find('[data-test="assistant-item-ungrouped"]').exists()).toBe(false)
    expect(wrapper.find('[data-test="assistant-item-1"]').text()).toContain('代码助手')
    expect(wrapper.find('[data-test="assistant-item-2"]').text()).toContain('写作助手')

    // First real assistant is auto-selected on initial load
    expect(wrapper.find('[data-test="assistant-item-1"]').classes()).toContain('active')
    expect(requestedUrls.some((u) => u.includes('groupId=1'))).toBe(true)
    expect(wrapper.find('[data-test="chat-session-item-101"]').exists()).toBe(true)
    expect(wrapper.find('[data-test="chat-session-item-102"]').exists()).toBe(false)
    expect(wrapper.find('[data-test="chat-welcome"]').text()).toContain('你好，我是代码助手')
    expect(wrapper.find('[data-test="chat-welcome"]').text()).not.toContain('专注代码分析')

    // Click conversation 101 -> even if ChatPanel is remounted on /chat/101,
    // selected assistant stays on assistant 1.
    await wrapper.find('[data-test="chat-session-item-101"]').trigger('click')
    await flushPromises()
    expect(router.currentRoute.value.path).toBe('/chat/101')
    expect(wrapper.find('[data-test="assistant-item-1"]').classes()).toContain('active')

    wrapper.unmount()
    const remounted = mount(ChatPanel, {
      props: { chatId: 101 },
      global: {
        plugins: [router],
        stubs: {
          MessageView: true,
          ChatComposer: true,
        },
      },
    })
    await flushPromises()
    expect(remounted.find('[data-test="assistant-item-1"]').classes()).toContain('active')
    expect(remounted.find('[data-test="chat-session-item-101"]').exists()).toBe(true)
    expect(remounted.find('[data-test="chat-session-item-102"]').exists()).toBe(false)
  })

  it('groups right-column conversations by time bucket and omits timestamps on cards', async () => {
    const now = new Date()
    const todayIso = new Date(now.getFullYear(), now.getMonth(), now.getDate(), 10, 0).toISOString()
    const yesterdayIso = new Date(now.getFullYear(), now.getMonth(), now.getDate() - 1, 10, 0).toISOString()
    const olderIso = new Date(now.getFullYear() - 1, 0, 10, 10, 0).toISOString()

    vi.stubGlobal(
      'fetch',
      vi.fn(async (input: RequestInfo | URL) => {
        const url = String(input)
        if (url.includes('/api/chat-groups')) return makeJsonResponse({ groups: [] })
        if (url.includes('/api/model-services')) return makeJsonResponse({ services: [] })
        if (url.includes('/api/chats?')) {
          return makeJsonResponse({
            chats: [
              { id: 1, groupId: 0, title: '今天的对话', modelId: 1, modelName: 'm', running: false, createdAt: todayIso, updatedAt: todayIso },
              { id: 2, groupId: 0, title: '昨天的对话', modelId: 1, modelName: 'm', running: false, createdAt: yesterdayIso, updatedAt: yesterdayIso },
              { id: 3, groupId: 0, title: '很久以前的对话', modelId: 1, modelName: 'm', running: false, createdAt: olderIso, updatedAt: olderIso },
            ],
            total: 3,
          })
        }
        return makeJsonResponse({})
      }),
    )

    const router = createRouter({
      history: createMemoryHistory(),
      routes: [
        { path: '/chat', name: 'chat', component: ChatPanel },
        { path: '/chat/:chatId', name: 'chat-detail', component: ChatPanel, props: (r) => ({ chatId: Number(r.params.chatId) }) },
      ],
    })
    await router.push('/chat')
    await router.isReady()

    const wrapper = mount(ChatPanel, {
      global: {
        plugins: [router],
        stubs: { MessageView: true, ChatComposer: true },
      },
    })
    await flushPromises()

    expect(wrapper.find('[data-test="chat-time-group-今天"]').exists()).toBe(true)
    expect(wrapper.find('[data-test="chat-time-group-昨天"]').exists()).toBe(true)
    expect(wrapper.find('[data-test="chat-time-group-更久之前"]').exists()).toBe(true)
    expect(wrapper.find('[data-test="chat-time-group-本周"]').exists()).toBe(false)
    expect(wrapper.find('[data-test="chat-time-group-本月"]').exists()).toBe(false)
    expect(wrapper.find('[data-test="chat-session-item-1"]').text()).toBe('今天的对话')
    expect(wrapper.find('.session-card-meta').exists()).toBe(false)
    expect(wrapper.find('[data-test="chat-session-del-1"]').exists()).toBe(false)
    expect(wrapper.find('.session-card-del').exists()).toBe(false)
  })
})
