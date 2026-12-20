// Routing and shell tests for the v4 3-column workbench layout:
//   - UnifiedLeftNav (248px, collapsible, primary entries + recent + accordion projects + footer)
//   - CenterStage (RouterView)
//   - WorkspaceDockPanel (only on session / new-session routes, no 5th column, no SessionTabs, no CategoryRail)
//   - SettingsModal (opens on /settings/*, /models/*, /agents/*, /engines/* without replacing the workbench)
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
import UnifiedLeftNav from '../features/workspace/UnifiedLeftNav.vue'
import WorkspaceDockPanel from '../features/workspace/WorkspaceDockPanel.vue'
import SettingsModal from '../features/settings/SettingsModal.vue'
import { createAppRouter } from '../router'
import { installCSRF } from '../api/client'
import { useAgentsStore } from '../stores/agents'
import { useAuthStore } from '../stores/auth'
import { useProjectsStore } from '../stores/projects'
import { useSessionsStore } from '../stores/sessions'
import { useOpenTabsStore } from '../stores/openTabs'
import { useWorkspaceDockStore } from '../stores/workspaceDock'
import ContextLabelPicker from '../features/chat/composer/ContextLabelPicker.vue'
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
  localStorage.clear()
  window.history.replaceState({}, '', '/')
  const pinia = createPinia()
  setActivePinia(pinia)
  installCSRF({ get: () => 'test-csrf', refresh: async () => 'test-csrf' })
  const auth = useAuthStore()
  auth.$patch({ authenticated: true, sessionChecked: true, csrfToken: 'test-csrf' })
  const projects = useProjectsStore()
  projects.projects = [{ id: 1, name: 'alpha', path: '/workspace/alpha' } as never]
  vi.spyOn(projects, 'load').mockResolvedValue(undefined)
  prepare()

  const router = createAppRouter()
  await router.push(path)
  await router.isReady()

  const wrapper = mount(App, {
    global: {
      plugins: [pinia, router],
      stubs: { ProjectTree: true, ...stubs },
    },
  })
  await flushPromises()
  return { wrapper, router, pinia }
}

describe('v4 three-column app shell', () => {
  beforeEach(() => {
    vi.unstubAllGlobals()
    vi.stubGlobal(
      'fetch',
      vi.fn(async (input: RequestInfo | URL) => {
        const url = String(input)
        if (url.includes('/api/auth/session')) {
          return new Response(
            JSON.stringify({ authenticated: true, csrfToken: 'test-csrf' }),
            { status: 200 },
          )
        }
        return new Response(
          JSON.stringify({
            assistants: [],
            groups: [],
            tasks: [],
            sessions: [],
            servers: [],
            services: [],
            agents: [],
            bases: [],
            nodes: [],
            prompts: [],
            roles: [],
            memories: [],
            channels: [],
            descriptors: [],
            providers: [],
            total: 0,
          }),
          { status: 200 },
        )
      }),
    )
  })

  it('renders 3-column shell with UnifiedLeftNav, EmptyWorkspace at /, and no CategoryRail or SessionTabs', async () => {
    const { wrapper } = await setup('/')

    expect(wrapper.findComponent(UnifiedLeftNav).exists()).toBe(true)
    expect(wrapper.findComponent(ProjectTree).exists()).toBe(true)
    expect(wrapper.find('nav.category-rail').exists()).toBe(false)
    expect(wrapper.find('[data-test="open-tab"]').exists()).toBe(false)
    expect(wrapper.find('[data-test="filetree-panel"]').exists()).toBe(false)
    expect(wrapper.text()).toContain('从左侧选择一个项目或会话')
    expect(wrapper.findComponent(WorkspaceDockPanel).exists()).toBe(false)
  })

  it('navigates between primary views and hides WorkspaceDockPanel outside session routes', async () => {
    const { wrapper, router } = await setup('/org/assistants')

    expect(router.currentRoute.value.path).toBe('/org/assistants')
    expect(wrapper.find('[data-test="nav-org"]').classes()).toContain('active')
    expect(wrapper.findComponent(WorkspaceDockPanel).exists()).toBe(false)

    await wrapper.find('[data-test="nav-tasks"]').trigger('click')
    await flushPromises()
    expect(router.currentRoute.value.path).toBe('/tasks')
    expect(wrapper.findComponent(WorkspaceDockPanel).exists()).toBe(false)

    await wrapper.find('[data-test="nav-knowledge"]').trigger('click')
    await flushPromises()
    expect(router.currentRoute.value.path).toMatch(/^\/knowledge/)
    expect(wrapper.findComponent(WorkspaceDockPanel).exists()).toBe(false)

    await wrapper.find('[data-test="nav-mcp"]').trigger('click')
    await flushPromises()
    expect(router.currentRoute.value.path).toBe('/mcp/gateway')
    expect(wrapper.findComponent(WorkspaceDockPanel).exists()).toBe(false)
  })

  it('opens /projects/:projectId/settings and /projects/management as dialogs', async () => {
    const { wrapper, router } = await setup('/projects/1/settings')

    expect(wrapper.findComponent(ProjectSettingsDialog).props('visible')).toBe(true)
    expect(wrapper.findComponent(ProjectSettingsDialog).props('projectId')).toBe(1)

    await router.push({ name: 'projects-management' })
    await flushPromises()
    expect(wrapper.findComponent(ProjectsManagementDialog).props('visible')).toBe(true)
  })

  it('redirects the old project URL to the workbench home', async () => {
    const { router } = await setup('/projects/1')
    expect(router.currentRoute.value.name).toBe('home')
  })

  it('restores the same session from a directly opened session URL and shows WorkspaceDockPanel', async () => {
    const { wrapper, pinia } = await setup('/projects/1/sessions/sess-1', {
      SessionChatPanel: true,
      FileSidebar: true,
      FileViewer: true,
    })

    expect(wrapper.findComponent(SessionChatPanel).props()).toMatchObject({
      projectId: 1,
      sessionId: 'sess-1',
    })
    expect(wrapper.findComponent(ProjectTree).props('activeProjectId')).toBe(1)
    expect(wrapper.findComponent(ProjectTree).props('activeSessionId')).toBe('sess-1')
    expect(wrapper.findComponent(WorkspaceDockPanel).exists()).toBe(true)
    expect(useOpenTabsStore(pinia).tabs.some((t) => t.kind === 'session' && t.sessionId === 'sess-1')).toBe(true)
  })

  it('reports a missing project when session URL targets unknown project', async () => {
    const { wrapper } = await setup('/projects/999/sessions/sess-1', { SessionChatPanel: true })
    expect(wrapper.text()).toContain('项目不存在或已移除')
  })

  it('keeps the login page outside the shell', async () => {
    const { wrapper } = await setup('/login')
    expect(wrapper.findComponent(UnifiedLeftNav).exists()).toBe(false)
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

  it('opens the created session after a new session is created without rendering SessionTabs', async () => {
    const { wrapper, router, pinia } = await setup('/projects/1/sessions/new', {}, () => {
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
    expect(wrapper.find('[data-test="open-tab"]').exists()).toBe(false)

    await wrapper.find('form.create-session').trigger('submit')
    await flushPromises()

    expect(router.currentRoute.value.name).toBe('session')
    expect(router.currentRoute.value.params.sessionId).toBe('sess-new')
    expect(useOpenTabsStore(pinia).tabs.some((t) => t.kind === 'session' && t.sessionId === 'sess-new')).toBe(true)
  })

  it('gives the session conversation a non-scrolling center stage', async () => {
    const { wrapper } = await setup('/projects/1/sessions/sess-1', { SessionChatPanel: true })
    expect(wrapper.find('.center-stage').classes()).toContain('pane-full')
  })

  it('collapses and restores UnifiedLeftNav with a floating top-left button and persists the choice', async () => {
    const { wrapper } = await setup('/')
    expect(wrapper.findComponent(UnifiedLeftNav).exists()).toBe(true)

    await wrapper.find('[data-test="collapse-left-nav-btn"]').trigger('click')
    expect(wrapper.findComponent(UnifiedLeftNav).exists()).toBe(false)
    expect(wrapper.find('[data-test="left-collapsed-rail"]').exists()).toBe(false)
    expect(wrapper.find('[data-test="restore-left-nav-btn"]').classes()).toContain('left-restore-fab')
    expect(localStorage.getItem('dev-platform-sidebar-v1')).toBe('collapsed')

    await wrapper.find('[data-test="restore-left-nav-btn"]').trigger('click')
    expect(wrapper.findComponent(UnifiedLeftNav).exists()).toBe(true)
    expect(wrapper.find('[data-test="restore-left-nav-btn"]').exists()).toBe(false)
    expect(localStorage.getItem('dev-platform-sidebar-v1')).toBe('expanded')
  })

  it('opens SettingsModal from footer settings button and maps /settings/*, /models/*, /agents/*, /engines/* routes into modal tabs', async () => {
    const { wrapper, router } = await setup('/', {
      SettingsModal: true,
    })

    const modal = () => wrapper.findComponent(SettingsModal)
    expect(modal().props('visible')).toBe(false)

    // Footer button opens SettingsModal without changing route
    await wrapper.find('[data-test="footer-settings-btn"]').trigger('click')
    await flushPromises()
    expect(modal().props('visible')).toBe(true)
    expect(modal().props('activeTab')).toBe('appearance')
    expect(router.currentRoute.value.path).toBe('/')

    // Close modal
    modal().vm.$emit('update:visible', false)
    await flushPromises()
    expect(modal().props('visible')).toBe(false)

    // Navigating to /models/2 opens modal on models tab with subKey "2"
    await router.push('/models/2')
    await flushPromises()
    expect(modal().props('visible')).toBe(true)
    expect(modal().props('activeTab')).toBe('models')
    expect(modal().props('activeSubKey')).toBe('2')

    // Navigating to /agents/pi opens modal on agents tab with subKey "pi"
    await router.push('/agents/pi')
    await flushPromises()
    expect(modal().props('activeTab')).toBe('agents')
    expect(modal().props('activeSubKey')).toBe('pi')

    // Navigating to /engines/coder opens modal on engines tab with subKey "coder"
    await router.push('/engines/coder')
    await flushPromises()
    expect(modal().props('activeTab')).toBe('engines')
    expect(modal().props('activeSubKey')).toBe('coder')

    // Closing modal restores previous workbench route
    modal().vm.$emit('update:visible', false)
    await flushPromises()
    expect(router.currentRoute.value.path).toBe('/')
  })

  it('toggles left nav with Alt+1, workspace dock with Alt+2, and closes active file tab with Ctrl+W', async () => {
    const { wrapper, pinia } = await setup('/projects/1/sessions/sess-1', {
      SessionChatPanel: true,
      FileSidebar: true,
      FileViewer: true,
      QuickFileSearchDialog: true,
    })

    // Alt+1 collapses and expands UnifiedLeftNav
    expect(wrapper.findComponent(UnifiedLeftNav).exists()).toBe(true)
    window.dispatchEvent(new KeyboardEvent('keydown', { key: '1', altKey: true }))
    await flushPromises()
    expect(wrapper.findComponent(UnifiedLeftNav).exists()).toBe(false)
    window.dispatchEvent(new KeyboardEvent('keydown', { key: '1', altKey: true }))
    await flushPromises()
    expect(wrapper.findComponent(UnifiedLeftNav).exists()).toBe(true)

    // Alt+2 collapses and expands WorkspaceDockPanel
    const dockStore = useWorkspaceDockStore(pinia)
    expect(dockStore.previewCollapsed).toBe(false)
    window.dispatchEvent(new KeyboardEvent('keydown', { key: '2', altKey: true }))
    await flushPromises()
    expect(dockStore.previewCollapsed).toBe(true)
    window.dispatchEvent(new KeyboardEvent('keydown', { key: '2', altKey: true }))
    await flushPromises()
    expect(dockStore.previewCollapsed).toBe(false)

    // Ctrl+P opens QuickFileSearchDialog
    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'p', ctrlKey: true }))
    await flushPromises()
    expect(dockStore.quickSearchOpen).toBe(true)

    // Open file tab & close via Ctrl+W
    dockStore.openFile({ projectId: 1, worktreeId: 0, path: 'src/demo.ts' })
    await flushPromises()
    expect(dockStore.openTabs).toHaveLength(1)
    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'w', ctrlKey: true }))
    await flushPromises()
    expect(dockStore.openTabs).toHaveLength(0)
  })

  it('resizes UnifiedLeftNav by dragging resizer, persists width, and resets on dblclick', async () => {
    const prevWidth = window.innerWidth
    Object.defineProperty(window, 'innerWidth', { value: 1440, configurable: true })
    try {
      const { wrapper } = await setup('/')
      const resizer = wrapper.find('[data-test="sidebar-resizer"]')
      expect(resizer.exists()).toBe(true)

      const leftNav = wrapper.findComponent(UnifiedLeftNav)
      expect(leftNav.props('width')).toBe(248)

      await resizer.trigger('mousedown', { button: 0, clientX: 248 })
      window.dispatchEvent(new MouseEvent('mousemove', { clientX: 300 }))
      window.dispatchEvent(new MouseEvent('mouseup'))
      await flushPromises()

      expect(leftNav.props('width')).toBe(300)
      expect(localStorage.getItem('dev-platform-sidebar-width-v4')).toBe('300')

      await resizer.trigger('dblclick')
      await flushPromises()
      expect(leftNav.props('width')).toBe(248)
      expect(localStorage.getItem('dev-platform-sidebar-width-v4')).toBe('248')
    } finally {
      Object.defineProperty(window, 'innerWidth', { value: prevWidth, configurable: true })
    }
  })

  it('does not render browser floating quick-assistant or terminal modal inside AppShell', async () => {
    const { wrapper } = await setup('/')
    expect(wrapper.find('[data-test="quick-assistant-button"]').exists()).toBe(false)
    expect(wrapper.find('[data-test="project-terminal-modal"]').exists()).toBe(false)
  })

  it('inherits current project on Ctrl+N and opens blank new-session form when no project is active', async () => {
    const { wrapper, router } = await setup('/projects/1/sessions/s1', {
      SessionChatPanel: true,
      FileSidebar: true,
      FileViewer: true,
    })

    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'n', code: 'KeyN', ctrlKey: true }))
    await flushPromises()
    expect(router.currentRoute.value.fullPath).toBe('/projects/1/sessions/new')

    const projectPicker = () =>
      wrapper
        .findAllComponents(ContextLabelPicker)
        .find((entry) => entry.attributes('data-test') === 'project-select')

    await router.push('/sessions/new')
    await flushPromises()
    expect((projectPicker() as any)?.props('modelValue')).toBeNull()
    expect(wrapper.find('[data-test="composer-send-btn"]').attributes('disabled')).toBeDefined()
  }, 15000)

  it('carries the project into the new-session form when the route names one', async () => {
    const { wrapper, router } = await setup('/projects/1/sessions/new')

    await flushPromises()
    expect(router.currentRoute.value.fullPath).toBe('/projects/1/sessions/new')
    const projectPicker = wrapper
      .findAllComponents(ContextLabelPicker)
      .find((entry) => entry.attributes('data-test') === 'project-select')
    expect((projectPicker as any)?.props('modelValue')).toBe(1)
    expect(wrapper.find('[data-test="composer-send-btn"]').attributes('title')).not.toBe('请先选择关联的项目')
  }, 15000)
})
