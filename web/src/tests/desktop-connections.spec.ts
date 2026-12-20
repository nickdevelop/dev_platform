import { describe, it, expect, vi, beforeEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { nextTick } from 'vue'
import { createMemoryHistory, createRouter } from 'vue-router'
import ConnectionSettings from '../features/settings/ConnectionSettings.vue'
import UnifiedLeftNav from '../features/workspace/UnifiedLeftNav.vue'
import {
  useDesktopConnection,
  resetDesktopStateForTesting,
  type DesktopIpcApi,
  type DesktopStatus,
} from '../shared/desktop'
import { useOpenTabsStore } from '../stores/openTabs'
import { useAuthStore } from '../stores/auth'

describe('Desktop Connections & ConnectionSettings', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.restoreAllMocks()
    resetDesktopStateForTesting()
    delete (window as any).desktopAPI
  })

  it('handles non-desktop environment gracefully', async () => {
    const wrapper = mount(ConnectionSettings)

    expect(wrapper.text()).toContain('服务连接')
    expect(wrapper.text()).toContain('当前处于 Web 浏览器直连模式')
  })

  it('computes isLocal strictly from selfConnectionId even when activeConnectionId differs', async () => {
    const mockConnections = [
      { id: 'local', name: '本地内置服务', type: 'local' as const, createdAt: 1000 },
      { id: 'rem-1', name: '团队开发服', type: 'remote' as const, url: 'http://192.168.1.100:8080', createdAt: 2000 },
    ]

    const remoteSelfStatus: DesktopStatus = {
      activeConnectionId: 'local',
      selfConnectionId: 'rem-1',
      openConnectionIds: ['local', 'rem-1'],
      shortcutConnectionId: 'local',
      connectionState: 'connected',
      localService: { running: true, port: 18080 },
      proxyPort: 34568,
      runtimes: {
        local: { id: 'local', state: 'connected', loaded: true, proxyPort: 34567, runningSessions: 0, pendingInteractions: 0 },
        'rem-1': { id: 'rem-1', state: 'connected', loaded: true, proxyPort: 34568, runningSessions: 0, pendingInteractions: 0 },
      },
    }

    ;(window as any).desktopAPI = {
      getStatus: vi.fn().mockResolvedValue(remoteSelfStatus),
      getConnections: vi.fn().mockResolvedValue(mockConnections),
      onStatusChanged: vi.fn().mockReturnValue(() => {}),
    }

    const desktop = useDesktopConnection()
    await desktop.refresh()

    expect(desktop.activeConnection.value?.id).toBe('local')
    expect(desktop.selfConnection.value?.id).toBe('rem-1')
    expect(desktop.isLocal.value).toBe(false)

    // Flip: selfConnection is local while activeConnection is remote
    desktop.status.value = {
      ...remoteSelfStatus,
      activeConnectionId: 'rem-1',
      selfConnectionId: 'local',
    }
    expect(desktop.selfConnection.value?.id).toBe('local')
    expect(desktop.isLocal.value).toBe(true)
  })

  it('displays multi-connection runtimes and triggers open/close/shortcut without resetting stores', async () => {
    const mockConnections = [
      { id: 'local', name: '本地内置服务', type: 'local' as const, createdAt: 1000 },
      { id: 'rem-1', name: '团队开发服', type: 'remote' as const, url: 'http://192.168.1.100:8080', createdAt: 2000 },
      { id: 'rem-2', name: '预发测试服', type: 'remote' as const, url: 'http://192.168.1.101:8080', createdAt: 3000 },
      { id: 'rem-3', name: '备用服务器', type: 'remote' as const, url: 'http://192.168.1.102:8080', createdAt: 4000 },
    ]

    const baseStatus: DesktopStatus = {
      activeConnectionId: 'local',
      selfConnectionId: 'local',
      openConnectionIds: ['local', 'rem-1', 'rem-2'],
      shortcutConnectionId: 'local',
      connectionState: 'connected',
      localService: { running: true, port: 18080 },
      proxyPort: 34567,
      runtimes: {
        local: { id: 'local', state: 'connected', loaded: true, proxyPort: 34567, runningSessions: 0, pendingInteractions: 0 },
        'rem-1': { id: 'rem-1', state: 'connected', loaded: true, proxyPort: 34568, runningSessions: 2, pendingInteractions: 0 },
        'rem-2': { id: 'rem-2', state: 'idle', loaded: false, runningSessions: 0, pendingInteractions: 0 },
        'rem-3': { id: 'rem-3', state: 'idle', loaded: false, runningSessions: 0, pendingInteractions: 0 },
      },
    }

    const mockApi: Partial<DesktopIpcApi> = {
      getStatus: vi.fn().mockResolvedValue(baseStatus),
      getConnections: vi.fn().mockResolvedValue(mockConnections),
      openConnection: vi.fn().mockResolvedValue({
        ...baseStatus,
        activeConnectionId: 'rem-3',
        openConnectionIds: ['local', 'rem-1', 'rem-2', 'rem-3'],
      }),
      closeConnection: vi.fn().mockResolvedValue({
        ...baseStatus,
        openConnectionIds: ['local', 'rem-2'],
      }),
      setShortcutConnection: vi.fn().mockResolvedValue({
        ...baseStatus,
        shortcutConnectionId: 'rem-1',
      }),
      switchConnection: vi.fn(),
      saveConnection: vi.fn().mockImplementation((conn) => Promise.resolve({ ...conn, id: 'rem-new', createdAt: 5000 })),
      removeConnection: vi.fn().mockResolvedValue(true),
      testConnection: vi.fn().mockResolvedValue({ ok: true, latencyMs: 15, version: '1.0.0' }),
      onStatusChanged: vi.fn().mockReturnValue(() => {}),
    }

    ;(window as any).desktopAPI = mockApi

    // Seed openTabs and auth stores to verify opening/switching no longer wipes them
    const openTabsStore = useOpenTabsStore()
    openTabsStore.openTab(1, 'sess-local-1', '本地会话', 'builtin')
    const authStore = useAuthStore()
    authStore.authenticated = true

    const desktop = useDesktopConnection()
    await desktop.refresh()

    const wrapper = mount(ConnectionSettings)

    await nextTick()
    await nextTick()

    expect(wrapper.text()).toContain('当前聚焦')
    expect(wrapper.text()).toContain('后台运行中 (2)')
    expect(wrapper.text()).toContain('已打开（待加载）')
    expect(wrapper.text()).toContain('未打开')
    expect(wrapper.text()).toContain('快捷默认')

    // Local sole-or-active cannot be closed while others exist? Actually local CAN be closed when others are open;
    // test opening rem-3 (unopened)
    await wrapper.find('[data-test="btn-open-rem-3"]').trigger('click')
    await nextTick()
    expect(mockApi.openConnection).toHaveBeenCalledWith('rem-3')
    expect(openTabsStore.tabs.length).toBe(1)
    expect(authStore.authenticated).toBe(true)

    // Test closing rem-1 (now inside the row's 「更多」 dropdown)
    const rows = wrapper.findAll('tbody tr')
    const rem1Row = rows.find((r) => r.text().includes('团队开发服'))
    expect(rem1Row).toBeDefined()
    await rem1Row!.find('button[aria-label="更多操作"]').trigger('click')
    await nextTick()
    const closeItem = Array.from(document.querySelectorAll<HTMLElement>('[data-test="btn-close-rem-1"]')).pop()
    expect(closeItem).toBeDefined()
    closeItem!.click()
    await nextTick()
    expect(mockApi.closeConnection).toHaveBeenCalledWith('rem-1')

    // Test setting rem-1 as shortcut default (inside 「更多」 dropdown)
    await rem1Row!.find('button[aria-label="更多操作"]').trigger('click')
    await nextTick()
    const shortcutItem = Array.from(document.querySelectorAll<HTMLElement>('[data-test="btn-shortcut-rem-1"]')).pop()
    expect(shortcutItem).toBeDefined()
    shortcutItem!.click()
    await nextTick()
    expect(mockApi.setShortcutConnection).toHaveBeenCalledWith('rem-1')
  })

  it('validates URL before testing or saving a remote server', async () => {
    const mockApi: Partial<DesktopIpcApi> = {
      getStatus: vi.fn().mockResolvedValue({
        activeConnectionId: 'local',
        selfConnectionId: 'local',
        openConnectionIds: ['local'],
        shortcutConnectionId: 'local',
        connectionState: 'connected' as const,
        localService: { running: true },
        proxyPort: 1234,
        runtimes: {},
      }),
      getConnections: vi.fn().mockResolvedValue([]),
      onStatusChanged: vi.fn().mockReturnValue(() => {}),
    }

    ;(window as any).desktopAPI = mockApi

    const desktop = useDesktopConnection()
    await desktop.refresh()

    const wrapper = mount(ConnectionSettings)

    await nextTick()
    await nextTick()

    const addBtn = wrapper.findAll('button').find((b) => b.text().includes('添加远程服务'))
    expect(addBtn).toBeDefined()
    await addBtn!.trigger('click')

    await nextTick()
    expect(wrapper.text()).toContain('添加远程服务器')

    const saveBtn = wrapper.find('[data-test="btn-save-connection"]')
    expect(saveBtn.exists()).toBe(true)
    await saveBtn.trigger('click')

    await nextTick()
    await nextTick()
    const erroredLabels = wrapper
      .findAll('.el-form-item.is-error .el-form-item__label')
      .map((label) => label.text())
    expect(erroredLabels).toContain('服务器名称')
  })

  it('renders connection popover switcher in UnifiedLeftNav under Electron and disables it in Web mode', async () => {
    const router = createRouter({
      history: createMemoryHistory(),
      routes: [{ path: '/', name: 'home', component: { template: '<div />' } }],
    })
    await router.push('/')
    await router.isReady()

    // Web mode: connect button is disabled
    const webNav = mount(UnifiedLeftNav, {
      props: { activeProjectId: null, activeSessionId: null, width: 248 },
      global: { plugins: [router], stubs: { ProjectTree: true } },
    })
    expect(webNav.find('[data-test="footer-connect-btn"]').attributes('disabled')).toBeDefined()

    // Electron mode: connect button is enabled and lists connections
    const openConnection = vi.fn().mockResolvedValue({
      activeConnectionId: 'rem-1',
      selfConnectionId: 'local',
      openConnectionIds: ['local', 'rem-1'],
      shortcutConnectionId: 'local',
      connectionState: 'connected',
      localService: { running: true, port: 18080 },
      proxyPort: 34567,
      runtimes: {},
    })
    ;(window as any).desktopAPI = {
      getStatus: vi.fn().mockResolvedValue({
        activeConnectionId: 'local',
        selfConnectionId: 'local',
        openConnectionIds: ['local'],
        shortcutConnectionId: 'local',
        connectionState: 'connected',
        localService: { running: true, port: 18080 },
        proxyPort: 34567,
        runtimes: {
          local: { id: 'local', state: 'connected', loaded: true, runningSessions: 1, pendingInteractions: 0 },
          'rem-1': { id: 'rem-1', state: 'idle', loaded: false, runningSessions: 0, pendingInteractions: 0 },
        },
      }),
      getConnections: vi.fn().mockResolvedValue([
        { id: 'local', name: '本地内置服务', type: 'local', createdAt: 1000 },
        { id: 'rem-1', name: '香港研发机', type: 'remote', url: 'http://hk.internal:8080', createdAt: 2000 },
      ]),
      openConnection,
      onStatusChanged: vi.fn().mockReturnValue(() => {}),
    }

    const desktopNav = mount(UnifiedLeftNav, {
      props: { activeProjectId: null, activeSessionId: null, width: 248 },
      global: { plugins: [router], stubs: { ProjectTree: true } },
    })
    await flushPromises()

    const connBtn = desktopNav.find('[data-test="footer-connect-btn"]')
    expect(connBtn.attributes('disabled')).toBeUndefined()
    await connBtn.trigger('click')
    await flushPromises()

    const options = desktopNav.findAll('[data-test="conn-option"]')
    expect(options).toHaveLength(2)
    await options[1].trigger('click')
    expect(openConnection).toHaveBeenCalledWith('rem-1')
  })
})
