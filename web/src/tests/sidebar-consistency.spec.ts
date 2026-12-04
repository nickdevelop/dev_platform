import { describe, it, expect, beforeEach } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createMemoryHistory, createRouter } from 'vue-router'
import ProjectSidebar from '../features/projects/ProjectSidebar.vue'
import TasksSidebar from '../features/tasks/TasksSidebar.vue'
import SettingsNav from '../features/settings/SettingsNav.vue'
import EnginesSidebar from '../features/engines/EnginesSidebar.vue'
import AgentsSidebar from '../features/agents/AgentsSidebar.vue'
import McpSidebar from '../features/mcp/McpSidebar.vue'
import ModelsSidebar from '../features/models/ModelsSidebar.vue'
import OrgSidebar from '../features/organization/OrgSidebar.vue'

describe('Column 2 (Sidebar) Design Consistency across menus', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
  })

  it('ProjectSidebar conforms to Data Terminal 3-zone standard', () => {
    const wrapper = mount(ProjectSidebar, {
      props: {
        activeProjectId: null,
        activeSessionId: null,
      },
    })

    // Zone A: Actions
    expect(wrapper.find('.sidebar-actions').exists()).toBe(true)
    expect(wrapper.find('.action-btn.register').exists()).toBe(false)
    expect(wrapper.find('.action-btn.create').exists()).toBe(true)
    expect(wrapper.find('.action-btn.project-settings-btn').exists()).toBe(true)

    // Zone B: Search with inset icon and filter
    expect(wrapper.find('.sidebar-search-bar').exists()).toBe(true)
    // el-input owns the field and its inset magnifier prefix (§3.4).
    expect(wrapper.find('.sidebar-search-bar .el-input').exists()).toBe(true)
    expect(wrapper.find('.sidebar-search-bar .el-input__prefix').exists()).toBe(true)
    expect(wrapper.find('.sidebar-filter-bar').exists()).toBe(true)
    expect(wrapper.find('[data-test="show-task-sessions"]').exists()).toBe(true)

    // Zone C: Tree container
    expect(wrapper.find('.tree').exists()).toBe(true)
  })

  it('TasksSidebar conforms to Data Terminal 3-zone standard', () => {
    const wrapper = mount(TasksSidebar)

    // Zone A: Action
    expect(wrapper.find('.sidebar-actions').exists()).toBe(true)
    expect(wrapper.find('[data-test="btn-new-task"]').exists()).toBe(true)

    // Zone B: Search with inset icon and dropdown filters
    expect(wrapper.find('.sidebar-search-bar').exists()).toBe(true)
    expect(wrapper.find('.sidebar-search-bar .el-input').exists()).toBe(true)
    expect(wrapper.find('.sidebar-search-bar .el-input__prefix').exists()).toBe(true)
    expect(wrapper.find('.sidebar-filters').exists()).toBe(true)

    // Zone C: Task list
    expect(wrapper.find('.task-list').exists()).toBe(true)
  })

  it('SettingsNav renders the settings navigation as a router-driven el-menu', async () => {
    // Same contract as the org and engines sidebars: a real router (memory
    // history), because the menu navigates by index in router mode and marks the
    // current path — both need it.
    const router = createRouter({
      history: createMemoryHistory(),
      routes: [
        { path: '/settings/appearance', component: { template: '<div />' } },
        { path: '/settings/proxies', component: { template: '<div />' } },
        { path: '/settings/connections', component: { template: '<div />' } },
        { path: '/settings/terminal', component: { template: '<div />' } },
      ],
    })
    await router.push('/settings/terminal')
    await router.isReady()

    const wrapper = mount(SettingsNav, { global: { plugins: [router] } })

    // Double header must stay eliminated: the shell owns the title row.
    expect(wrapper.find('.settings-nav-header').exists()).toBe(false)
    expect(wrapper.find('[data-test="settings-nav"]').exists()).toBe(true)

    const items = wrapper.findAll('.el-menu-item')
    expect(items).toHaveLength(4)
    expect(wrapper.findAll('.link-label').map((label) => label.text())).toEqual([
      '外观',
      '服务代理',
      '服务连接',
      '终端服务器',
    ])
    expect(wrapper.findAll('.link-desc')).toHaveLength(4)

    const active = wrapper.findAll('.el-menu-item.is-active')
    expect(active).toHaveLength(1)
    expect(active[0].text()).toContain('终端服务器')
  })

  it('EnginesSidebar renders the engines navigation as a router-driven el-menu', async () => {
    const router = createRouter({
      history: createMemoryHistory(),
      routes: [
        { path: '/engines/assistant', component: { template: '<div />' } },
        { path: '/engines/coder', component: { template: '<div />' } },
        { path: '/engines/orchestrator', component: { template: '<div />' } },
      ],
    })
    await router.push('/engines/coder')
    await router.isReady()

    const wrapper = mount(EnginesSidebar, { global: { plugins: [router] } })

    expect(wrapper.find('[data-test="engines-nav"]').exists()).toBe(true)
    const items = wrapper.findAll('.el-menu-item')
    expect(items).toHaveLength(3)
    expect(wrapper.findAll('.link-label').map((label) => label.text())).toEqual([
      '助手引擎',
      '会话引擎',
      '协同引擎',
    ])
    expect(wrapper.findAll('.link-desc')).toHaveLength(3)

    const active = wrapper.findAll('.el-menu-item.is-active')
    expect(active).toHaveLength(1)
    expect(active[0].text()).toContain('会话引擎')
  })

  it('McpSidebar renders the 4 MCP sections as a router-driven el-menu', async () => {
    const router = createRouter({
      history: createMemoryHistory(),
      routes: [
        { path: '/mcp/gateway', component: { template: '<div />' } },
        { path: '/mcp/agent-sync', component: { template: '<div />' } },
        { path: '/mcp/builtin', component: { template: '<div />' } },
        { path: '/mcp/external', component: { template: '<div />' } },
      ],
    })
    await router.push('/mcp/external')
    await router.isReady()

    const wrapper = mount(McpSidebar, { global: { plugins: [router] } })
    expect(wrapper.find('[data-test="mcp-nav"]').exists()).toBe(true)
    expect(wrapper.findAll('.el-menu-item')).toHaveLength(4)
    expect(wrapper.findAll('.link-label').map((l) => l.text())).toEqual([
      '统一网关',
      'Agent 同步',
      '内置能力',
      '外部服务',
    ])
    const active = wrapper.findAll('.el-menu-item.is-active')
    expect(active).toHaveLength(1)
    expect(active[0].text()).toContain('外部服务')
  })

  it('AgentsSidebar renders general + agent backends and ModelsSidebar renders create button', async () => {
    const router = createRouter({
      history: createMemoryHistory(),
      routes: [
        { path: '/agents/general', component: { template: '<div />' } },
        { path: '/models', component: { template: '<div />' } },
      ],
    })
    await router.push('/agents/general')
    await router.isReady()

    const agentsWrapper = mount(AgentsSidebar, { global: { plugins: [router] } })
    expect(agentsWrapper.find('[data-test="agents-nav"]').exists()).toBe(true)
    expect(agentsWrapper.find('[data-test="agents-link-general"]').exists()).toBe(true)

    await router.push('/models')
    const modelsWrapper = mount(ModelsSidebar, { global: { plugins: [router] } })
    expect(modelsWrapper.find('[data-test="models-nav"]').exists()).toBe(true)
    expect(modelsWrapper.find('[data-test="btn-create-service"]').exists()).toBe(true)
  })

  it('OrgSidebar renders the org navigation as a router-driven el-menu', async () => {
    // A real router (memory history) rather than a stub: the menu navigates by
    // index in router mode and marks the current path, and both need it.
    const router = createRouter({
      history: createMemoryHistory(),
      routes: [
        { path: '/org/prompts', component: { template: '<div />' } },
        { path: '/org/assistants', component: { template: '<div />' } },
        { path: '/org/employees', component: { template: '<div />' } },
        { path: '/org/teams', component: { template: '<div />' } },
        { path: '/org/channels', component: { template: '<div />' } },
        { path: '/org/memories', component: { template: '<div />' } },
      ],
    })
    await router.push('/org/assistants')
    await router.isReady()

    const wrapper = mount(OrgSidebar, { global: { plugins: [router] } })

    expect(wrapper.find('[data-test="org-sidebar"]').exists()).toBe(true)
    const items = wrapper.findAll('.el-menu-item')
    expect(items).toHaveLength(6)
    expect(wrapper.findAll('.link-label').map((label) => label.text())).toEqual([
      'AI 提示词',
      'AI 助手',
      'AI 员工',
      'AI 团队',
      '消息渠道',
      '记忆库',
    ])
    // Every entry still carries its second line: the menu replaced the list
    // markup, not the information it showed.
    expect(wrapper.findAll('.link-desc')).toHaveLength(6)

    const active = wrapper.findAll('.el-menu-item.is-active')
    expect(active).toHaveLength(1)
    expect(active[0].text()).toContain('AI 助手')
  })
})
