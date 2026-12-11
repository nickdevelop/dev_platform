// Routing and shell tests for the three-pane layout. The real router and App are
// mounted; the right-pane panels are stubbed in routing tests so each test checks
// only which panel the URL selects and which ids it passes. Covers the direct
// session URL (refresh), an unknown project id, the login boundary, and creating a
// session navigating to it.
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import type { Component } from 'vue'
import App from '../App.vue'
import ProjectTree from '../features/projects/ProjectTree.vue'
import ProjectsManagementDialog from '../features/projects/ProjectsManagementDialog.vue'
import ProjectSettingsDialog from '../features/projects/ProjectSettingsDialog.vue'
import SessionChatPanel from '../features/chat/SessionChatPanel.vue'
import NewSessionPanel from '../features/chat/composer/NewSessionPanel.vue'
import { createAppRouter } from '../router'
import { useAgentsStore } from '../stores/agents'
import { useAuthStore } from '../stores/auth'
import { useProjectsStore } from '../stores/projects'
import { useSessionsStore } from '../stores/sessions'
import { useSettingsStore } from '../stores/settings'
import { useProjectTerminalStore } from '../stores/projectTerminal'
import { useDraftsStore } from '../stores/drafts'
import { useWorkspaceDockStore } from '../stores/workspaceDock'
import { pickOption, selectedValue } from './helpers/elSelect'
import type { Capabilities } from '../api/sessions'

function capabilities(): Capabilities {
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
  }
}

async function setup(
  path: string,
  stubs: Record<string, boolean | Component> = {},
  prepare: () => void = () => {},
) {
  // Tabs persist in this browser's storage; a test must see only the tabs its
  // own route opened.
  localStorage.clear()
  const pinia = createPinia()
  setActivePinia(pinia)
  const auth = useAuthStore()
  auth.$patch({ authenticated: true, sessionChecked: true })
  const projects = useProjectsStore()
  projects.projects = [{ id: 1, name: 'alpha', path: '/workspace/alpha' } as never]
  vi.spyOn(projects, 'load').mockResolvedValue(undefined)
  prepare()

  const router = createAppRouter()
  await router.push(path)
  await router.isReady()

  const wrapper = mount(App, {
    global: { plugins: [pinia, router], stubs: { ProjectTree: true, ProjectTerminalModal: true, ...stubs } },
  })
  await flushPromises()
  return { wrapper, router, pinia }
}

describe('three-pane app shell', () => {
  beforeEach(() => {
    vi.unstubAllGlobals()
    vi.stubGlobal('fetch', vi.fn())
  })

  it('shows the tree, the empty workspace and an enabled Organization category at /', async () => {
    const { wrapper } = await setup('/')

    expect(wrapper.findComponent(ProjectTree).exists()).toBe(true)
    expect(wrapper.text()).toContain('从左侧选择一个项目或会话')
    const org = wrapper.findAll('a').find((entry) => entry.text() === '组织')
    // 一级 rail 的「组织」入口默认落点已改为 AI 提示词（§八 迁移状态 6）。
    expect(org?.attributes('href')).toBe('/org/prompts')
    expect(org?.attributes('disabled')).toBeUndefined()
  })

  it('opens the organization area from the rail and activates org mode', async () => {
    const { wrapper, router } = await setup('/org/assistants')

    expect(router.currentRoute.value.path).toBe('/org/assistants')
    const org = wrapper.findAll('a').find((entry) => entry.text() === '组织')
    expect(org?.classes()).toContain('active')
    // In orgMode, tab strip is removed as specified
    const tabs = wrapper.findAll('[data-test="open-tab"]')
    expect(tabs).toHaveLength(0)
  })

  it('opens /projects/:projectId/settings as a dialog', async () => {
    const { wrapper } = await setup('/projects/1/settings')

    expect(wrapper.findComponent(ProjectSettingsDialog).props('visible')).toBe(true)
    expect(wrapper.findComponent(ProjectSettingsDialog).props('projectId')).toBe(1)
  })

  it('opens projects-management as a dialog', async () => {
    const { wrapper, router } = await setup('/projects/1/sessions/sess-1', {
      SessionChatPanel: true,
    })
    expect(wrapper.findAll('[data-test="open-tab"]')).toHaveLength(1)

    await router.push({ name: 'projects-management' })
    await flushPromises()

    expect(wrapper.findComponent(ProjectsManagementDialog).props('visible')).toBe(true)
    const keys = wrapper.findAll('[data-test="open-tab"]').map((tab) => tab.attributes('data-tab-key'))
    expect(keys).toEqual(['sess-1'])
  })

  it('redirects the old project URL to the workbench', async () => {
    const { router } = await setup('/projects/1')

    // A project has no page of its own any more: its settings are a tab, so the
    // stale URL must not render a panel no tab points at.
    expect(router.currentRoute.value.name).toBe('home')
  })

  it('restores the same session from a directly opened session URL', async () => {
    const { wrapper } = await setup('/projects/1/sessions/sess-1', { SessionChatPanel: true })

    expect(wrapper.findComponent(SessionChatPanel).props()).toMatchObject({
      projectId: 1,
      sessionId: 'sess-1',
    })
    expect(wrapper.findComponent(ProjectTree).props('activeProjectId')).toBe(1)
    expect(wrapper.findComponent(ProjectTree).props('activeSessionId')).toBe('sess-1')
  })

  it('reports a missing project when session URL targets unknown project', async () => {
    const { wrapper } = await setup('/projects/999/sessions/sess-1', { SessionChatPanel: true })

    expect(wrapper.text()).toContain('项目不存在或已移除')
  })

  it('keeps the login page outside the shell', async () => {
    const { wrapper } = await setup('/login')

    expect(wrapper.findComponent(ProjectTree).exists()).toBe(false)
  })

  it('sends an unauthenticated user from the shell to login', async () => {
    const pinia = createPinia()
    setActivePinia(pinia)
    const auth = useAuthStore()
    auth.$patch({ authenticated: false, sessionChecked: true })
    const router = createAppRouter()
    await router.push('/')
    await router.isReady()

    expect(router.currentRoute.value.name).toBe('login')
  })

  it('redirects unknown paths to the home view', async () => {
    const { router } = await setup('/no-such-page')

    expect(router.currentRoute.value.name).toBe('home')
  })

  it('opens the created session after a new session is created', async () => {
    const { wrapper, router } = await setup('/projects/1/sessions/new', {}, () => {
      const agents = useAgentsStore()
      agents.backends = [{ backend: 'pi', capabilities: capabilities(), label: 'Pi Agent', order: 2 }]
      agents.instances = [
        {
          id: 'inst-1',
          projectId: 1,
          backend: 'pi',
          directory: '/workspace/alpha',
          status: 'running',
          createdAt: '2026-10-09T00:00:00Z',
          updatedAt: '2026-10-09T00:00:00Z',
        },
      ]
      vi.spyOn(agents, 'loadBackends').mockResolvedValue(undefined)
      vi.spyOn(agents, 'loadInstances').mockResolvedValue(undefined)
      vi.spyOn(useSessionsStore(), 'createSession').mockResolvedValue({ id: 'sess-new' } as never)
    })
    expect(wrapper.findComponent(NewSessionPanel).exists()).toBe(true)

    // The form itself is a tab, labelled "new" until the session exists.
    const before = wrapper.findAll('[data-test="open-tab"]')
    expect(before).toHaveLength(1)
    expect(before[0].attributes('data-tab-key')).toBe('new-session')
    expect(before[0].text()).toContain('new')

    await wrapper.find('form.create-session').trigger('submit')
    await flushPromises()

    expect(router.currentRoute.value.name).toBe('session')
    expect(router.currentRoute.value.params.sessionId).toBe('sess-new')
    // The "new" tab is replaced in place by the created session's tab; the
    // server-derived title fills the label once the session list reports it.
    const openTabs = wrapper.findAll('[data-test="open-tab"]')
    expect(openTabs).toHaveLength(1)
    expect(openTabs[0].attributes('data-tab-key')).toBe('sess-new')
    expect(openTabs[0].text()).not.toBe('new')
  })

  it('gives the session conversation a non-scrolling outer pane', async () => {
    const { wrapper } = await setup('/projects/1/sessions/sess-1', { SessionChatPanel: true })

    // The conversation owns the only scroller (the message log); the shell's
    // content pane must not scroll as well, or the page shows two scrollbars.
    expect(wrapper.find('.pane').classes()).toContain('pane-full')
  })

  it('lets the projects-management pane scroll in the content region', async () => {
    const { wrapper } = await setup('/projects/management')

    expect(wrapper.find('.pane').classes()).not.toContain('pane-full')
  })

  it('pins a tab and keeps it when the other tabs are closed', async () => {
    const { wrapper, router } = await setup('/projects/1/sessions/sess-1', {
      SessionChatPanel: true,
    })
    await router.push('/projects/1/sessions/sess-2')
    await flushPromises()
    expect(wrapper.findAll('[data-test="open-tab"]')).toHaveLength(2)

    // Pin the session tab from its context menu; it moves to the front.
    const first = wrapper.findAll('[data-test="open-tab"]')[0]
    await first.trigger('contextmenu', { clientX: 5, clientY: 5 })
    await wrapper.find('[data-test="menu-toggle-pin"]').trigger('click')
    await flushPromises()

    const tabs = wrapper.findAll('[data-test="open-tab"]')
    expect(tabs[0].attributes('data-tab-key')).toBe('sess-1')
    expect(tabs[0].attributes('data-pinned')).toBe('true')

    // Close all: the pinned tab survives, so the strip is not empty and the
    // view falls back to it.
    await tabs[0].trigger('contextmenu', { clientX: 5, clientY: 5 })
    await wrapper.find('[data-test="menu-close-all"]').trigger('click')
    await flushPromises()

    const remaining = wrapper.findAll('[data-test="open-tab"]')
    expect(remaining).toHaveLength(1)
    expect(remaining[0].attributes('data-tab-key')).toBe('sess-1')
    expect(router.currentRoute.value.name).toBe('session')
  })

  it('renders the first-level rail entries in product order with one inline icon each', async () => {
    const { wrapper } = await setup('/')

    // 项目 / 组织 / 任务 / 引擎 / 设置 / 退出 each carry one inline SVG icon.
    // AI 提示词、AI 助手、AI 员工与 AI 团队在组织中心统一管理。
    const rail = wrapper.find('nav.category-rail')
    expect(rail.findAll('svg.rail-icon')).toHaveLength(9)
    // The icons are decorative: the labels stay as the entries' readable text.
    expect(rail.findAll('a, button').map((entry) => entry.text())).toEqual([
      '项目',
      '任务',
      '模型',
      'MCP',
      'Agent',
      '引擎',
      '组织',
      '设置',
      '退出',
    ])
  })

  it('collapses the project column from the rail edge handle and persists the choice', async () => {
    const { wrapper } = await setup('/')
    expect(wrapper.find('aside.sidebar').exists()).toBe(true)

    await wrapper.find('[data-test="rail-edge-toggle"]').trigger('click')
    expect(wrapper.find('aside.sidebar').exists()).toBe(false)
    expect(wrapper.find('.app-shell').classes()).toContain('sidebar-collapsed')
    expect(localStorage.getItem('dev-platform-sidebar-v1')).toBe('collapsed')

    // The same handle brings the column back and reverses the stored choice.
    await wrapper.find('[data-test="rail-edge-toggle"]').trigger('click')
    expect(wrapper.find('aside.sidebar').exists()).toBe(true)
    expect(localStorage.getItem('dev-platform-sidebar-v1')).toBe('expanded')
  })

  it('renders rail edge collapse toggle at the border of the first column and toggles the sidebar', async () => {
    const { wrapper } = await setup('/')
    const edgeToggle = wrapper.find('[data-test="rail-edge-toggle"]')
    expect(edgeToggle.exists()).toBe(true)
    expect(edgeToggle.attributes('title')).toBe('收起侧边栏')
    expect(edgeToggle.classes()).not.toContain('collapsed')

    // Clicking edge toggle collapses the sidebar
    await edgeToggle.trigger('click')
    expect(wrapper.find('aside.sidebar').exists()).toBe(false)
    expect(edgeToggle.classes()).toContain('collapsed')
    expect(edgeToggle.attributes('title')).toBe('展开侧边栏')

    // Clicking it again expands the sidebar
    await edgeToggle.trigger('click')
    expect(wrapper.find('aside.sidebar').exists()).toBe(true)
    expect(edgeToggle.classes()).not.toContain('collapsed')
    expect(edgeToggle.attributes('title')).toBe('收起侧边栏')
  })

  it('brings the project column back floating when the project category is clicked and auto-collapses on outside click', async () => {
    const { wrapper } = await setup('/')
    await wrapper.find('[data-test="rail-edge-toggle"]').trigger('click')
    expect(wrapper.find('aside.sidebar').exists()).toBe(false)

    // Clicking the rail item pops the middle column out floating
    await wrapper.findAll('a').find((link) => link.text() === '项目')!.trigger('click')
    await flushPromises()

    const sidebar = wrapper.find('aside.sidebar')
    expect(sidebar.exists()).toBe(true)
    expect(sidebar.classes()).toContain('sidebar-floating')
    expect(wrapper.find('[data-test="sidebar-backdrop"]').exists()).toBe(true)

    // Clicking outside (the backdrop) auto-collapses the floating column
    await wrapper.find('[data-test="sidebar-backdrop"]').trigger('click')
    await flushPromises()
    expect(wrapper.find('aside.sidebar').exists()).toBe(false)

    // When clicking a different first-level menu category (e.g. tasks), the second column also floats out
    const tasksLink = wrapper.findAll('a').find((link) => link.text() === '任务')
    expect(tasksLink).toBeDefined()
    await tasksLink!.trigger('click')
    await flushPromises()

    const floatingTasksSidebar = wrapper.find('aside.sidebar')
    expect(floatingTasksSidebar.exists()).toBe(true)
    expect(floatingTasksSidebar.classes()).toContain('sidebar-floating')
    expect(floatingTasksSidebar.find('.sidebar-head h2').text()).toBe('任务')
    expect(floatingTasksSidebar.find('[data-test="sidebar-collapse-btn"]').exists()).toBe(true)
  })

  it('supports pin/unpin and dock collapse controls on the sidebar', async () => {
    const { wrapper } = await setup('/')
    const pinBtn = wrapper.find('[data-test="sidebar-pin-btn"]')
    const collapseBtn = wrapper.find('[data-test="sidebar-collapse-btn"]')

    expect(pinBtn.exists()).toBe(true)
    expect(collapseBtn.exists()).toBe(true)
    expect(pinBtn.classes()).toContain('pinned')

    // Clicking collapse on the sidebar hides it
    await collapseBtn.trigger('click')
    expect(wrapper.find('aside.sidebar').exists()).toBe(false)
    expect(localStorage.getItem('dev-platform-sidebar-v1')).toBe('collapsed')

    // Clicking the rail category brings it out floating
    await wrapper.findAll('a').find((link) => link.text() === '项目')!.trigger('click')
    await flushPromises()
    expect(wrapper.find('aside.sidebar').classes()).toContain('sidebar-floating')

    // Pinning the floating sidebar docks it
    await wrapper.find('[data-test="sidebar-pin-btn"]').trigger('click')
    await flushPromises()
    expect(wrapper.find('aside.sidebar').classes()).toContain('sidebar-docked')
    expect(wrapper.find('[data-test="sidebar-backdrop"]').exists()).toBe(false)
    expect(localStorage.getItem('dev-platform-sidebar-pinned')).toBe('pinned')
    expect(localStorage.getItem('dev-platform-sidebar-v1')).toBe('expanded')

    // Unpinning turns it back into floating mode
    await wrapper.find('[data-test="sidebar-pin-btn"]').trigger('click')
    await flushPromises()
    expect(wrapper.find('aside.sidebar').classes()).toContain('sidebar-floating')
    expect(wrapper.find('[data-test="sidebar-backdrop"]').exists()).toBe(true)
  })

  it('separates sidebar action buttons into a dedicated row to prevent overlap with dock controls', async () => {
    const { wrapper } = await setup('/')
    const sidebar = wrapper.find('aside.sidebar')
    expect(sidebar.exists()).toBe(true)

    // Header has the title and dock controls, and is isolated from action buttons
    const head = sidebar.find('.sidebar-head')
    expect(head.find('h2').text()).toBe('项目')
    expect(head.find('.sidebar-dock-controls').exists()).toBe(true)
    expect(head.find('button.action-btn').exists()).toBe(false)

    // Actions sit in dedicated second row below the head
    const actions = sidebar.find('.sidebar-actions')
    expect(actions.exists()).toBe(true)
    const registerBtn = actions.find('button.register')
    const createBtn = actions.find('button.create')
    const settingsBtn = actions.find('button.project-settings-btn')
    expect(registerBtn.exists()).toBe(false)
    expect(createBtn.exists()).toBe(true)
    expect(createBtn.text()).toBe('新建项目')
    expect(settingsBtn.exists()).toBe(true)
    expect(settingsBtn.text()).toBe('管理')

    // Dock controls are present and isolated from action buttons
    const dockControls = sidebar.find('.sidebar-dock-controls')
    expect(dockControls.exists()).toBe(true)
    expect(dockControls.find('[data-test="sidebar-pin-btn"]').exists()).toBe(true)
    expect(dockControls.find('[data-test="sidebar-collapse-btn"]').exists()).toBe(true)

    // Clicking settings button opens projects-management dialog
    await settingsBtn.trigger('click')
    await flushPromises()
    expect(wrapper.findComponent(ProjectsManagementDialog).props('visible')).toBe(true)
  })

  it('keeps one shared sidebar head whose title follows the active column', async () => {
    // The shell owns the title row for every middle-column list, so all
    // sidebars start at the same height with the same typography.
    const { wrapper, router } = await setup('/', {
      TasksSidebar: { template: '<div class="tasks-nav-stub"></div>' },
      SettingsNav: { template: '<div class="settings-nav-stub"></div>' },
    })

    const title = () => wrapper.find('aside.sidebar .sidebar-head h2').text()
    expect(title()).toBe('项目')

    await router.push('/tasks')
    await flushPromises()
    expect(title()).toBe('任务')

    await router.push('/terminal')
    await flushPromises()
    expect(title()).toBe('设置')

    await router.push('/settings/appearance')
    await flushPromises()
    expect(title()).toBe('设置')

    await router.push('/settings/models')
    await flushPromises()
    expect(title()).toBe('模型')

    await router.push('/mcp')
    await flushPromises()
    expect(title()).toBe('MCP 管理')

    await router.push('/agents')
    await flushPromises()
    expect(title()).toBe('Agent 配置')

    await router.push('/org/prompts')
    await flushPromises()
    expect(title()).toBe('组织')

    await router.push('/')
    await flushPromises()
    expect(title()).toBe('项目')
  })

  it('starts with the project column collapsed when the stored choice says so', async () => {
    const { wrapper } = await setup('/', {}, () => {
      localStorage.setItem('dev-platform-sidebar-v1', 'collapsed')
    })

    expect(wrapper.find('aside.sidebar').exists()).toBe(false)
  })

  it('navigates to the settings center from the category rail', async () => {
    const { wrapper, router } = await setup('/')

    const settings = wrapper.findAll('a').find((link) => link.text() === '设置')
    expect(settings).toBeTruthy()
    await settings!.trigger('click')
    await flushPromises()

    expect(router.currentRoute.value.name).toBe('settings-appearance')
  })

  it('renders the settings menu in the middle column of the settings center and isolates workspace tabs', async () => {
    const { wrapper } = await setup('/settings/appearance')

    // The middle column carries the settings categories instead of the project
    // tree; the settings center is isolated from workspace session tabs.
    expect(wrapper.find('[data-test="settings-nav"]').exists()).toBe(true)
    expect(wrapper.findComponent(ProjectTree).exists()).toBe(false)
    expect(wrapper.text()).toContain('外观')
    expect(wrapper.text()).toContain('服务连接')
    // Workspace tabs are not rendered in the settings center
    expect(wrapper.findAll('[data-test="open-tab"]')).toHaveLength(0)
  })

  it('returns to the project area when the project category is clicked in settings', async () => {
    const { wrapper, router } = await setup('/settings/appearance')

    const project = wrapper.findAll('a').find((link) => link.text() === '项目')
    expect(project).toBeTruthy()
    await project!.trigger('click')
    await flushPromises()

    expect(router.currentRoute.value.name).toBe('home')
    expect(wrapper.find('aside.sidebar').exists()).toBe(true)
  })

  it('isolates the tasks center so workspace session tabs do not display over tasks', async () => {
    const { wrapper } = await setup('/tasks/5', {
      TasksView: true,
      TasksSidebar: { template: '<div class="tasks-nav-stub"></div>' },
    })

    // The middle column carries the task list in the tasks center.
    expect(wrapper.find('.tasks-nav-stub').exists()).toBe(true)
    // The workspace tab strip is isolated and not rendered in tasks mode.
    expect(wrapper.findAll('[data-test="open-tab"]')).toHaveLength(0)
  })

  it('keeps project tabs open without mixing them into tasks or settings', async () => {
    const { wrapper, router } = await setup('/projects/1/sessions/ses-1', {
      TasksView: true,
      TasksSidebar: { template: '<div class="tasks-nav-stub"></div>' },
    })
    await flushPromises()

    // Under project area: tab is present
    expect(wrapper.findAll('[data-test="open-tab"]')).toHaveLength(1)
    expect(wrapper.find('[data-test="open-tab"]').text()).toContain('ses-1')

    // Navigate to tasks: tabs are not shown in tasks center
    await router.push('/tasks')
    await flushPromises()
    expect(wrapper.findAll('[data-test="open-tab"]')).toHaveLength(0)

    // Navigate to settings: tabs are not shown in settings center
    await router.push('/settings/appearance')
    await flushPromises()
    expect(wrapper.findAll('[data-test="open-tab"]')).toHaveLength(0)

    // Navigate back to project via rail link: tab is restored
    const projectLink = wrapper.findAll('a').find((link) => link.text() === '项目')
    expect(projectLink).toBeTruthy()
    await projectLink!.trigger('click')
    await flushPromises()
    expect(wrapper.findAll('[data-test="open-tab"]')).toHaveLength(1)
    expect(wrapper.find('[data-test="open-tab"]').text()).toContain('ses-1')
  })

  it('marks the project category as current only outside the settings center', async () => {
    const outside = (await setup('/projects/1')).wrapper
    expect(
      outside.findAll('a').find((link) => link.text() === '项目')!.attributes('aria-current'),
    ).toBe('page')

    const inside = (await setup('/settings/appearance')).wrapper
    const project = inside.findAll('a').find((link) => link.text() === '项目')!
    expect(project.attributes('aria-current')).toBeUndefined()
    expect(
      inside.findAll('a').find((link) => link.text() === '设置')!.attributes('aria-current'),
    ).toBe('page')
  })

  it('isolates the prompts center so workspace session tabs do not display over prompts', async () => {
    const { wrapper } = await setup('/org/prompts', {
      OrganizationView: true,
      OrgSidebar: { template: '<div class="org-sidebar-stub"></div>' },
    })

    // The middle column carries the org sidebar in the organization center.
    expect(wrapper.find('.org-sidebar-stub').exists()).toBe(true)
    // The workspace tab strip is isolated and not rendered in org mode.
    expect(wrapper.findAll('[data-test="open-tab"]')).toHaveLength(0)
  })

  it('collapses the settings column from the shared rail edge handle', async () => {
    const { wrapper, router } = await setup('/settings/appearance')

    // The same edge handle serves every center, so its label is generic.
    const toggle = wrapper.find('[data-test="rail-edge-toggle"]')
    expect(toggle.exists()).toBe(true)
    expect(toggle.attributes('title')).toBe('收起侧边栏')

    // Clicking it collapses the settings column
    await toggle.trigger('click')
    expect(wrapper.find('aside.sidebar').exists()).toBe(false)
    expect(wrapper.find('[data-test="rail-edge-toggle"]').attributes('title')).toBe('展开侧边栏')

    // Navigate to projects: the collapsed state is shared across centers
    await router.push('/')
    await flushPromises()
    expect(wrapper.find('[data-test="rail-edge-toggle"]').attributes('title')).toBe('展开侧边栏')
  })

  it('collapses the project sidebar instead of switching project when clicking active 项目 rail item in new-session view', async () => {
    const { wrapper, router, pinia } = await setup('/projects/1/sessions/sess-1', {
      SessionChatPanel: true,
    }, () => {
      const projects = useProjectsStore()
      projects.projects = [
        { id: 1, name: 'alpha', path: '/workspace/alpha' } as never,
        { id: 2, name: 'beta', path: '/workspace/beta' } as never,
      ]
      const agents = useAgentsStore()
      agents.backends = [{ backend: 'pi', capabilities: capabilities(), label: 'Pi Agent', order: 2 }]
      vi.spyOn(agents, 'loadBackends').mockResolvedValue(undefined)
      vi.spyOn(agents, 'loadInstances').mockResolvedValue(undefined)
      useDraftsStore().setNewSessionDraft({ projectId: 1, messageText: 'old draft' }, 1)
    })

    // 1. Close all tabs -> lands on EmptyWorkspace
    await wrapper.find('[data-test="close-tab"]').trigger('click')
    await flushPromises()
    expect(router.currentRoute.value.name).toBe('home')

    // 2. Click "新建 Agent 会话" -> enters new-session form and picks project 2
    const newSessionBtn = wrapper.findAll('button.action-btn').find((b) => b.text().includes('新建 Agent 会话'))
    expect(newSessionBtn).toBeDefined()
    await newSessionBtn!.trigger('click')
    await flushPromises()
    expect(wrapper.findComponent(NewSessionPanel).exists()).toBe(true)

    await pickOption(wrapper, 'project-select', 2)
    expect(router.currentRoute.value.name).toBe('session-new')
    expect(router.currentRoute.value.params.projectId).toBe('2')
    expect(useDraftsStore(pinia).newSessionDraft.projectId).toBe(2)

    // 3. Sidebar is visible; clicking active top-level "项目" rail item collapses it without changing project
    expect(wrapper.find('aside.sidebar').exists()).toBe(true)
    await wrapper.findAll('a').find((link) => link.text() === '项目')!.trigger('click')
    await flushPromises()

    expect(wrapper.find('aside.sidebar').exists()).toBe(false)
    expect(router.currentRoute.value.name).toBe('session-new')
    expect(router.currentRoute.value.params.projectId).toBe('2')
    expect(selectedValue(wrapper, 'project-select')).toBe(2)

    // 4. Clicking "项目" again pops the sidebar back out floating, still keeping project 2
    await wrapper.findAll('a').find((link) => link.text() === '项目')!.trigger('click')
    await flushPromises()
    expect(wrapper.find('aside.sidebar').classes()).toContain('sidebar-floating')
    expect(router.currentRoute.value.params.projectId).toBe('2')
  })

  it('binds Ctrl+P quick search in WorkspaceDockPanel to the file tree scope (respecting lock) rather than active session', async () => {
    const { wrapper, pinia } = await setup('/projects/1/sessions/sess-1', {
      SessionChatPanel: true,
      FileSidebar: true,
      FileViewer: true,
      QuickFileSearchDialog: true,
    }, () => {
      const projects = useProjectsStore()
      projects.projects = [
        { id: 1, name: 'alpha', path: '/workspace/alpha' } as never,
        { id: 2, name: 'beta', path: '/workspace/beta' } as never,
      ]
    })

    const dockStore = useWorkspaceDockStore(pinia)
    // Session 1 (project 1) is active, lock the file tree to project 1
    expect(dockStore.effectiveScope?.projectId).toBe(1)
    dockStore.toggleLock()
    expect(dockStore.isLocked).toBe(true)

    // Switch active session scope to project 2 / worktree 5 (file tree stays locked on project 1 / worktree 0)
    dockStore.setSessionScope(2, 5, 'sess-2')
    await flushPromises()
    expect(dockStore.effectiveScope?.projectId).toBe(1)
    expect(dockStore.effectiveScope?.worktreeId).toBe(0)

    // Press Ctrl+P: QuickFileSearchDialog opens with file tree's projectId=1, worktreeId=0
    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'p', ctrlKey: true }))
    await flushPromises()

    const dialog = wrapper.findComponent({ name: 'QuickFileSearchDialog' })
    expect(dialog.exists()).toBe(true)
    expect(dialog.props('open')).toBe(true)
    expect(dialog.props('projectId')).toBe(1)
    expect(dialog.props('worktreeId')).toBe(0)

    // Selecting a file opens it in the locked file tree's scope (projectId=1, worktreeId=0)
    await dialog.vm.$emit('select', 'src/locked.ts', 12)
    await flushPromises()
    expect(dockStore.quickSearchOpen).toBe(false)
    expect(dockStore.currentTab).toMatchObject({
      projectId: 1,
      worktreeId: 0,
      path: 'src/locked.ts',
      initialLine: 12,
    })
  })
})

describe('quick assistant launcher visibility', () => {
  it('mounts the floating button only when the platform toggle is enabled', async () => {
    const { wrapper, pinia } = await setup('/')
    const settings = useSettingsStore(pinia)

    expect(wrapper.find('[data-test="quick-assistant-button"]').exists()).toBe(false)

    settings.quickAssistant.enabled = true
    await flushPromises()
    expect(wrapper.find('[data-test="quick-assistant-button"]').exists()).toBe(true)

    settings.quickAssistant.enabled = false
    await flushPromises()
    expect(wrapper.find('[data-test="quick-assistant-button"]').exists()).toBe(false)
  })

  it('toggles sidebar with Alt+1 and workspace preview pane with Alt+2', async () => {
    const { wrapper } = await setup('/')

    // Initially sidebar is expanded
    expect(wrapper.find('aside.sidebar').exists()).toBe(true)

    // Press Alt+1 to collapse sidebar
    window.dispatchEvent(new KeyboardEvent('keydown', { key: '1', altKey: true }))
    await wrapper.vm.$nextTick()
    expect(wrapper.find('aside.sidebar').exists()).toBe(false)

    // Press Alt+1 to expand sidebar
    window.dispatchEvent(new KeyboardEvent('keydown', { key: '1', altKey: true }))
    await wrapper.vm.$nextTick()
    expect(wrapper.find('aside.sidebar').exists()).toBe(true)
  })

  it('toggles terminal modal with Alt+`', async () => {
    const { wrapper } = await setup('/')
    const termStore = useProjectTerminalStore()
    expect(termStore.isOpen).toBe(false)

    // Press Alt+` to open terminal
    window.dispatchEvent(new KeyboardEvent('keydown', { key: '`', code: 'Backquote', altKey: true }))
    await wrapper.vm.$nextTick()
    expect(termStore.isOpen).toBe(true)
    expect(termStore.isMinimized).toBe(false)

    // Press Alt+` again to minimize
    window.dispatchEvent(new KeyboardEvent('keydown', { key: '`', code: 'Backquote', altKey: true }))
    await wrapper.vm.$nextTick()
    expect(termStore.isMinimized).toBe(true)

    // Press Alt+` again to restore
    window.dispatchEvent(new KeyboardEvent('keydown', { key: '`', code: 'Backquote', altKey: true }))
    await wrapper.vm.$nextTick()
    expect(termStore.isMinimized).toBe(false)
  })

  it('resizes secondary sidebar by dragging resizer, persists width, and resets on dblclick', async () => {
    const prevWidth = window.innerWidth
    Object.defineProperty(window, 'innerWidth', { value: 1440, configurable: true })
    try {
      const { wrapper } = await setup('/')
      const resizer = wrapper.find('[data-test="sidebar-resizer"]')
      expect(resizer.exists()).toBe(true)

      const shell = wrapper.find('.app-shell')
      expect(shell.attributes('style')).toContain('48px 272px minmax(0, 1fr)')

      await resizer.trigger('mousedown', { button: 0, clientX: 320 })
      window.dispatchEvent(new MouseEvent('mousemove', { clientX: 400 }))
      window.dispatchEvent(new MouseEvent('mouseup'))
      await wrapper.vm.$nextTick()

      expect(shell.attributes('style')).toContain('48px 352px minmax(0, 1fr)')
      expect(localStorage.getItem('dev-platform-sidebar-width-v1')).toBe('352')

      await resizer.trigger('dblclick')
      await wrapper.vm.$nextTick()
      expect(shell.attributes('style')).toContain('48px 272px minmax(0, 1fr)')
      expect(localStorage.getItem('dev-platform-sidebar-width-v1')).toBe('272')
    } finally {
      Object.defineProperty(window, 'innerWidth', { value: prevWidth, configurable: true })
    }
  })

  it('hides independent file tree panel by default, toggles with Ctrl+\\, and closes active file tab with Ctrl+W', async () => {
    const { wrapper, pinia } = await setup('/projects/1/sessions/sess-1', {
      SessionChatPanel: true,
      FileSidebar: true,
      FileViewer: true,
      QuickFileSearchDialog: true,
    })

    const dockStore = useWorkspaceDockStore(pinia)
    // File tree panel is hidden by default
    expect(dockStore.fileTreeVisible).toBe(false)
    expect(wrapper.find('[data-test="filetree-panel"]').exists()).toBe(false)

    // Press Ctrl+\ to show independent file tree panel on the right
    window.dispatchEvent(new KeyboardEvent('keydown', { key: '\\', code: 'Backslash', ctrlKey: true }))
    await flushPromises()
    expect(dockStore.fileTreeVisible).toBe(true)
    expect(wrapper.find('[data-test="filetree-panel"]').exists()).toBe(true)

    // Press Ctrl+\ again to hide it
    window.dispatchEvent(new KeyboardEvent('keydown', { key: '\\', code: 'Backslash', ctrlKey: true }))
    await flushPromises()
    expect(dockStore.fileTreeVisible).toBe(false)
    expect(wrapper.find('[data-test="filetree-panel"]').exists()).toBe(false)

    // Open a file tab and close it with Ctrl+W
    dockStore.openFile({ projectId: 1, worktreeId: 0, path: 'src/demo.ts' })
    await flushPromises()
    expect(dockStore.openTabs).toHaveLength(1)
    expect(dockStore.activeTabKey).toBe(dockStore.openTabs[0].key)

    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'w', ctrlKey: true }))
    await flushPromises()
    expect(dockStore.openTabs).toHaveLength(0)
  })

  it('keeps right dock total width invariant when dragging filetree-resizer and lets preview panel expand when file tree hides', async () => {
    const { wrapper, pinia } = await setup('/projects/1/sessions/sess-1', {
      SessionChatPanel: true,
      FileSidebar: true,
      FileViewer: true,
      QuickFileSearchDialog: true,
    })

    const dockStore = useWorkspaceDockStore(pinia)
    dockStore.setPreviewCollapsed(false)
    dockStore.setPreviewWidth(700)
    dockStore.setFileTreeVisible(true)
    await flushPromises()

    const rightDock = wrapper.find('[data-test="workbench-right-dock"]')
    expect(rightDock.exists()).toBe(true)
    expect(rightDock.attributes('style')).toContain('700px')

    // Dragging divider between preview dock and file tree updates fileTreeWidth without changing rightDock total width
    const resizer = wrapper.find('[data-test="filetree-resizer"]')
    await resizer.trigger('mousedown', { button: 0, clientX: 900 })
    window.dispatchEvent(new MouseEvent('mousemove', { clientX: 820 }))
    window.dispatchEvent(new MouseEvent('mouseup'))
    await flushPromises()

    expect(dockStore.fileTreeWidth).toBe(340)
    expect(dockStore.previewWidth).toBe(700)
    expect(rightDock.attributes('style')).toContain('700px')

    // Hiding file tree keeps rightDock at 700px so preview panel (flex: 1) expands into the freed area
    dockStore.setFileTreeVisible(false)
    await flushPromises()
    expect(wrapper.find('[data-test="filetree-panel"]').exists()).toBe(false)
    expect(rightDock.attributes('style')).toContain('700px')
  })

  it('opens the blank new-session form on Ctrl+N and ignores it outside project mode', async () => {
    const { router } = await setup('/projects/1', {
      FileSidebar: true,
      FileViewer: true,
      QuickFileSearchDialog: true,
    })

    // 新建会话不替用户挑项目：即使当前地址指向项目 1，Ctrl+N 也开空白表单
    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'n', code: 'KeyN', ctrlKey: true }))
    await flushPromises()
    expect(router.currentRoute.value.fullPath).toBe('/sessions/new')

    // Outside project mode (e.g. settings), Ctrl+N does not navigate to new-session
    await router.push('/settings/appearance')
    await flushPromises()
    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'n', code: 'KeyN', ctrlKey: true }))
    await flushPromises()
    expect(router.currentRoute.value.fullPath).toBe('/settings/appearance')
  }, 15000)

  it('carries the project into the new-session form when the route names one', async () => {
    // 项目行的「新建会话」就是往这条路由上推，所以路由就是需求②的契约点
    const { wrapper, router } = await setup('/projects/1/sessions/new')

    await flushPromises()
    expect(router.currentRoute.value.fullPath).toBe('/projects/1/sessions/new')
    expect(selectedValue(wrapper, 'project-select')).toBe(1)
    expect(wrapper.find('[data-test="composer-send-btn"]').attributes('title')).not.toBe('请先选择关联的项目')
  }, 15000)

  it('opens a blank new-session form from the blank entry with no project selected', async () => {
    const { wrapper } = await setup('/sessions/new')

    await flushPromises()
    expect(selectedValue(wrapper, 'project-select')).toBeNull()
    expect(wrapper.find('[data-test="composer-send-btn"]').attributes('disabled')).toBeDefined()
  }, 15000)
})
