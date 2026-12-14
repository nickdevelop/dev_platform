import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { nextTick } from 'vue'
import ElementPlus, { ElMessageBox } from 'element-plus'
import StandaloneTerminalView from '../features/terminal/StandaloneTerminalView.vue'
import ShortcutSettings from '../features/settings/ShortcutSettings.vue'
import QuickAssistantPanel from '../features/chat/quick/QuickAssistantPanel.vue'
import { useProjectTerminalStore } from '../stores/projectTerminal'
import { useTerminalStore } from '../stores/terminal'
import { useQuickAssistantStore } from '../stores/quickAssistant'
import { useChatsStore } from '../stores/chats'
import { useModelsStore } from '../stores/models'

describe('Electron standalone windows & shortcut settings', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.restoreAllMocks()
  })

  afterEach(() => {
    delete (window as any).desktopAPI
  })

  it('forwards projectTerminal openLocalTab to desktopAPI when running in Electron main window', () => {
    const openTerminalTab = vi.fn().mockResolvedValue(undefined)
    ;(window as any).desktopAPI = { openTerminalTab }

    const store = useProjectTerminalStore()
    const id = store.openLocalTab('/workspace/foo', 'FooProject')

    expect(id).toBe('desktop-external')
    expect(openTerminalTab).toHaveBeenCalledWith({
      type: 'local',
      cwd: '/workspace/foo',
      projectName: 'FooProject',
    })
    expect(store.tabs.length).toBe(0)
  })

  it('appends tabs in StandaloneTerminalView and confirms before closing when tabs are running', async () => {
    let appendCb: ((payload: any) => void) | null = null
    let checkCloseCb: (() => void) | null = null
    const respondTerminalClose = vi.fn()

    ;(window as any).desktopAPI = {
      onTerminalTabAppend: vi.fn((cb) => {
        appendCb = cb
        return () => {}
      }),
      onTerminalCheckClose: vi.fn((cb) => {
        checkCloseCb = cb
        return () => {}
      }),
      respondTerminalClose,
    }

    const termStore = useTerminalStore()
    vi.spyOn(termStore, 'loadStatus').mockResolvedValue()
    vi.spyOn(termStore, 'loadServers').mockResolvedValue()

    const wrapper = mount(StandaloneTerminalView, {
      global: {
        plugins: [ElementPlus],
        stubs: {
          XtermView: { template: '<div class="xterm-stub" />' },
        },
      },
    })
    await flushPromises()

    expect(appendCb).not.toBeNull()
    appendCb!({ type: 'local', cwd: '/repo/a', projectName: 'Repo A' })
    appendCb!({ type: 'local', cwd: '/repo/b', projectName: 'Repo B' })
    await nextTick()

    const store = useProjectTerminalStore()
    expect(store.tabs.length).toBe(2)
    expect(store.tabs[0].title).toBe('Repo A')
    expect(store.tabs[1].title).toBe('Repo B #2')

    // Confirm dialog when a tab is running (connecting/connected)
    const confirmSpy = vi.spyOn(ElMessageBox, 'confirm').mockRejectedValue('cancel')
    checkCloseCb!()
    await flushPromises()
    expect(confirmSpy).toHaveBeenCalledTimes(1)
    expect(respondTerminalClose).toHaveBeenLastCalledWith(false)

    // Allow close when user confirms
    confirmSpy.mockResolvedValue('confirm' as any)
    checkCloseCb!()
    await flushPromises()
    expect(respondTerminalClose).toHaveBeenLastCalledWith(true)

    // Allow close immediately when no tabs are running
    store.updateTabStatus(store.tabs[0].id, 'disconnected')
    store.updateTabStatus(store.tabs[1].id, 'disconnected')
    confirmSpy.mockClear()
    checkCloseCb!()
    await flushPromises()
    expect(confirmSpy).not.toHaveBeenCalled()
    expect(respondTerminalClose).toHaveBeenLastCalledWith(true)

    wrapper.unmount()
  })

  it('handles ESC in standalone QuickAssistantPanel: respects open overlays and resets session otherwise', async () => {
    const models = useModelsStore()
    models.services = []
    vi.spyOn(models, 'load').mockResolvedValue()

    const quick = useQuickAssistantStore()
    vi.spyOn(quick, 'beginSession').mockResolvedValue()
    const newChatSpy = vi.spyOn(quick, 'newChat').mockResolvedValue()

    const wrapper = mount(QuickAssistantPanel, {
      props: { standalone: true },
      global: {
        stubs: {
          MessageView: true,
          ChatComposer: true,
        },
      },
    })
    await flushPromises()

    // Close button is hidden in standalone mode
    expect(wrapper.find('[data-test="quick-assistant-close"]').exists()).toBe(false)

    // Press Escape globally (even when input is NOT focused) with no overlay -> starts new chat
    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }))
    await flushPromises()
    expect(newChatSpy).toHaveBeenCalledTimes(1)

    // Add a visible listbox overlay -> Escape does not reset session
    const overlay = document.createElement('div')
    overlay.setAttribute('role', 'listbox')
    overlay.style.display = 'block'
    Object.defineProperty(overlay, 'offsetParent', { value: document.body, configurable: true })
    document.body.appendChild(overlay)

    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }))
    await flushPromises()
    expect(newChatSpy).toHaveBeenCalledTimes(1)

    document.body.removeChild(overlay)
    wrapper.unmount()
  })

  it('allows switching between multiple assistants enabled for quick assistant', async () => {
    const models = useModelsStore()
    models.services = []
    vi.spyOn(models, 'load').mockResolvedValue()

    const chats = useChatsStore()
    chats.groups = [
      { id: 1, name: '助手甲', showInFloat: true, createdAt: '', updatedAt: '' },
      { id: 2, name: '助手乙', showInFloat: true, createdAt: '', updatedAt: '' },
    ] as any

    const quick = useQuickAssistantStore()
    quick.openAssistant(chats.groups[0] as any)
    vi.spyOn(quick, 'beginSession').mockResolvedValue()

    const wrapper = mount(QuickAssistantPanel, {
      props: { standalone: true },
      global: {
        stubs: {
          MessageView: true,
          ChatComposer: true,
        },
      },
    })
    await flushPromises()

    const switcher = wrapper.find('[data-test="quick-assistant-switcher"]')
    expect(switcher.exists()).toBe(true)
    expect(switcher.findAll('option').map((o) => o.text())).toEqual(['助手甲', '助手乙'])

    await switcher.setValue('2')
    await flushPromises()
    expect(quick.currentAssistant?.id).toBe(2)

    wrapper.unmount()
  })

  it('loads, records, saves, and resets global shortcuts in ShortcutSettings', async () => {
    const getShortcuts = vi.fn().mockResolvedValue({ quickAssistant: 'Alt+E', terminal: 'Alt+T' })
    const saveShortcuts = vi.fn().mockResolvedValue({
      ok: true,
      config: { quickAssistant: 'Alt+Q', terminal: 'Alt+T' },
    })
    const resetShortcuts = vi.fn().mockResolvedValue({
      ok: true,
      config: { quickAssistant: 'Alt+E', terminal: 'Alt+T' },
    })

    ;(window as any).desktopAPI = {
      getShortcuts,
      saveShortcuts,
      resetShortcuts,
    }

    const wrapper = mount(ShortcutSettings, {
      global: { plugins: [ElementPlus] },
    })
    await flushPromises()

    expect(getShortcuts).toHaveBeenCalledTimes(1)
    const qaInput = wrapper.find('[data-test="shortcut-input-quick-assistant"]')
    expect((qaInput.element as HTMLInputElement).value).toBe('Alt+E')

    await qaInput.trigger('focus')
    await qaInput.trigger('keydown', { key: 'q', altKey: true })
    expect((qaInput.element as HTMLInputElement).value).toBe('Alt+Q')

    await wrapper.find('[data-test="shortcut-save-btn"]').trigger('click')
    await flushPromises()
    expect(saveShortcuts).toHaveBeenCalledWith({ quickAssistant: 'Alt+Q', terminal: 'Alt+T' })

    await wrapper.find('[data-test="shortcut-reset-btn"]').trigger('click')
    await flushPromises()
    expect(resetShortcuts).toHaveBeenCalledTimes(1)
    expect((qaInput.element as HTMLInputElement).value).toBe('Alt+E')

    wrapper.unmount()
  })
})
