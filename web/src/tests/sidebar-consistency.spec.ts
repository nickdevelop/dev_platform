import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createMemoryHistory, createRouter } from 'vue-router'
import UnifiedLeftNav from '../features/workspace/UnifiedLeftNav.vue'
import KnowledgeSidebar from '../features/knowledge/KnowledgeSidebar.vue'
import SettingsModal from '../features/settings/SettingsModal.vue'
import OrganizationView from '../features/organization/OrganizationView.vue'
import McpView from '../features/mcp/McpView.vue'

describe('v4 Navigation & Sidebar Consistency', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    localStorage.clear()
    delete (window as any).desktopAPI
    vi.stubGlobal(
      'fetch',
      vi.fn(async () => new Response(JSON.stringify({}), { status: 200 })),
    )
  })

  afterEach(() => {
    vi.unstubAllGlobals()
  })

  it('UnifiedLeftNav renders 6 primary entries, recent sessions, single-expand project tree, and footer', async () => {
    const router = createRouter({
      history: createMemoryHistory(),
      routes: [
        { path: '/', name: 'home', component: { template: '<div />' } },
        { path: '/chat', name: 'chat', component: { template: '<div />' } },
        { path: '/tasks', name: 'tasks', component: { template: '<div />' } },
        { path: '/knowledge', name: 'knowledge', component: { template: '<div />' } },
        { path: '/org/prompts', name: 'org-prompts', component: { template: '<div />' } },
        { path: '/mcp/gateway', name: 'mcp-gateway', component: { template: '<div />' } },
      ],
    })
    await router.push('/')
    await router.isReady()

    const wrapper = mount(UnifiedLeftNav, {
      props: {
        activeProjectId: null,
        activeSessionId: null,
        width: 248,
      },
      global: {
        plugins: [router],
        stubs: { ProjectTree: true },
      },
    })
    await flushPromises()

    // 6 locked primary nav items
    const navItems = wrapper.findAll('[data-test="primary-nav"] .nav-item')
    expect(navItems).toHaveLength(6)
    expect(navItems.map((el) => el.find('.nav-label').text())).toEqual([
      '新建会话',
      '对话',
      '任务',
      '知识库',
      '组织与团队',
      'MCP 与技能',
    ])
    expect(wrapper.find('[data-test="nav-tasks"] .nav-badge').exists()).toBe(false)
    expect(wrapper.find('[data-test="nav-mcp"] .nav-badge').exists()).toBe(false)

    // Cross-project recent & projects sections + task switch & manage button
    expect(wrapper.find('[data-test="recent-sessions-section"]').exists()).toBe(true)
    expect(wrapper.find('[data-test="toggle-recent-section"]').exists()).toBe(true)
    expect(wrapper.find('[data-test="projects-section"]').exists()).toBe(true)
    expect(wrapper.find('[data-test="show-task-sessions"]').exists()).toBe(true)
    expect(wrapper.find('[data-test="btn-projects-management"]').exists()).toBe(true)
    expect(wrapper.find('.sidebar-search-input .el-input__prefix').exists()).toBe(true)

    // Footer buttons (Settings / Connect / Logout); Web mode disables connect button
    expect(wrapper.find('[data-test="footer-settings-btn"]').exists()).toBe(true)
    const connBtn = wrapper.find('[data-test="footer-connect-btn"]')
    expect(connBtn.exists()).toBe(true)
    expect(connBtn.attributes('disabled')).toBeDefined()
    expect(wrapper.find('[data-test="footer-logout-btn"]').exists()).toBe(true)
  })

  it('UnifiedLeftNav collapses and expands the recent sessions section and persists state', async () => {
    const router = createRouter({
      history: createMemoryHistory(),
      routes: [
        { path: '/', name: 'home', component: { template: '<div />' } },
        { path: '/chat', name: 'chat', component: { template: '<div />' } },
        { path: '/tasks', name: 'tasks', component: { template: '<div />' } },
        { path: '/knowledge', name: 'knowledge', component: { template: '<div />' } },
        { path: '/org/prompts', name: 'org-prompts', component: { template: '<div />' } },
        { path: '/mcp/gateway', name: 'mcp-gateway', component: { template: '<div />' } },
      ],
    })
    await router.push('/')
    await router.isReady()

    const wrapper = mount(UnifiedLeftNav, {
      props: {
        activeProjectId: null,
        activeSessionId: null,
        width: 248,
      },
      global: {
        plugins: [router],
        stubs: { ProjectTree: true },
      },
    })
    await flushPromises()

    const toggle = wrapper.find('[data-test="toggle-recent-section"]')
    expect(toggle.attributes('aria-expanded')).toBe('true')
    expect(wrapper.find('.recent-empty').exists()).toBe(true)

    await toggle.trigger('click')
    expect(toggle.attributes('aria-expanded')).toBe('false')
    expect(wrapper.find('.recent-empty').exists()).toBe(false)
    expect(localStorage.getItem('dev-platform-recent-sessions-collapsed')).toBe('true')

    await toggle.trigger('click')
    expect(toggle.attributes('aria-expanded')).toBe('true')
    expect(wrapper.find('.recent-empty').exists()).toBe(true)
    expect(localStorage.getItem('dev-platform-recent-sessions-collapsed')).toBe('false')
  })

  it('SettingsModal hides shortcuts in Web mode and shows expandable AI capability menus', async () => {
    const webWrapper = mount(SettingsModal, {
      props: { visible: true, activeTab: 'appearance', activeSubKey: '' },
      global: {
        stubs: {
          AppearanceSettings: true,
          ConnectionSettings: true,
          ProxySettings: true,
          TerminalSettingsView: true,
          ShortcutSettings: true,
          ModelServiceView: true,
          AgentSettingsView: true,
          AssistantEngineView: true,
          CoderEngineView: true,
          OrchestratorEngineView: true,
        },
      },
    })
    await flushPromises()

    expect(webWrapper.find('[data-test="settings-nav-appearance"]').exists()).toBe(true)
    expect(webWrapper.find('[data-test="settings-nav-writing"]').exists()).toBe(true)
    expect(webWrapper.find('[data-test="settings-nav-shortcuts"]').exists()).toBe(false)
    expect(webWrapper.find('[data-test="settings-nav-models"]').exists()).toBe(true)
    expect(webWrapper.find('[data-test="settings-nav-agents"]').exists()).toBe(true)
    expect(webWrapper.find('[data-test="settings-nav-engines"]').exists()).toBe(true)
    await webWrapper.setProps({ activeTab: 'engines', activeSubKey: 'assistant' })
    expect(webWrapper.find('[data-test="settings-sub-engine-assistant"]').exists()).toBe(true)
    expect(webWrapper.find('[data-test="settings-sub-engine-coder"]').exists()).toBe(true)
    expect(webWrapper.find('[data-test="settings-sub-engine-orchestrator"]').exists()).toBe(true)

    // Desktop mode exposes shortcuts
    ;(window as any).desktopAPI = { getShortcuts: vi.fn() }
    const desktopWrapper = mount(SettingsModal, {
      props: { visible: true, activeTab: 'appearance', activeSubKey: '' },
      global: {
        stubs: {
          AppearanceSettings: true,
          ConnectionSettings: true,
          ProxySettings: true,
          TerminalSettingsView: true,
          ShortcutSettings: true,
          ModelServiceView: true,
          AgentSettingsView: true,
          AssistantEngineView: true,
          CoderEngineView: true,
          OrchestratorEngineView: true,
        },
      },
    })
    await flushPromises()
    expect(desktopWrapper.find('[data-test="settings-nav-shortcuts"]').exists()).toBe(true)
    delete (window as any).desktopAPI
  })

  it('KnowledgeSidebar conforms to embedded Master-Detail standards', () => {
    const kbWrapper = mount(KnowledgeSidebar)
    expect(kbWrapper.find('.sidebar-actions').exists()).toBe(true)
    expect(kbWrapper.find('.sidebar-search-bar .el-input').exists()).toBe(true)
  })

  it('OrganizationView and McpView render top Sub-Nav tabs', async () => {
    const router = createRouter({
      history: createMemoryHistory(),
      routes: [
        { path: '/org/prompts', name: 'org-prompts', component: { template: '<div />' } },
        { path: '/org/assistants', name: 'org-assistants', component: { template: '<div />' } },
        { path: '/mcp/gateway', name: 'mcp-gateway', component: { template: '<div />' } },
        { path: '/mcp/external', name: 'mcp-external', component: { template: '<div />' } },
      ],
    })
    await router.push('/org/prompts')
    await router.isReady()

    const orgWrapper = mount(OrganizationView, { global: { plugins: [router] } })
    expect(orgWrapper.find('[data-test="org-subnav"]').exists()).toBe(true)
    expect(orgWrapper.findAll('[data-test="org-subnav"] .el-tabs__item')).toHaveLength(6)

    await router.push('/mcp/gateway')
    const mcpWrapper = mount(McpView, { global: { plugins: [router] } })
    expect(mcpWrapper.find('[data-test="mcp-subnav"]').exists()).toBe(true)
    expect(mcpWrapper.findAll('[data-test="mcp-subnav"] .el-tabs__item')).toHaveLength(4)
  })
})
