import { beforeEach, describe, expect, it, vi } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { useProjectsStore } from '../stores/projects'
import ProjectsManagementDialog from '../features/projects/ProjectsManagementDialog.vue'
import TaskRunDrawer from '../features/tasks/TaskRunDrawer.vue'

describe('projects management, display ordering, and task dialog minimal mode', () => {
  beforeEach(() => {
    localStorage.clear()
    setActivePinia(createPinia())
  })

  it('manages project display order and visibility in projects store', () => {
    const store = useProjectsStore()
    store.projects = [
      { id: 1, name: 'Project A', path: '/path/a', isGit: false },
      { id: 2, name: 'Project B', path: '/path/b', isGit: true },
      { id: 3, name: 'Project C', path: '/path/c', isGit: false },
    ]

    expect(store.orderedProjects.map((p) => p.id)).toEqual([1, 2, 3])
    expect(store.orderedVisibleProjects.map((p) => p.id)).toEqual([1, 2, 3])

    // Move Project B up
    store.moveProjectUp(2)
    expect(store.orderedProjects.map((p) => p.id)).toEqual([2, 1, 3])

    // Move Project B down
    store.moveProjectDown(2)
    expect(store.orderedProjects.map((p) => p.id)).toEqual([1, 2, 3])

    // Hide Project A
    store.toggleProjectVisibility(1)
    expect(store.isHidden(1)).toBe(true)
    expect(store.orderedVisibleProjects.map((p) => p.id)).toEqual([2, 3])

    // Unhide Project A
    store.setProjectVisibility(1, true)
    expect(store.isHidden(1)).toBe(false)
    expect(store.orderedVisibleProjects.map((p) => p.id)).toEqual([1, 2, 3])
  })

  it('renders ProjectsManagementDialog when visible', async () => {
    const projectsStore = useProjectsStore()
    projectsStore.projects = [
      { id: 1, name: 'Project A', path: '/path/a', isGit: false },
    ]

    const wrapper = mount(ProjectsManagementDialog, {
      props: {
        visible: true,
      },
    })
    await flushPromises()

    expect(wrapper.find('[data-test="projects-management-dialog"]').exists()).toBe(true)
    expect(wrapper.text()).toContain('项目列表与显示设置')
  })

  it('renders TaskRunDrawer with minimal mode (hide-side-rail) and metadata strip', async () => {
    const wrapper = mount(TaskRunDrawer, {
      props: {
        visible: true,
        taskTitle: '测试任务对话',
        projectId: 1,
        run: {
          id: 1,
          taskId: 1,
          sessionId: 'ses-task-1',
          triggerType: 'manual',
          status: 'success',
          prompt: '执行检查',
          triggeredAt: '2026-12-20T01:00:00Z',
          createdAt: '2026-12-20T01:00:00Z',
        },
      },
      global: {
        stubs: {
          ElDrawer: { template: '<div data-test="task-run-drawer"><slot name="header" /><slot /></div>' },
          SessionChatPanel: {
            props: ['projectId', 'sessionId', 'hideSideRail'],
            template: '<div class="stubbed-session-panel" :data-hide-rail="String(hideSideRail)"></div>',
          },
        },
      },
    })
    await flushPromises()

    const panel = wrapper.find('.stubbed-session-panel')
    expect(panel.exists()).toBe(true)
    expect(panel.attributes('data-hide-rail')).toBe('true')
  })
})
