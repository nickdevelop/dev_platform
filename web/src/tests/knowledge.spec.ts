import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createAppRouter } from '../router'
import { useAuthStore } from '../stores/auth'
import { useAgentsStore } from '../stores/agents'
import { useKnowledgeStore } from '../stores/knowledge'
import { useSessionsStore } from '../stores/sessions'
import KnowledgeView from '../features/knowledge/KnowledgeView.vue'
import KnowledgeSidebar from '../features/knowledge/KnowledgeSidebar.vue'
import KnowledgeDocPane from '../features/knowledge/KnowledgeDocPane.vue'

vi.mock('../api/knowledge', () => ({
  getKnowledgeWorkspace: vi.fn(async () => ({
    organizerProjectId: 99,
    organizerBackend: 'builtin',
    rootPath: '/tmp/data/knowledge',
  })),
  listKnowledgeBases: vi.fn(async () => ({
    bases: [
      {
        id: 1,
        slug: 'inbox',
        name: '收集箱',
        description: '默认收集箱',
        isInbox: true,
        sortOrder: -1000,
        docCount: 1,
        createdAt: '2026-12-15T00:00:00Z',
        updatedAt: '2026-12-15T00:00:00Z',
      },
      {
        id: 2,
        slug: 'arch-specs',
        name: '架构规范',
        description: '五层边界与 UI 规范',
        isInbox: false,
        sortOrder: 0,
        docCount: 1,
        createdAt: '2026-12-15T00:00:00Z',
        updatedAt: '2026-12-15T00:00:00Z',
      },
    ],
  })),
  getKnowledgeTree: vi.fn(async (slug: string) => ({
    kbSlug: slug,
    docCount: 1,
    nodes:
      slug === 'inbox'
        ? [{ type: 'file', name: '2026-12-15-note.md', path: '2026-12-15-note.md', updatedAt: '2026-12-15 16:00' }]
        : [
            {
              type: 'folder',
              name: 'backend',
              path: 'backend',
              children: [{ type: 'file', name: 'boundaries.md', path: 'backend/boundaries.md', updatedAt: '2026-12-15 16:00' }],
            },
          ],
  })),
  readKnowledgeDoc: vi.fn(async (slug: string, path: string) => ({
    kbSlug: slug,
    path,
    name: path.split('/').pop() || path,
    content: '---\ntitle: 测试文档\ntags: [SSE]\n---\n\n# 标题\n\n正文内容。',
    frontmatter: {
      title: '测试文档',
      sourceSession: 'sess-128',
      tags: ['SSE'],
    },
    updatedAt: '2026-12-15 16:00',
  })),
  saveKnowledgeDoc: vi.fn(async (slug: string, body: { path: string; content: string }) => ({
    kbSlug: slug,
    path: body.path,
    name: body.path.split('/').pop() || body.path,
    content: body.content,
    frontmatter: {},
    updatedAt: '2026-12-15 16:05',
  })),
  createKnowledgeBase: vi.fn(),
  updateKnowledgeBase: vi.fn(),
  deleteKnowledgeBase: vi.fn(),
  createKnowledgeDir: vi.fn(),
  renameKnowledgeNode: vi.fn(),
  moveKnowledgeNode: vi.fn(),
  deleteKnowledgeNode: vi.fn(),
}))

describe('knowledge feature', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    const auth = useAuthStore()
    auth.$patch({ authenticated: true, sessionChecked: true })
    const agents = useAgentsStore()
    agents.$patch({
      backendsLoaded: true,
      backends: [
        {
          backend: 'builtin',
          label: '内置 Agent',
          order: 1,
          enabled: true,
          capabilities: {
            streaming: true,
            sessionDiscovery: false,
            sessionContinue: false,
            stop: true,
            interrupt: true,
            modelSelection: true,
            toolCallEvents: true,
            toolConfirmation: true,
            sessionHistory: true,
            rawEvents: false,
          },
        },
      ],
    })
  })

  it('renders KnowledgeOverviewPage on /knowledge with stats, table and AI drawer toggle', async () => {
    const router = createAppRouter()
    await router.push('/knowledge')
    await router.isReady()

    const sessions = useSessionsStore()
    vi.spyOn(sessions, 'loadSessions').mockResolvedValue()

    const wrapper = mount(KnowledgeView, {
      global: {
        plugins: [router],
        stubs: {
          SessionChatPanel: true,
          ModelSelect: true,
        },
      },
    })
    await flushPromises()

    const store = useKnowledgeStore()
    expect(wrapper.find('[data-test="knowledge-overview-page"]').exists()).toBe(true)
    expect(wrapper.find('[data-test="kb-stat-all"]').text()).toContain('2')
    expect(wrapper.find('[data-test="kb-stat-inbox"]').text()).toContain('1')
    expect(wrapper.find('[data-test="kb-row-inbox"]').exists()).toBe(true)
    expect(wrapper.find('[data-test="kb-row-arch-specs"]').exists()).toBe(true)

    expect(store.aiDrawerOpen).toBe(false)
    const toggleBtn = wrapper.find('[data-test="kb-toggle-ai-btn"]')
    expect(toggleBtn.text()).toBe('AI 整理助手')
    await toggleBtn.trigger('click')
    expect(store.aiDrawerOpen).toBe(true)
    expect(toggleBtn.text()).toBe('收起 AI 整理')
    await toggleBtn.trigger('click')
    expect(store.aiDrawerOpen).toBe(false)
  })

  it('loads workspace, bases, tree and opens first document in preview mode without split', async () => {
    const router = createAppRouter()
    await router.push('/knowledge/inbox')
    await router.isReady()

    const sessions = useSessionsStore()
    vi.spyOn(sessions, 'loadSessions').mockResolvedValue()

    const wrapper = mount(KnowledgeView, {
      global: {
        plugins: [router],
        stubs: {
          CodeView: {
            name: 'CodeView',
            props: ['content', 'filePath'],
            template: '<div data-test="stub-code-view">{{ content }}</div>',
          },
          SessionChatPanel: true,
          ModelSelect: true,
        },
      },
    })
    await flushPromises()

    const store = useKnowledgeStore()
    expect(wrapper.find('[data-test="knowledge-workspace-page"]').exists()).toBe(true)
    expect(wrapper.find('[data-test="kb-back-overview-btn"]').exists()).toBe(true)
    expect(wrapper.find('[data-test="kb-header-switcher"]').exists()).toBe(true)
    expect(wrapper.find('[data-test="kb-toggle-tree-btn"]').exists()).toBe(true)
    expect(store.workspace?.organizerProjectId).toBe(99)
    expect(store.bases).toHaveLength(2)
    expect(store.activeDocPath).toBe('2026-12-15-note.md')
    expect(wrapper.find('[data-test="kb-active-title"]').text()).toBe('收集箱')
    expect(wrapper.find('[data-test="doc-meta-strip"]').text()).toContain('sess-128')

    // Frontmatter is stripped in preview mode; only preview & source exist (no split)
    const preview = wrapper.find('[data-test="markdown-preview"]')
    expect(preview.exists()).toBe(true)
    expect(preview.text()).toContain('标题')
    expect(preview.text()).not.toContain('sourceSession')
    expect(wrapper.text()).not.toContain('分屏')

    // AI organizer drawer defaults to collapsed and can be toggled open/closed
    expect(store.aiDrawerOpen).toBe(false)
    const toggleBtn = wrapper.find('[data-test="kb-toggle-ai-btn"]')
    expect(toggleBtn.text()).toBe('AI 整理助手')
    await toggleBtn.trigger('click')
    expect(store.aiDrawerOpen).toBe(true)
    expect(toggleBtn.text()).toBe('收起 AI 整理')
    await toggleBtn.trigger('click')
    expect(store.aiDrawerOpen).toBe(false)
  })

  it('renders KnowledgeSidebar with inbox pinned and custom base cards', async () => {
    const router = createAppRouter()
    await router.push('/knowledge/inbox')
    await router.isReady()

    const store = useKnowledgeStore()
    await store.initialize()

    const wrapper = mount(KnowledgeSidebar, {
      global: {
        plugins: [router],
      },
    })
    await flushPromises()

    expect(wrapper.find('[data-test="kb-card-inbox"]').exists()).toBe(true)
    expect(wrapper.find('[data-test="kb-card-arch-specs"]').exists()).toBe(true)
  })

  it('switches KnowledgeDocPane between preview and source and tracks dirty state', async () => {
    const store = useKnowledgeStore()
    await store.initialize()
    await store.selectBase('inbox')

    const wrapper = mount(KnowledgeDocPane, {
      global: {
        stubs: {
          CodeView: {
            name: 'CodeView',
            props: ['content', 'filePath'],
            template: '<div data-test="stub-code-view" />',
          },
        },
      },
    })
    await flushPromises()

    expect(store.viewMode).toBe('preview')
    expect(store.isDirty).toBe(false)

    store.setDraftContent('---\ntitle: 测试文档\n---\n\n# 修改后')
    await flushPromises()
    expect(store.isDirty).toBe(true)
    expect(wrapper.find('[data-test="doc-dirty-dot"]').exists()).toBe(true)

    await store.saveCurrentDoc()
    expect(store.isDirty).toBe(false)
  })
})
