// The open-tab model: sessions and workspace management pages share one tab strip, in
// the order the user opened them, with one tab per session and one per project
// settings page. Tab identity is a single key, so closing, activating and
// rendering never have to know which kind they are dealing with.
import { beforeEach, describe, expect, it } from 'vitest'
import { mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import SessionTabs from '../features/workspace/SessionTabs.vue'
import { tabKey, useOpenTabsStore, type OpenTab } from '../stores/openTabs'

function freshStore() {
  setActivePinia(createPinia())
  return useOpenTabsStore()
}

// sessionIdOf narrows the tab kinds the old assertions care about: only a
// session tab carries a session id.
function sessionIdOf(tab: OpenTab | null): string | null {
  return tab && tab.kind === 'session' ? tab.sessionId : null
}

describe('open tabs store', () => {
  beforeEach(() => localStorage.clear())

  it('gives each kind its own key', () => {
    const session: OpenTab = { kind: 'session', projectId: 3, sessionId: 'ses-1', title: 'x' }
    const settings: OpenTab = { kind: 'platform-settings' }
    expect(tabKey(session)).toBe('ses-1')
    expect(tabKey(settings)).toBe('platform-settings')
  })

  it('opens one new-session tab however often its routes are visited', () => {
    const store = freshStore()
    store.openNewSession()
    store.openNewSession()
    expect(store.tabs).toHaveLength(1)
    expect(store.tabs[0]).toEqual({ kind: 'new-session' })
    expect(tabKey(store.tabs[0])).toBe('new-session')
  })

  it('opens one task tab per task and refreshes its title from the task list', () => {
    const store = freshStore()
    store.openTask(5, '')
    store.openTask(5, '构建部署')
    store.openTask(6, '另一个')
    expect(store.tabs.map(tabKey)).toEqual(['task:5', 'task:6'])
    expect(store.tabs[0]).toEqual({ kind: 'task', taskId: 5, title: '构建部署' })

    store.updateTaskTitle(6, '改名后')
    expect((store.tabs[1] as Extract<OpenTab, { kind: 'task' }>).title).toBe('改名后')
  })

  it('opens one platform-settings tab however often the categories are visited', () => {
    const store = freshStore()
    store.openPlatformSettings()
    store.openPlatformSettings()
    expect(store.tabs).toEqual([{ kind: 'platform-settings' }])
    expect(tabKey(store.tabs[0])).toBe('platform-settings')
  })

  it('replaces the new-session tab in place with the created session tab', () => {
    const store = freshStore()
    store.openTab(3, 'ses-1', 'first')
    store.openNewSession()

    store.promoteNewSession(3, 'ses-new')
    // The created session takes the strip position the new tab held, and the
    // focus moves to it; the title arrives later via updateTitle.
    expect(store.tabs.map(tabKey)).toEqual(['ses-1', 'ses-new'])
    expect(store.tabs[1]).toEqual({ kind: 'session', projectId: 3, sessionId: 'ses-new', title: '' })
    expect(store.lastActiveKey).toBe('ses-new')

    store.updateTitle('ses-new', '派生的任务名')
    expect((store.tabs[1] as Extract<OpenTab, { kind: 'session' }>).title).toBe('派生的任务名')
  })

  it('still opens a plain session tab when promoting without a new tab', () => {
    const store = freshStore()
    store.promoteNewSession(3, 'ses-x')
    expect(store.tabs).toEqual([{ kind: 'session', projectId: 3, sessionId: 'ses-x', title: '' }])
  })

  it('persists and restores the new kinds', () => {
    const store = freshStore()
    store.openNewSession()
    store.openTask(5, '构建部署')
    store.openPlatformSettings()
    store.setActiveKey('task:5')

    const reloaded = freshStore()
    expect(reloaded.tabs).toEqual([
      { kind: 'new-session' },
      { kind: 'task', taskId: 5, title: '构建部署' },
      { kind: 'platform-settings' },
    ])
    expect(reloaded.preferredTab ? tabKey(reloaded.preferredTab) : null).toBe('task:5')
  })

  it('keeps sessions and settings side by side in opening order', () => {
    const store = freshStore()
    store.openTab(3, 'ses-1', 'first')
    store.openPlatformSettings()
    store.openTab(3, 'ses-2', 'second')

    expect(store.tabs.map(tabKey)).toEqual(['ses-1', 'platform-settings', 'ses-2'])
  })

  it('closes by key for either kind, and by session id for sessions', () => {
    const store = freshStore()
    store.openTab(3, 'ses-1', 'first')
    store.openPlatformSettings()

    store.closeTabByKey('platform-settings')
    expect(store.tabs.map(tabKey)).toEqual(['ses-1'])

    store.openPlatformSettings()
    store.closeTab('ses-1')
    expect(store.tabs.map(tabKey)).toEqual(['platform-settings'])
  })

  it('moves a settings tab to the front when it is opened again', () => {
    const store = freshStore()
    store.openPlatformSettings()
    store.openTab(3, 'ses-1', 'first')
    store.openPlatformSettings()
    expect(store.tabs.map(tabKey)).toEqual(['ses-1', 'platform-settings'])
  })

  it('migrates the tabs a previous version stored', () => {
    localStorage.setItem(
      'dev-platform-open-tabs',
      JSON.stringify([{ projectId: 7, sessionId: 'ses-old', title: 'old session' }]),
    )
    const store = freshStore()

    expect(store.tabs).toEqual([{ kind: 'session', projectId: 7, sessionId: 'ses-old', title: 'old session' }])
    // The migrated set is written under the new key, so a later load never
    // sees the old shape again.
    expect(JSON.parse(localStorage.getItem('dev-platform-open-tabs-v2') ?? '[]')).toEqual([
      { kind: 'session', projectId: 7, sessionId: 'ses-old', title: 'old session' },
    ])
  })

  it('removes the legacy key after migrating, so it never comes back', () => {
    localStorage.setItem(
      'dev-platform-open-tabs',
      JSON.stringify([{ projectId: 7, sessionId: 'ses-old', title: 'old session' }]),
    )
    const store = freshStore()

    expect(store.tabs).toHaveLength(1)
    expect(localStorage.getItem('dev-platform-open-tabs')).toBeNull()
  })

  it('keeps an emptied strip empty instead of resurrecting legacy tabs', () => {
    // A user who migrated earlier still has the legacy key around; emptying
    // the strip must stay empty on the next load, not bring the old tabs back.
    localStorage.setItem(
      'dev-platform-open-tabs',
      JSON.stringify([{ projectId: 7, sessionId: 'ses-old', title: 'old session' }]),
    )
    localStorage.setItem('dev-platform-open-tabs-v2', '[]')
    expect(freshStore().tabs).toEqual([])

    localStorage.setItem(
      'dev-platform-open-tabs',
      JSON.stringify([{ projectId: 7, sessionId: 'ses-old', title: 'old session' }]),
    )
    const store = freshStore()
    store.openTab(3, 'ses-1', 'first')
    store.closeAllTabs()
    expect(store.tabs).toEqual([])

    const reloaded = freshStore()
    expect(reloaded.tabs).toEqual([])
  })

  it('restores what it persisted, and ignores a corrupt store', () => {
    const store = freshStore()
    store.openTab(3, 'ses-1', 'first')
    store.openPlatformSettings()

    const reloaded = freshStore()
    expect(reloaded.tabs.map(tabKey)).toEqual(['ses-1', 'platform-settings'])

    localStorage.setItem('dev-platform-open-tabs-v2', 'not json at all')
    expect(freshStore().tabs).toEqual([])
  })

  it('renames a session tab without touching the settings tab', () => {
    const store = freshStore()
    store.openTab(3, 'ses-1', '')
    store.openPlatformSettings()
    store.updateTitle('ses-1', 'now titled')

    expect(store.tabs[0]).toEqual({ kind: 'session', projectId: 3, sessionId: 'ses-1', title: 'now titled' })
    expect(store.tabs[1]).toEqual({ kind: 'platform-settings' })
  })

  it('pins a tab to the front and spares it from bulk closes', () => {
    const store = freshStore()
    store.openTab(3, 'ses-1', 'first')
    store.openTab(3, 'ses-2', 'second')
    store.openPlatformSettings()

    store.pinTab('ses-2')
    expect(store.tabs.map(tabKey)).toEqual(['ses-2', 'ses-1', 'platform-settings'])
    expect(store.tabs[0].pinned).toBe(true)

    // Closing the others keeps the named tab and the pinned one.
    const closed = store.closeOtherTabsByKey('ses-1')
    expect(closed.map(tabKey)).toEqual(['platform-settings'])
    expect(store.tabs.map(tabKey)).toEqual(['ses-2', 'ses-1'])

    // Closing all keeps only the pinned tab.
    const closedAll = store.closeAllTabs()
    expect(closedAll.map(tabKey)).toEqual(['ses-1'])
    expect(store.tabs.map(tabKey)).toEqual(['ses-2'])

    store.unpinTab('ses-2')
    expect(store.tabs[0].pinned).toBeUndefined()
  })

  it('restores a pinned tab with its flag', () => {
    const store = freshStore()
    store.openTab(3, 'ses-1', 'first')
    store.pinTab('ses-1')

    const reloaded = freshStore()
    expect(reloaded.tabs).toEqual([
      { kind: 'session', projectId: 3, sessionId: 'ses-1', title: 'first', pinned: true },
    ])
  })

  it('computes preferredTab as last active tab or first tab, and null when empty', () => {
    const store = freshStore()
    expect(store.preferredTab).toBeNull()

    // 1. When tabs exist but no explicit lastActiveKey set: defaults to first tab
    store.openTab(3, 'ses-1', 'first')
    store.openTab(3, 'ses-2', 'second')
    // openTab automatically marks the newly opened tab as active: ses-2
    expect(sessionIdOf(store.preferredTab)).toBe('ses-2')

    // 2. Setting active key explicitly
    store.setActiveKey('ses-1')
    expect(sessionIdOf(store.preferredTab)).toBe('ses-1')

    // 3. If active tab is closed, preferredTab falls back to remaining
    store.closeTab('ses-1')
    expect(sessionIdOf(store.preferredTab)).toBe('ses-2')

    // 4. Closing all tabs clears preferredTab
    store.closeAllTabs()
    expect(store.preferredTab).toBeNull()
  })

  it('persists lastActiveKey and restores it on next load', () => {
    const store = freshStore()
    store.openTab(3, 'ses-1', 'first')
    store.openTab(3, 'ses-2', 'second')
    store.setActiveKey('ses-1')

    const reloaded = freshStore()
    expect(reloaded.lastActiveKey).toBe('ses-1')
    expect(sessionIdOf(reloaded.preferredTab)).toBe('ses-1')
    expect(reloaded.preferredTab ? tabKey(reloaded.preferredTab) : null).toBe('ses-1')
  })
})

describe('SessionTabs component', () => {
  it('renders a plus button to add new session and emits newTab', async () => {
    const tabs: OpenTab[] = [
      { kind: 'session', projectId: 1, sessionId: 'ses-1', title: '会话 1' },
    ]
    const wrapper = mount(SessionTabs, {
      props: {
        tabs,
        activeKey: 'ses-1',
      },
    })

    const addBtn = wrapper.find('[data-test="tab-add-session"]')
    expect(addBtn.exists()).toBe(true)
    expect(addBtn.text()).toBe('+')

    await addBtn.trigger('click')
    expect(wrapper.emitted('newTab')).toHaveLength(1)
  })

  it('labels the new-session tab, task tabs and platform settings', () => {
    const tabs: OpenTab[] = [
      { kind: 'new-session' },
      { kind: 'task', taskId: 5, title: '构建部署' },
      { kind: 'platform-settings' },
    ]
    const wrapper = mount(SessionTabs, {
      props: {
        tabs,
        activeKey: 'new-session',
      },
    })

    const labels = wrapper.findAll('[data-test="open-tab"] .tab-label').map((node) => node.text())
    expect(labels).toEqual(['new', '构建部署', '设置'])
  })

  it('renders running indicator for running sessions across multiple projects', () => {
    const tabs: OpenTab[] = [
      { kind: 'session', projectId: 1, sessionId: 'A1', title: '会话 A1' },
      { kind: 'session', projectId: 1, sessionId: 'A2', title: '会话 A2' },
      { kind: 'session', projectId: 2, sessionId: 'B1', title: '会话 B1' },
      { kind: 'session', projectId: 2, sessionId: 'B2', title: '会话 B2' },
    ]

    // When A1, A2, B1, B2 are all in runningSessionIds, all of them display RunningIndicator
    const wrapper = mount(SessionTabs, {
      props: {
        tabs,
        activeKey: 'A1',
        runningSessionIds: ['A1', 'A2', 'B1', 'B2'],
      },
    })

    const renderedTabs = wrapper.findAll('[data-test="open-tab"]')
    expect(renderedTabs).toHaveLength(4)

    // All 4 tabs should render running indicator
    for (const tabNode of renderedTabs) {
      expect(tabNode.findComponent({ name: 'RunningIndicator' }).exists()).toBe(true)
    }

    // When activeKey changes to B2, they still all render running indicator
    const wrapperB2 = mount(SessionTabs, {
      props: {
        tabs,
        activeKey: 'B2',
        runningSessionIds: ['A1', 'A2', 'B1', 'B2'],
      },
    })
    for (const tabNode of wrapperB2.findAll('[data-test="open-tab"]')) {
      expect(tabNode.findComponent({ name: 'RunningIndicator' }).exists()).toBe(true)
    }
  })

  it('labels the new-chat tab and chat conversation tabs', () => {
    const tabs: OpenTab[] = [
      { kind: 'new-chat' },
      { kind: 'chat', chatId: 10, title: '我的工作分析' },
      { kind: 'chat', chatId: 11, title: '' },
    ]
    const wrapper = mount(SessionTabs, {
      props: {
        tabs,
        activeKey: 'chat:10',
        newTabTitle: '新建对话',
      },
    })

    const labels = wrapper.findAll('[data-test="open-tab"] .tab-label').map((node) => node.text())
    expect(labels).toEqual(['新对话', '我的工作分析', '未命名对话'])

    const closeButtons = wrapper.findAll('[data-test="close-tab"]')
    expect(closeButtons[0].attributes('aria-label')).toBe('关闭新对话')
    expect(closeButtons[1].attributes('aria-label')).toBe('关闭对话：我的工作分析')

    const addBtn = wrapper.find('[data-test="tab-add-session"]')
    expect(addBtn.attributes('title')).toBe('新建对话')
  })

  it('renders running indicator for running pure-chat tabs', () => {
    const tabs: OpenTab[] = [
      { kind: 'chat', chatId: 20, title: '生成中对话' },
      { kind: 'chat', chatId: 21, title: '空闲对话' },
    ]
    const wrapper = mount(SessionTabs, {
      props: {
        tabs,
        activeKey: 'chat:20',
        runningSessionIds: ['chat:20'],
      },
    })

    const renderedTabs = wrapper.findAll('[data-test="open-tab"]')
    expect(renderedTabs[0].findComponent({ name: 'RunningIndicator' }).exists()).toBe(true)
    expect(renderedTabs[1].findComponent({ name: 'RunningIndicator' }).exists()).toBe(false)
  })
})

describe('open tabs store - pure chat support', () => {
  beforeEach(() => localStorage.clear())

  it('manages pure chat tabs and promotes new-chat to chat tab in place', () => {
    const store = freshStore()
    store.openNewChat()
    expect(store.tabs).toEqual([{ kind: 'new-chat' }])
    expect(tabKey(store.tabs[0])).toBe('new-chat')
    expect(store.lastActiveChatKey).toBe('new-chat')

    // Promote new-chat in place
    store.promoteNewChat(100, '首条对话')
    expect(store.tabs).toEqual([{ kind: 'chat', chatId: 100, title: '首条对话' }])
    expect(tabKey(store.tabs[0])).toBe('chat:100')
    expect(store.lastActiveChatKey).toBe('chat:100')

    // Update title
    store.updateChatTitle(100, '更新后的标题')
    expect((store.tabs[0] as Extract<OpenTab, { kind: 'chat' }>).title).toBe('更新后的标题')

    // Open another chat
    store.openChat(101, '第二条对话')
    expect(store.tabs.map(tabKey)).toEqual(['chat:100', 'chat:101'])

    // Pin tab
    store.pinTab('chat:101')
    expect(store.tabs.map(tabKey)).toEqual(['chat:101', 'chat:100'])
    expect(store.tabs[0].pinned).toBe(true)

    // Close other chat tabs
    const closed = store.closeOtherChatTabsByKey('chat:100')
    expect(closed).toEqual([]) // 101 is pinned, 100 is target, neither closed
    expect(store.tabs.map(tabKey)).toEqual(['chat:101', 'chat:100'])

    // Unpin and close others
    store.unpinTab('chat:101')
    const closed2 = store.closeOtherChatTabsByKey('chat:100')
    expect(closed2.map(tabKey)).toEqual(['chat:101'])
    expect(store.tabs.map(tabKey)).toEqual(['chat:100'])
  })

  it('persists and restores chat tabs across page reloads', () => {
    const store = freshStore()
    store.openChat(42, '持久化测试')
    store.openNewChat()

    const reloaded = freshStore()
    expect(reloaded.tabs).toEqual([
      { kind: 'chat', chatId: 42, title: '持久化测试' },
      { kind: 'new-chat' },
    ])
    expect(reloaded.lastActiveChatKey).toBe('new-chat')
  })
})



describe('open tabs store - session backend', () => {
  beforeEach(() => localStorage.clear())

  it('records the backend a session tab opens with and fills it in later', () => {
    const store = freshStore()
    store.openTab(3, 'ses-b', 'first', 'pi')
    store.openTab(3, 'ses-c', 'second')
    store.setSessionBackend('ses-c', 'opencode-v2')
    store.setSessionBackend('ses-c', 'opencode-v2')

    const [first, second] = store.tabs
    expect(first).toMatchObject({ kind: 'session', sessionId: 'ses-b', backend: 'pi' })
    expect(second).toMatchObject({ kind: 'session', sessionId: 'ses-c', backend: 'opencode-v2' })
    expect(JSON.parse(localStorage.getItem('dev-platform-open-tabs-v2') ?? '[]')[1].backend).toBe('opencode-v2')
  })

  it('keeps a stored backend across reloads and drops a malformed one', () => {
    localStorage.setItem(
      'dev-platform-open-tabs-v2',
      JSON.stringify([
        { kind: 'session', projectId: 1, sessionId: 'ses-ok', title: 't', backend: 'deepseek' },
        { kind: 'session', projectId: 1, sessionId: 'ses-bad', title: 't', backend: 7 },
      ]),
    )
    const store = freshStore()
    expect(store.tabs[0]).toMatchObject({ sessionId: 'ses-ok', backend: 'deepseek' })
    expect(store.tabs[1]).not.toHaveProperty('backend')
  })

  it('promotes the new-session tab without losing its position', () => {
    const store = freshStore()
    store.openTab(3, 'ses-a', 'a', 'pi')
    store.openNewSession()
    store.promoteNewSession(3, 'ses-new')
    expect(store.tabs.map((tab) => tab.kind === 'session' ? tab.sessionId : tab.kind)).toEqual(['ses-a', 'ses-new'])
  })

  it('renders the agent logo on session tabs and keeps the dot for unknown backends', () => {
    const tabs: OpenTab[] = [
      { kind: 'session', projectId: 1, sessionId: 'ses-logo', title: 'Logo', backend: 'pi' },
      { kind: 'session', projectId: 1, sessionId: 'ses-plain', title: 'Plain' },
    ]
    const wrapper = mount(SessionTabs, { props: { tabs, activeKey: 'ses-logo' } })
    const [logoTab, plainTab] = wrapper.findAll('[data-test="open-tab"]')
    expect(logoTab.find('.agent-logo').exists()).toBe(true)
    expect(logoTab.find('.tab-dot').exists()).toBe(false)
    expect(plainTab.find('.agent-logo').exists()).toBe(false)
    expect(plainTab.find('.tab-dot').exists()).toBe(true)
  })

  it('shows refresh and reload items only in context menu of session tabs', async () => {
    const tabs: OpenTab[] = [
      { kind: 'session', projectId: 1, sessionId: 'ses-1', title: 'S1', backend: 'agy' },
      { kind: 'new-session' },
    ]
    const wrapper = mount(SessionTabs, { props: { tabs, activeKey: 'ses-1' } })
    const tabEls = wrapper.findAll('[data-test="open-tab"]')

    await tabEls[0].trigger('contextmenu', { clientX: 10, clientY: 20 })
    expect(wrapper.find('[data-test="menu-refresh-session"]').exists()).toBe(true)
    expect(wrapper.find('[data-test="menu-reload-session"]').exists()).toBe(true)
    await wrapper.find('[data-test="menu-refresh-session"]').trigger('click')
    expect(wrapper.emitted('refreshTab')?.[0]).toEqual([tabs[0]])

    await tabEls[0].trigger('contextmenu', { clientX: 10, clientY: 20 })
    await wrapper.find('[data-test="menu-reload-session"]').trigger('click')
    expect(wrapper.emitted('reloadTab')?.[0]).toEqual([tabs[0]])

    await tabEls[1].trigger('contextmenu', { clientX: 30, clientY: 20 })
    expect(wrapper.find('[data-test="menu-refresh-session"]').exists()).toBe(false)
    expect(wrapper.find('[data-test="menu-reload-session"]').exists()).toBe(false)
  })
})
