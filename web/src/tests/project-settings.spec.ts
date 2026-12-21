import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { ElMessage } from 'element-plus'
import ProjectSettingsDialog from '../features/projects/ProjectSettingsDialog.vue'
import { useProjectsStore } from '../stores/projects'
import { installTestCSRF } from './csrf-fixture'
import type { ProjectWorktree } from '../api/worktrees'

const project = {
  id: 1,
  name: 'alpha',
  path: '/data/projects/alpha',
  isGit: true,
}

function worktree(overrides: Partial<ProjectWorktree> = {}): ProjectWorktree {
  return {
    id: 5,
    projectId: 1,
    path: '/data/projects/alpha-worktrees/feature-login',
    branch: 'feature/login',
    baseBranch: 'main',
    available: true,
    createdAt: '2026-11-10T10:00:00Z',
    updatedAt: '2026-11-10T10:00:00Z',
    ...overrides,
  }
}

function jsonResponse(body: unknown, status = 200): Response {
  return { status, json: async () => body } as Response
}

function mountDialog() {
  return mount(ProjectSettingsDialog, {
    props: { projectId: 1, visible: true },
    attachTo: document.body,
  })
}

describe('ProjectSettingsDialog', () => {
  let worktrees: ProjectWorktree[]

  beforeEach(() => {
    localStorage.clear()
    setActivePinia(createPinia())
    installTestCSRF()
    worktrees = []
    const projects = useProjectsStore()
    projects.projects = [{ ...project }]
  })

  afterEach(() => {
    vi.restoreAllMocks()
    vi.unstubAllGlobals()
    document.body.innerHTML = ''
  })

  function stubApi() {
    const calls: Array<{ url: string; method: string; body?: unknown }> = []
    vi.stubGlobal(
      'fetch',
      vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
        const url = String(input)
        const method = (init?.method || 'GET').toUpperCase()
        const body = init?.body ? JSON.parse(String(init.body)) : undefined
        calls.push({ url, method, body })

        if (url.endsWith('/api/projects/1/git-info')) {
          return jsonResponse({ isGit: true, branch: 'main', dirty: false })
        }
        if (url.endsWith('/api/projects/1/git/branches')) {
          return jsonResponse({ branches: ['main', 'develop'], current: 'main' })
        }
        if (url.endsWith('/api/projects/1/git/commits?limit=20')) {
          return jsonResponse({ commits: [] })
        }
        if (url.endsWith('/api/projects/1/worktrees') && method === 'GET') {
          return jsonResponse({ worktrees })
        }
        if (url.endsWith('/api/projects/1/worktrees') && method === 'POST') {
          const created = worktree({
            id: worktrees.length + 5,
            branch: String(body?.branch),
            baseBranch: String(body?.baseBranch || 'main'),
            path: String(body?.path || '/data/projects/alpha-worktrees/feature-login'),
          })
          worktrees = [...worktrees, created]
          return jsonResponse(created, 201)
        }
        if (url.includes('/api/projects/1/worktrees/') && method === 'DELETE') {
          const cleanUrl = url.split('?')[0]
          const id = Number(cleanUrl.split('/').pop())
          const branch = worktrees.find((entry) => entry.id === id)?.branch ?? 'feature/login'
          worktrees = worktrees.filter((entry) => entry.id !== id)
          if (url.includes('deleteBranch=true')) {
            return jsonResponse({ removed: true, branch, branchDeleted: true }, 200)
          }
          return { status: 204, json: async () => ({}) } as Response
        }
        if (url.endsWith('/api/projects/1/name')) {
          return jsonResponse({ ...project, name: String(body?.name) })
        }
        return jsonResponse({}, 404)
      }),
    )
    return calls
  }

  it('shows the project identity and saves a display name', async () => {
    const calls = stubApi()
    const projects = useProjectsStore()
    const wrapper = mountDialog()
    await flushPromises()

    expect(wrapper.text()).toContain('alpha')
    expect(wrapper.text()).toContain('/data/projects/alpha')
    expect(wrapper.find('[data-test="project-settings-git-status"]').text()).toContain('main')

    await wrapper.find('#project-name-input').setValue('alpha-renamed')
    const saveBtn = wrapper.findAll('button').find((b) => b.text().trim() === '保存')
    expect(saveBtn).toBeDefined()
    await saveBtn!.trigger('click')
    await flushPromises()

    const save = calls.find((call) => call.url.endsWith('/api/projects/1/name'))
    expect(save?.method).toBe('POST')
    expect(save?.body).toEqual({ name: 'alpha-renamed' })
    expect(projects.byId(1)?.name).toBe('alpha-renamed')
  })

  it('creates a worktree on an existing branch by default', async () => {
    const calls = stubApi()
    const wrapper = mountDialog()
    await flushPromises()

    expect(wrapper.find('[data-test="worktree-empty"]').exists()).toBe(true)
    // Default mode is existing branch; stub branches are ['main', 'develop'] with no checkedOut map.
    await wrapper.find('[data-test="worktree-create-btn"]').trigger('click')
    await flushPromises()

    const create = calls.find((call) => call.url.endsWith('/api/projects/1/worktrees') && call.method === 'POST')
    expect(create?.body).toMatchObject({ mode: 'existing', branch: 'main' })
    expect(wrapper.findAll('[data-test="worktree-row"]')).toHaveLength(1)
  })

  it('shows occupied branch hint and switches to new branch mode from shortcut', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
        const url = String(input)
        const method = (init?.method || 'GET').toUpperCase()
        if (url.endsWith('/api/projects/1/git-info')) {
          return jsonResponse({ isGit: true, branch: 'main', dirty: false })
        }
        if (url.endsWith('/api/projects/1/git/branches')) {
          return jsonResponse({
            branches: ['main'],
            current: 'main',
            checkedOut: {
              main: { branch: 'main', path: '/data/projects/alpha', kind: 'main' },
            },
          })
        }
        if (url.endsWith('/api/projects/1/git/commits?limit=20')) {
          return jsonResponse({ commits: [] })
        }
        if (url.endsWith('/api/projects/1/worktrees') && method === 'GET') {
          return jsonResponse({ worktrees: [] })
        }
        return jsonResponse({}, 404)
      }),
    )

    const wrapper = mountDialog()
    await flushPromises()

    const hint = wrapper.find('[data-test="branch-occupied-hint"]')
    expect(hint.exists()).toBe(true)
    expect(hint.text()).toContain('主目录')
    expect(hint.text()).toContain('/data/projects/alpha')
    expect(wrapper.find('[data-test="worktree-create-btn"]').attributes('disabled')).toBeDefined()

    await wrapper.find('[data-test="new-branch-from-occupied-btn"]').trigger('click')
    await flushPromises()

    expect(wrapper.find('#wt-branch-input').exists()).toBe(true)
  })

  it('creates a worktree and renders it in the list', async () => {
    const calls = stubApi()
    const wrapper = mountDialog()
    await flushPromises()

    const newModeRadio = wrapper.find('[data-test="create-mode-new"] input')
    if (newModeRadio.exists()) {
      await newModeRadio.setValue(true)
    } else {
      await wrapper.find('[data-test="create-mode-new"]').trigger('click')
    }
    await flushPromises()

    expect(wrapper.find('[data-test="worktree-empty"]').exists()).toBe(true)
    await wrapper.find('#wt-branch-input').setValue('feature/login')
    await wrapper.find('[data-test="worktree-create-btn"]').trigger('click')
    await flushPromises()

    const create = calls.find((call) => call.url.endsWith('/api/projects/1/worktrees') && call.method === 'POST')
    expect(create?.body).toMatchObject({ mode: 'new', branch: 'feature/login', baseBranch: 'main' })
    const rows = wrapper.findAll('[data-test="worktree-row"]')
    expect(rows).toHaveLength(1)
    expect(rows[0].text()).toContain('feature/login')
    expect(rows[0].text()).toContain('/data/projects/alpha-worktrees/feature-login')
  })

  it('creates a worktree based on commit id and renders it', async () => {
    const calls = stubApi()
    const wrapper = mountDialog()
    await flushPromises()

    const newModeRadio = wrapper.find('[data-test="create-mode-new"] input')
    if (newModeRadio.exists()) {
      await newModeRadio.setValue(true)
    } else {
      await wrapper.find('[data-test="create-mode-new"]').trigger('click')
    }
    await flushPromises()

    // Switch to commit mode
    const commitRadio = wrapper.find('[data-test="base-type-commit"] input')
    if (commitRadio.exists()) {
      await commitRadio.setValue(true)
    } else {
      await wrapper.find('[data-test="base-type-commit"]').trigger('click')
    }
    await flushPromises()

    expect(wrapper.find('[data-test="worktree-commit-input"]').exists()).toBe(true)

    await wrapper.find('#wt-commit-input').setValue('7a3f8c123456')
    await wrapper.find('[data-test="worktree-create-btn"]').trigger('click')
    await flushPromises()

    const create = calls.find((call) => call.url.endsWith('/api/projects/1/worktrees') && call.method === 'POST')
    expect(create?.body).toMatchObject({
      mode: 'new',
      branch: 'wt-7a3f8c1',
      commit: '7a3f8c123456',
    })
    const rows = wrapper.findAll('[data-test="worktree-row"]')
    expect(rows).toHaveLength(1)
  })

  it('surfaces git error detail when git rejects a branch name', async () => {
    const errSpy = vi.spyOn(ElMessage, 'error').mockImplementation(() => ({}) as any)
    vi.stubGlobal(
      'fetch',
      vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
        const url = String(input)
        const method = (init?.method || 'GET').toUpperCase()
        if (url.endsWith('/api/projects/1/git-info')) {
          return jsonResponse({ isGit: true, branch: 'main', dirty: false })
        }
        if (url.endsWith('/api/projects/1/git/branches')) {
          return jsonResponse({ branches: ['main'], current: 'main' })
        }
        if (url.endsWith('/api/projects/1/git/commits?limit=20')) {
          return jsonResponse({ commits: [] })
        }
        if (url.endsWith('/api/projects/1/worktrees') && method === 'GET') {
          return jsonResponse({ worktrees: [] })
        }
        if (url.endsWith('/api/projects/1/worktrees') && method === 'POST') {
          return jsonResponse(
            {
              error: 'git_operation_failed',
              message: "fatal: 'bad branch' is not a valid branch name",
            },
            400,
          )
        }
        return jsonResponse({}, 404)
      }),
    )

    const wrapper = mountDialog()
    await flushPromises()

    const newModeRadio = wrapper.find('[data-test="create-mode-new"] input')
    if (newModeRadio.exists()) {
      await newModeRadio.setValue(true)
    } else {
      await wrapper.find('[data-test="create-mode-new"]').trigger('click')
    }
    await flushPromises()

    await wrapper.find('#wt-branch-input').setValue('bad branch')
    await wrapper.find('[data-test="worktree-create-btn"]').trigger('click')
    await flushPromises()

    expect(errSpy).toHaveBeenCalledWith("fatal: 'bad branch' is not a valid branch name")
  })

  it('creates a worktree on a Chinese branch name', async () => {
    const calls = stubApi()
    const wrapper = mountDialog()
    await flushPromises()

    const newModeRadio = wrapper.find('[data-test="create-mode-new"] input')
    if (newModeRadio.exists()) {
      await newModeRadio.setValue(true)
    } else {
      await wrapper.find('[data-test="create-mode-new"]').trigger('click')
    }
    await flushPromises()

    await wrapper.find('#wt-branch-input').setValue('测试分支')
    await flushPromises()

    await wrapper.find('[data-test="worktree-create-btn"]').trigger('click')
    await flushPromises()

    const create = calls.find((call) => call.url.endsWith('/api/projects/1/worktrees') && call.method === 'POST')
    expect(create?.body).toMatchObject({ mode: 'new', branch: '测试分支', baseBranch: 'main' })
    expect(wrapper.findAll('[data-test="worktree-row"]')).toHaveLength(1)
  })

  it('removes a worktree after confirmation without deleting branch by default', async () => {
    worktrees = [worktree()]
    const calls = stubApi()
    const wrapper = mountDialog()
    await flushPromises()

    await wrapper.find('[data-test="worktree-remove-btn"]').trigger('click')
    await flushPromises()

    const confirmBtn = document.body.querySelector('[data-test="worktree-confirm-remove-btn"]') as HTMLElement | null
    expect(confirmBtn).not.toBeNull()
    confirmBtn!.click()
    await flushPromises()

    const remove = calls.find((call) => call.method === 'DELETE')
    expect(remove?.url).toBe('/api/projects/1/worktrees/5')
    expect(wrapper.findAll('[data-test="worktree-row"]')).toHaveLength(0)
  })

  it('removes a worktree and warns when optional safe branch delete keeps unmerged branch', async () => {
    worktrees = [worktree()]
    const warnSpy = vi.spyOn(ElMessage, 'warning').mockImplementation(() => ({}) as any)
    vi.stubGlobal(
      'fetch',
      vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
        const url = String(input)
        const method = (init?.method || 'GET').toUpperCase()
        if (url.endsWith('/api/projects/1/git-info')) {
          return jsonResponse({ isGit: true, branch: 'main', dirty: false })
        }
        if (url.endsWith('/api/projects/1/git/branches')) {
          return jsonResponse({ branches: ['main', 'feature/login'], current: 'main' })
        }
        if (url.endsWith('/api/projects/1/git/commits?limit=20')) {
          return jsonResponse({ commits: [] })
        }
        if (url.endsWith('/api/projects/1/worktrees') && method === 'GET') {
          return jsonResponse({ worktrees })
        }
        if (url.includes('/api/projects/1/worktrees/5?deleteBranch=true') && method === 'DELETE') {
          worktrees = []
          return jsonResponse({
            removed: true,
            branch: 'feature/login',
            branchDeleted: false,
            branchError: 'branch_not_merged',
            branchMessage: "error: The branch 'feature/login' is not fully merged.",
          })
        }
        return jsonResponse({}, 404)
      }),
    )

    const wrapper = mountDialog()
    await flushPromises()

    await wrapper.find('[data-test="worktree-remove-btn"]').trigger('click')
    await flushPromises()

    const checkbox = document.body.querySelector('[data-test="worktree-delete-branch-checkbox"] input') as HTMLInputElement | null
    expect(checkbox).not.toBeNull()
    checkbox!.click()
    await flushPromises()

    const confirmBtn = document.body.querySelector('[data-test="worktree-confirm-remove-btn"]') as HTMLElement | null
    expect(confirmBtn).not.toBeNull()
    confirmBtn!.click()
    await flushPromises()

    expect(warnSpy).toHaveBeenCalled()
    expect(wrapper.findAll('[data-test="worktree-row"]')).toHaveLength(0)
  })

  it('hides git worktree section for a non-git project', async () => {
    const projects = useProjectsStore()
    projects.projects = [{ ...project, isGit: false }]
    stubApi()
    const wrapper = mountDialog()
    await flushPromises()

    expect(wrapper.find('[data-test="project-settings-git-status"]').exists()).toBe(false)
    expect(wrapper.find('[data-test="worktree-create-btn"]').exists()).toBe(false)
  })
})
