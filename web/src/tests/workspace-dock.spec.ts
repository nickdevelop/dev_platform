import { describe, expect, it, beforeEach } from 'vitest'
import { setActivePinia, createPinia } from 'pinia'
import { mount } from '@vue/test-utils'
import { useWorkspaceDockStore, FILE_TREE_TAB_KEY } from '../stores/workspaceDock'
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
  })
})
