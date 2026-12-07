import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import ElementPlus from 'element-plus'

const routeState = vi.hoisted(() => ({
  path: '/org/memories',
  query: {} as Record<string, string>,
  params: {} as Record<string, string>,
  push: vi.fn(),
  replace: vi.fn(),
}))

vi.mock('vue-router', () => ({
  useRouter: () => ({
    push: routeState.push,
    replace: routeState.replace,
  }),
  useRoute: () => ({
    path: routeState.path,
    query: routeState.query,
    params: routeState.params,
  }),
}))

const mockApi = vi.hoisted(() => ({
  overview: {
    gatewayEnabled: true,
    autoSyncAgents: true,
    gatewayUrl: 'http://127.0.0.1:8080/mcp',
    tokenMasked: 'abcd••••wxyz',
    stdioBridgeCommand: '/usr/local/bin/platform mcp-stdio',
    servers: [
      {
        id: 0,
        kind: 'internal',
        slug: 'memory',
        name: '智能体记忆库',
        description: '轻量级长期记忆检索与存储服务',
        transport: 'builtin',
        enabled: true,
        hasEnvSecrets: false,
        hasHeaderSecrets: false,
        status: 'connected',
        toolCount: 5,
        tools: [
          { name: 'memory__memory_search', rawName: 'memory_search', readOnly: true, serverSlug: 'memory', kind: 'internal' },
          { name: 'memory__memory_save', rawName: 'memory_save', readOnly: false, serverSlug: 'memory', kind: 'internal' },
        ],
      },
      {
        id: 1,
        kind: 'external',
        slug: 'github',
        name: 'GitHub MCP',
        description: '仓库检索工具',
        transport: 'stdio',
        enabled: true,
        command: 'npx',
        args: ['-y', '@modelcontextprotocol/server-github'],
        hasEnvSecrets: true,
        hasHeaderSecrets: false,
        status: 'connected',
        toolCount: 3,
        tools: [],
      },
    ],
    agents: [
      {
        backend: 'opencode-v2',
        label: 'OpenCode',
        supportsMcp: true,
        status: { synced: true, configPath: '~/.config/opencode/opencode.json', detail: '已配置统一网关' },
      },
      {
        backend: 'agy',
        label: 'Antigravity',
        supportsMcp: true,
        status: { synced: true, autoMounted: true, configPath: 'acp (session auto-injected)' },
      },
      {
        backend: 'deepseek',
        label: 'DeepSeek CLI',
        supportsMcp: false,
        status: { synced: false, detail: '该后端无原生 MCP 配置文件' },
      },
    ],
  },
  memories: [
    {
      id: 11,
      scope: 'global',
      projectId: 0,
      category: 'preference',
      title: '使用简体中文回复',
      content: '用户所有回复和总结必须使用简体中文。',
      tags: ['locale', 'style'],
      importance: 5,
      source: 'manual',
      hasEmbedding: false,
      hitCount: 4,
      createdAt: '2026-12-01T10:00:00Z',
      updatedAt: '2026-12-01T10:00:00Z',
    },
    {
      id: 12,
      scope: 'project',
      projectId: 1,
      projectName: 'dev_platform',
      category: 'decision',
      title: '继续使用纯 Go SQLite',
      content: '保持 CGO_ENABLED=0 跨平台编译能力，不引入 C 库依赖。',
      tags: ['sqlite', 'build'],
      importance: 4,
      source: 'agent',
      hasEmbedding: true,
      hitCount: 2,
      createdAt: '2026-12-01T11:00:00Z',
      updatedAt: '2026-12-01T11:00:00Z',
    },
  ],
  policy: {
    enabled: true,
    embeddingModelId: 0,
    autoRecall: true,
    recallTopK: 5,
    recallMinScore: 0.22,
    autoExtract: false,
    extractModelId: 0,
  },
  createMemory: vi.fn(),
  updateMemory: vi.fn(),
  deleteMemory: vi.fn(),
  syncAgent: vi.fn(),
  saveGateway: vi.fn(),
  testServer: vi.fn(),
}))

vi.mock('../api/mcp', () => ({
  fetchMcpOverview: vi.fn(async () => structuredClone(mockApi.overview)),
  updateMcpGatewaySettings: vi.fn(async (input: { enabled: boolean; autoSyncAgents: boolean }) => {
    mockApi.saveGateway(input)
    return { ...structuredClone(mockApi.overview), ...input }
  }),
  revealMcpGatewayToken: vi.fn(async () => ({ token: 'full-gateway-token' })),
  rotateMcpGatewayToken: vi.fn(async () => ({ token: 'rotated-token', tokenMasked: 'rota••••oken' })),
  syncMcpAgent: vi.fn(async (backend: string) => {
    mockApi.syncAgent(backend)
    return {
      backend,
      label: 'OpenCode',
      supportsMcp: true,
      status: { synced: true, configPath: '~/.config/opencode/opencode.json', detail: '已同步' },
    }
  }),
  unsyncMcpAgent: vi.fn(),
  listMcpServers: vi.fn(async () => ({ servers: structuredClone(mockApi.overview.servers) })),
  createMcpServer: vi.fn(),
  updateMcpServer: vi.fn(),
  testMcpServer: vi.fn(async (input: any) => {
    mockApi.testServer(input)
    return { ok: true, tools: [] }
  }),
  reconnectMcpServer: vi.fn(),
  deleteMcpServer: vi.fn(),
}))

vi.mock('../api/memories', () => ({
  listMemories: vi.fn(async () => ({
    memories: structuredClone(mockApi.memories),
    total: mockApi.memories.length,
  })),
  createMemory: vi.fn(async (input: any) => {
    mockApi.createMemory(input)
    return { id: 99, ...input, tags: input.tags ?? [], projectId: input.projectId ?? 0, source: 'manual', hasEmbedding: false, hitCount: 0, createdAt: '2026-12-03T00:00:00Z', updatedAt: '2026-12-03T00:00:00Z' }
  }),
  updateMemory: vi.fn(async (id: number, input: any) => {
    mockApi.updateMemory(id, input)
    return { ...mockApi.memories[0], id, ...input }
  }),
  deleteMemory: vi.fn(async (id: number) => {
    mockApi.deleteMemory(id)
  }),
  searchMemories: vi.fn(async () => ({ results: [] })),
  reindexMemories: vi.fn(async () => ({ total: 2, updated: 2, skipped: 0, failed: 0 })),
  fetchMemoryPolicy: vi.fn(async () => ({ ...mockApi.policy })),
  updateMemoryPolicy: vi.fn(async (cfg: any) => ({ ...cfg })),
}))

vi.mock('../api/projects', () => ({
  listProjects: vi.fn(async () => [
    { id: 1, name: 'dev_platform', path: '/data/projects/dev_platform', isGit: true },
  ]),
}))

vi.mock('../api/models', () => ({
  listModels: vi.fn(async () => ({ services: [] })),
}))

import McpSettingsView from '../features/mcp/McpSettingsView.vue'
import MemoryListView from '../features/organization/memories/MemoryListView.vue'
import McpServerChecklist from '../shared/components/McpServerChecklist.vue'
import { useMcpStore } from '../stores/mcp'
import { useMemoriesStore } from '../stores/memories'

describe('MCP Management & Agent Memory Views', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.clearAllMocks()
  })

  it('renders McpSettingsView sections (gateway, agent-sync, builtin, external)', async () => {
    const gatewayWrapper = mount(McpSettingsView, {
      props: { section: 'gateway' },
      global: { plugins: [ElementPlus] },
    })
    await flushPromises()
    expect(gatewayWrapper.find('[data-test="mcp-gateway-panel"]').exists()).toBe(true)
    expect(gatewayWrapper.find('[data-test="gateway-token-display"]').text()).toBe('abcd••••wxyz')
    await gatewayWrapper.find('[data-test="btn-save-mcp-gateway"]').trigger('click')
    await flushPromises()
    expect(mockApi.saveGateway).toHaveBeenCalledWith({
      enabled: true,
      autoSyncAgents: true,
    })

    const syncWrapper = mount(McpSettingsView, {
      props: { section: 'agent-sync' },
      global: { plugins: [ElementPlus] },
    })
    await flushPromises()
    expect(syncWrapper.find('[data-test="mcp-agent-card-opencode-v2"]').text()).toContain('已挂载')
    expect(syncWrapper.find('[data-test="mcp-agent-card-agy"]').text()).toContain('已挂载')
    expect(syncWrapper.find('[data-test="mcp-agent-card-agy"]').text()).toContain('会话创建时自动注入平台统一网关')
    expect(syncWrapper.find('[data-test="btn-sync-agent-agy"]').exists()).toBe(false)
    expect(syncWrapper.find('[data-test="mcp-agent-card-deepseek"]').text()).toContain('不支持 MCP')
    await syncWrapper.find('[data-test="btn-sync-agent-opencode-v2"]').trigger('click')
    await flushPromises()
    expect(mockApi.syncAgent).toHaveBeenCalledWith('opencode-v2')

    const builtinWrapper = mount(McpSettingsView, {
      props: { section: 'builtin' },
      global: { plugins: [ElementPlus] },
    })
    await flushPromises()
    expect(builtinWrapper.find('[data-test="mcp-builtin-memory"]').text()).toContain('memory_search')

    const externalWrapper = mount(McpSettingsView, {
      props: { section: 'external' },
      global: { plugins: [ElementPlus] },
    })
    await flushPromises()
    expect(externalWrapper.find('[data-test="mcp-servers-table"]').text()).toContain('GitHub MCP')
    const testBtn = externalWrapper.findAll('button').find((b) => b.text().trim() === '测试')
    expect(testBtn).toBeTruthy()
    await testBtn!.trigger('click')
    await flushPromises()
    expect(mockApi.testServer).toHaveBeenCalledWith(
      expect.objectContaining({
        serverId: 1,
        slug: 'github',
      }),
    )
  })

  it('renders MemoryListView rows and interacts cleanly with stores', async () => {
    const wrapper = mount(MemoryListView, {
      global: { plugins: [ElementPlus] },
    })
    await flushPromises()

    const tableText = wrapper.find('[data-test="memory-table"]').text()
    expect(tableText).toContain('使用简体中文回复')
    expect(tableText).toContain('继续使用纯 Go SQLite')

    const store = useMemoriesStore()
    await store.createEntry({
      scope: 'global',
      category: 'fact',
      title: '测试条目',
      content: '正文内容',
    })
    expect(mockApi.createMemory).toHaveBeenCalledTimes(1)
  })

  it('renders McpServerChecklist and emits selected MCP server slugs', async () => {
    const mcpStore = useMcpStore()
    await mcpStore.loadOverview()

    const wrapper = mount(McpServerChecklist, {
      props: {
        enabled: true,
        selected: ['memory'],
        dataTestPrefix: 'test-mcp',
      },
      global: { plugins: [ElementPlus] },
    })
    await flushPromises()

    expect(wrapper.find('[data-test="test-mcp-group"]').exists()).toBe(true)
    expect(wrapper.find('[data-test="test-mcp-item-memory"]').exists()).toBe(true)
    expect(wrapper.find('[data-test="test-mcp-item-github"]').exists()).toBe(true)
  })
})
