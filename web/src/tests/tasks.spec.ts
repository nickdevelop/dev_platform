import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { flushPromises, mount } from '@vue/test-utils'
import type { Task, TaskRun } from '../api/tasks'
import TaskFormPage from '../features/tasks/TaskFormPage.vue'
import TaskDetailView from '../features/tasks/TaskDetailView.vue'

const routerPush = vi.fn()
vi.mock('vue-router', () => ({
  useRouter: () => ({ push: routerPush }),
}))

describe('Tasks Module Unit Tests', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.restoreAllMocks()
    localStorage.clear()
    routerPush.mockClear()
  })

  it('TaskFormPage renders template inputs, execution mode choices and live preview', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn(async (input: RequestInfo | URL) => {
        const path = new URL(String(input), 'http://localhost').pathname
        const body =
          path === '/api/projects'
            ? { projects: [{ id: 1, name: 'demo-proj', path: '/demo' }] }
            : path === '/api/agent-backends'
              ? {
                  backends: [
                    { backend: 'opencode_v2', label: 'OpenCode V2', enabled: true },
                    { backend: 'pi', label: 'Pi Agent', enabled: true },
                  ],
                }
              : path === '/api/prompts'
                ? { prompts: [] }
                : {}
        return { status: 200, json: async () => body } as Response
      }),
    )

    const wrapper = mount(TaskFormPage, {
      props: {
        initialProjectId: 1,
      },
    })
    await flushPromises()

    expect(wrapper.find('[data-test="input-task-title"]').exists()).toBe(true)
    expect(wrapper.find('[data-test="btn-submit-task"]').text()).toContain('创建任务')
    expect(wrapper.text()).toContain('配置预览')

    const modeCards = wrapper.findAll('.mode-card')
    expect(modeCards.length).toBe(3)
    expect(wrapper.text()).toContain('手动执行')
    expect(wrapper.text()).toContain('定时单次')
    expect(wrapper.text()).toContain('Cron 周期')

    // Switch to cron shows cron builder and forecast preview
    await modeCards[2].trigger('click')
    await flushPromises()
    expect(wrapper.find('#task-cron-expr').exists()).toBe(true)
    expect(wrapper.text()).toContain('接下来 5 次触发')
  })

  it('TaskDetailView renders runs table, error summary, and opens TaskRunDrawer', async () => {
    const mockTask: Task = {
      id: 10,
      title: '生产环境巡检',
      description: '日常定时巡检',
      taskType: 'standard',
      projectId: 1,
      backend: 'opencode_v2',
      model: 'gpt-4o',
      promptTemplate: '请检查生产环境错误日志并汇总',
      scheduleType: 'cron',
      cronExpr: '0 9 * * *',
      scheduleEnabled: true,
      lastRunStatus: 'success',
      status: 'active',
      createdAt: '2026-10-18T00:00:00Z',
      updatedAt: '2026-10-18T00:00:00Z',
    }

    const mockRuns: TaskRun[] = [
      {
        id: 101,
        taskId: 10,
        sessionId: 'sess_task_101',
        triggerType: 'manual',
        status: 'success',
        prompt: '请检查生产环境错误日志并汇总',
        triggeredAt: '2026-10-19T09:00:00Z',
        finishedAt: '2026-10-19T09:01:30Z',
        createdAt: '2026-10-19T09:00:00Z',
      },
      {
        id: 102,
        taskId: 10,
        sessionId: 'sess_task_102',
        triggerType: 'cron',
        status: 'failed',
        prompt: '请检查生产环境错误日志并汇总',
        error: 'Agent timeout after 300s',
        triggeredAt: '2026-10-20T09:00:00Z',
        finishedAt: '2026-10-20T09:05:00Z',
        createdAt: '2026-10-20T09:00:00Z',
      },
    ]

    vi.stubGlobal(
      'fetch',
      vi.fn(async (input: RequestInfo | URL) => {
        const path = new URL(String(input), 'http://localhost').pathname
        const body =
          path === '/api/projects'
            ? { projects: [{ id: 1, name: 'demo-proj', path: '/demo' }] }
            : path === '/api/tasks/10'
              ? mockTask
              : path === '/api/tasks/10/runs'
                ? { runs: mockRuns }
                : {}
        return { status: 200, json: async () => body } as Response
      }),
    )

    const wrapper = mount(TaskDetailView, {
      props: {
        taskId: 10,
      },
      global: {
        stubs: {
          TaskRunDrawer: {
            props: ['visible', 'taskTitle', 'projectId', 'run'],
            template: '<div v-if="visible" data-test="task-run-drawer" :data-session="run?.sessionId">{{ taskTitle }}</div>',
          },
        },
      },
    })
    await flushPromises()

    expect(wrapper.find('.task-title').text()).toBe('生产环境巡检')
    expect(wrapper.find('[data-test="btn-trigger-task"]').exists()).toBe(true)

    const table = wrapper.find('[data-test="task-runs-table"]')
    expect(table.exists()).toBe(true)
    expect(wrapper.findAll('[data-test="task-run-row"]')).toHaveLength(2)
    expect(wrapper.text()).toContain('#101')
    expect(wrapper.text()).toContain('Agent timeout after 300s')

    // Click "查看会话" opens the drawer
    await wrapper.find('[data-test="btn-view-session"]').trigger('click')
    await flushPromises()

    const drawer = wrapper.find('[data-test="task-run-drawer"]')
    expect(drawer.exists()).toBe(true)
    expect(drawer.attributes('data-session')).toBe('sess_task_101')
  })
})
