import { describe, expect, it, beforeEach, vi } from 'vitest'
import { setActivePinia, createPinia } from 'pinia'
import { flushPromises, mount } from '@vue/test-utils'
import { useWorkspaceDockStore, FILE_TREE_TAB_KEY } from '../stores/workspaceDock'
import { useProjectsStore } from '../stores/projects'
import * as filesApi from '../api/files'
import type { FileTreeNode } from '../shared/types/files'
import WorkspaceDockPanel from '../features/workspace/WorkspaceDockPanel.vue'

describe('WorkspaceDockStore & WorkspaceDockPanel (v4)', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    localStorage.clear()
  })

  it('initializes with default state', () => {
    const store = useWorkspaceDockStore()
    expect(store.openTabs).toEqual([])
    expect(store.activeTabKey).toBe(FILE_TREE_TAB_KEY)
    expect(store.maximized).toBe(false)
    expect(store.effectiveScope).toBeNull()
  })

  it('opens a file tab and handles duplicate open', () => {
    const store = useWorkspaceDockStore()
    store.setSessionScope(1, 0)

    const tab1 = store.openFile({ projectId: 1, worktreeId: 0, path: 'src/main.ts' })
    expect(store.openTabs.length).toBe(1)
    expect(store.activeTabKey).toBe(tab1.key)
    expect(tab1.name).toBe('main.ts')
    expect(store.isTabForeign(tab1)).toBe(false)

    // Opening same file updates active tab
    const tab2 = store.openFile({ projectId: 1, worktreeId: 0, path: 'src/main.ts', initialLine: 10 })
    expect(store.openTabs.length).toBe(1)
    expect(tab2.initialLine).toBe(10)
  })

  it('marks foreign tabs when scope changes', () => {
    const store = useWorkspaceDockStore()
    store.setSessionScope(1, 0)

    const tabA = store.openFile({ projectId: 1, worktreeId: 0, path: 'src/a.ts' })
    expect(store.isTabForeign(tabA)).toBe(false)

    store.setSessionScope(2, 0)
    expect(store.isTabForeign(tabA)).toBe(true)

    const tabB = store.openFile({ projectId: 2, worktreeId: 0, path: 'src/b.ts' })
    expect(store.isTabForeign(tabB)).toBe(false)
    expect(store.openTabs.length).toBe(2)
  })

  it('manages drafts and dirty status per tab', () => {
    const store = useWorkspaceDockStore()
    const tab = store.openFile({ projectId: 1, path: 'src/test.ts' })

    expect(tab.isDirty).toBe(false)
    store.setDraft(tab.key, 'const x = 1;', true)
    expect(tab.draftContent).toBe('const x = 1;')
    expect(tab.isDirty).toBe(true)
    expect(store.hasDirtyTabs).toBe(true)

    store.markSaved(tab.key)
    expect(tab.isDirty).toBe(false)
    expect(store.hasDirtyTabs).toBe(false)
  })

  it('closes tab and selects next tab or fallback to filetree', () => {
    const store = useWorkspaceDockStore()
    const t1 = store.openFile({ projectId: 1, path: '1.txt' })
    const t2 = store.openFile({ projectId: 1, path: '2.txt' })

    expect(store.activeTabKey).toBe(t2.key)
    store.closeTab(t2.key)
    expect(store.openTabs.length).toBe(1)
    expect(store.activeTabKey).toBe(t1.key)

    store.closeTab(t1.key)
    expect(store.openTabs.length).toBe(0)
    expect(store.activeTabKey).toBe(FILE_TREE_TAB_KEY)
  })

  it('toggles maximized state and clears maximized when collapsed', () => {
    const store = useWorkspaceDockStore()
    store.setPreviewCollapsed(false)
    expect(store.maximized).toBe(false)

    store.toggleMaximized()
    expect(store.maximized).toBe(true)

    store.setPreviewCollapsed(true)
    expect(store.previewCollapsed).toBe(true)
    expect(store.maximized).toBe(false)

    store.setMaximized(true)
    expect(store.previewCollapsed).toBe(false)
    expect(store.maximized).toBe(true)
  })

  it('renders FileSidebar with view-mode="full", quick-open (+), and maximize button in WorkspaceDockPanel', async () => {
    const store = useWorkspaceDockStore()
    store.setPreviewCollapsed(false)
    store.setSessionScope(1, 0, 'sess-1')

    const wrapper = mount(WorkspaceDockPanel, {
      global: {
        stubs: {
          FileSidebar: {
            props: ['viewMode', 'projectId'],
            template: '<div class="file-sidebar-stub" :data-view-mode="viewMode"></div>',
          },
          FileViewer: true,
          QuickFileSearchDialog: true,
        },
      },
    })

    const sidebar = wrapper.find('.file-sidebar-stub')
    expect(sidebar.exists()).toBe(true)
    expect(sidebar.attributes('data-view-mode')).toBe('full')
    expect(wrapper.find('[data-test="quick-open-btn"]').exists()).toBe(true)
    expect(wrapper.find('[data-test="maximize-preview-pane-btn"]').exists()).toBe(true)
    expect(wrapper.find('[data-test="toggle-filetree-panel-btn"]').exists()).toBe(false)

    await wrapper.find('[data-test="quick-open-btn"]').trigger('click')
    expect(store.quickSearchOpen).toBe(true)
    expect(wrapper.find('[data-test="file-breadcrumb-bar"]').exists()).toBe(false)
  })

  it('shows FileBreadcrumbBar on opened file tabs, switches files from popover, and returns to file tree', async () => {
    const store = useWorkspaceDockStore()
    const projectsStore = useProjectsStore()
    projectsStore.projects = [{ id: 1, name: 'alpha', path: '/workspace/alpha' } as never]
    store.setPreviewCollapsed(false)
    store.setSessionScope(1, 0, 'sess-1')
    store.openFile({ projectId: 1, worktreeId: 0, path: 'src/features/App.vue' })

    const treeSpy = vi.spyOn(filesApi, 'getFileTree').mockResolvedValue([
      { name: 'App.vue', path: 'src/features/App.vue', isDir: false },
      { name: 'Header.vue', path: 'src/features/Header.vue', isDir: false },
    ])

    const wrapper = mount(WorkspaceDockPanel, {
      attachTo: document.body,
      global: {
        stubs: {
          FileSidebar: true,
          FileViewer: true,
          QuickFileSearchDialog: true,
        },
      },
    })

    const bar = wrapper.find('[data-test="file-breadcrumb-bar"]')
    expect(bar.exists()).toBe(true)
    expect(bar.text()).toContain('alpha')
    expect(bar.text()).toContain('src')
    expect(bar.text()).toContain('features')
    expect(bar.text()).toContain('App.vue')

    // Click the current file segment to open sibling listing and switch to Header.vue in a new tab
    await bar.find('[data-test="breadcrumb-file"]').trigger('click')
    await flushPromises()
    expect(treeSpy).toHaveBeenCalledWith(1, 'src/features', undefined)

    const items = Array.from(document.querySelectorAll('[data-test="breadcrumb-menu-item"]')) as HTMLButtonElement[]
    const headerItem = items.find((el) => el.getAttribute('data-path') === 'src/features/Header.vue')
    expect(headerItem).toBeTruthy()
    headerItem!.click()
    await flushPromises()

    expect(store.openTabs.map((t) => t.path)).toEqual([
      'src/features/App.vue',
      'src/features/Header.vue',
    ])
    expect(store.currentTab?.path).toBe('src/features/Header.vue')

    // Click rightmost 文件树 button to return to the file tree panel
    await bar.find('[data-test="breadcrumb-filetree-btn"]').trigger('click')
    expect(store.activeTabKey).toBe(FILE_TREE_TAB_KEY)

    wrapper.unmount()
    treeSpy.mockRestore()
  })

  it('keeps popover strictly click-controlled, drills down directories without auto-closing, and supports navigating back to root', async () => {
    const store = useWorkspaceDockStore()
    const projectsStore = useProjectsStore()
    projectsStore.projects = [{ id: 1, name: 'alpha', path: '/workspace/alpha' } as never]
    store.setPreviewCollapsed(false)
    store.setSessionScope(1, 0, 'sess-1')
    store.openFile({ projectId: 1, worktreeId: 0, path: 'src/features/App.vue' })

    const treeMap: Record<string, FileTreeNode[]> = {
      '': [{ name: 'src', path: 'src', isDir: true }, { name: 'README.md', path: 'README.md', isDir: false }],
      src: [
        { name: 'features', path: 'src/features', isDir: true },
        { name: 'main.ts', path: 'src/main.ts', isDir: false },
      ],
      'src/features': [
        { name: 'files', path: 'src/features/files', isDir: true },
        { name: 'App.vue', path: 'src/features/App.vue', isDir: false },
      ],
      'src/features/files': [
        { name: 'FileViewer.vue', path: 'src/features/files/FileViewer.vue', isDir: false },
      ],
    }

    const treeSpy = vi.spyOn(filesApi, 'getFileTree').mockImplementation(async (_proj, dir) => {
      return treeMap[dir ?? ''] ?? []
    })

    const wrapper = mount(WorkspaceDockPanel, {
      attachTo: document.body,
      global: {
        stubs: {
          FileSidebar: true,
          FileViewer: true,
          QuickFileSearchDialog: true,
        },
      },
    })

    const bar = wrapper.find('[data-test="file-breadcrumb-bar"]')

    // Project root name must be non-clickable
    const rootEl = bar.find('[data-test="breadcrumb-root"]')
    expect(rootEl.exists()).toBe(true)
    expect(rootEl.element.tagName).toBe('SPAN')
    expect(rootEl.classes()).toContain('is-readonly')
    await rootEl.trigger('click')
    await flushPromises()
    expect(document.querySelector('[data-test="breadcrumb-popover"]')).toBeNull()
    expect(treeSpy).not.toHaveBeenCalled()

    const dirBtns = bar.findAll('[data-test="breadcrumb-dir"]')
    const featuresSegBtn = dirBtns.find((b) => b.text().trim() === 'features')!

    // Hovering must NOT open the popover (strictly controlled mode, no hover fallback)
    await featuresSegBtn.trigger('mouseenter')
    await flushPromises()
    expect(document.querySelector('[data-test="breadcrumb-popover"]')).toBeNull()
    expect(treeSpy).not.toHaveBeenCalled()

    // Clicking directory 'features' lists its SIBLINGS (inside parent 'src'), highlighting 'features'
    await featuresSegBtn.trigger('click')
    await flushPromises()
    expect(treeSpy).toHaveBeenCalledWith(1, 'src', undefined)
    expect(document.querySelector('[data-test="breadcrumb-popover"]')).toBeTruthy()
    expect(document.querySelector('.breadcrumb-menu-path')?.textContent?.trim()).toBe('src')

    const featuresBtn = Array.from(document.querySelectorAll('[data-test="breadcrumb-menu-item"]'))
      .find((el) => el.getAttribute('data-path') === 'src/features') as HTMLButtonElement
    expect(featuresBtn.classList.contains('is-active')).toBe(true)

    // Clicking subfolder 'features' inside the popover drills into 'src/features' without auto-closing
    featuresBtn.click()
    await flushPromises()
    expect(treeSpy).toHaveBeenCalledWith(1, 'src/features', undefined)
    expect(document.querySelector('[data-test="breadcrumb-popover"]')).toBeTruthy()
    expect(document.querySelector('.breadcrumb-menu-path')?.textContent?.trim()).toBe('src/features')

    // Drilling into 'files' keeps popover open and loads 'src/features/files'
    const filesBtn = Array.from(document.querySelectorAll('[data-test="breadcrumb-menu-item"]'))
      .find((el) => el.getAttribute('data-path') === 'src/features/files') as HTMLButtonElement
    filesBtn.click()
    await flushPromises()
    expect(treeSpy).toHaveBeenCalledWith(1, 'src/features/files', undefined)
    expect(document.querySelector('[data-test="breadcrumb-popover"]')).toBeTruthy()
    expect(document.querySelector('.breadcrumb-menu-path')?.textContent?.trim()).toBe('src/features/files')

    // Going up with '..' to root keeps popover open
    for (const expectedDir of ['src/features', 'src', '/']) {
      const upBtn = document.querySelector('[data-test="breadcrumb-up-btn"]') as HTMLButtonElement
      expect(upBtn).toBeTruthy()
      upBtn.click()
      await flushPromises()
      expect(document.querySelector('[data-test="breadcrumb-popover"]')).toBeTruthy()
      expect(document.querySelector('.breadcrumb-menu-path')?.textContent?.trim()).toBe(expectedDir)
    }

    // Re-drill via 'src' -> 'features' -> 'files' -> select 'FileViewer.vue' opens in new tab
    const srcItem = Array.from(document.querySelectorAll('[data-test="breadcrumb-menu-item"]'))
      .find((el) => el.getAttribute('data-path') === 'src') as HTMLButtonElement
    srcItem.click()
    await flushPromises()
    const featuresItem = Array.from(document.querySelectorAll('[data-test="breadcrumb-menu-item"]'))
      .find((el) => el.getAttribute('data-path') === 'src/features') as HTMLButtonElement
    featuresItem.click()
    await flushPromises()
    const filesItem = Array.from(document.querySelectorAll('[data-test="breadcrumb-menu-item"]'))
      .find((el) => el.getAttribute('data-path') === 'src/features/files') as HTMLButtonElement
    filesItem.click()
    await flushPromises()
    const viewerItem = Array.from(document.querySelectorAll('[data-test="breadcrumb-menu-item"]'))
      .find((el) => el.getAttribute('data-path') === 'src/features/files/FileViewer.vue') as HTMLButtonElement
    viewerItem.click()
    await flushPromises()

    expect(store.openTabs.map((t) => t.path)).toEqual([
      'src/features/App.vue',
      'src/features/files/FileViewer.vue',
    ])
    expect(store.currentTab?.path).toBe('src/features/files/FileViewer.vue')
    expect(document.querySelector('[data-test="breadcrumb-popover"]')).toBeNull()

    // Clicking outside closes an open popover
    await bar.find('[data-test="breadcrumb-file"]').trigger('click')
    await flushPromises()
    expect(document.querySelector('[data-test="breadcrumb-popover"]')).toBeTruthy()
    document.body.click()
    await flushPromises()
    expect(document.querySelector('[data-test="breadcrumb-popover"]')).toBeNull()

    wrapper.unmount()
    treeSpy.mockRestore()
  })

  it('renders external file breadcrumb segments as read-only without calling getFileTree', async () => {
    const store = useWorkspaceDockStore()
    store.setPreviewCollapsed(false)
    store.setSessionScope(1, 0, 'sess-1')
    store.openFile({ projectId: 1, worktreeId: 0, path: '/tmp/agent/demo.html' })

    const treeSpy = vi.spyOn(filesApi, 'getFileTree').mockResolvedValue([])

    const wrapper = mount(WorkspaceDockPanel, {
      global: {
        stubs: {
          FileSidebar: true,
          FileViewer: true,
          QuickFileSearchDialog: true,
        },
      },
    })

    const bar = wrapper.find('[data-test="file-breadcrumb-bar"]')
    expect(bar.exists()).toBe(true)
    expect(bar.findAll('[data-test="breadcrumb-segment"]').length).toBeGreaterThan(0)
    expect(bar.find('[data-test="breadcrumb-dir"]').exists()).toBe(false)
    expect(bar.find('[data-test="breadcrumb-file"]').exists()).toBe(false)
    expect(treeSpy).not.toHaveBeenCalled()

    await bar.find('[data-test="breadcrumb-filetree-btn"]').trigger('click')
    expect(store.activeTabKey).toBe(FILE_TREE_TAB_KEY)

    treeSpy.mockRestore()
  })
})
