import { describe, it, before, after } from 'node:test'
import * as assert from 'node:assert'
import * as fs from 'node:fs'
import * as path from 'node:path'
import Module from 'node:module'

let nextWebContentsId = 100

class FakeWebContents {
  public id: number = nextWebContentsId++
  private listeners = new Map<string, Array<(...args: any[]) => void>>()
  private destroyed = false
  public loadedUrls: string[] = []
  public sentMessages: Array<{ channel: string; args: any[] }> = []
  public focused = false
  public reloaded = 0

  on(event: string, cb: (...args: any[]) => void) {
    const list = this.listeners.get(event) || []
    list.push(cb)
    this.listeners.set(event, list)
  }

  once(event: string, cb: (...args: any[]) => void) {
    const wrapper = (...args: any[]) => {
      this.off(event, wrapper)
      cb(...args)
    }
    this.on(event, wrapper)
  }

  off(event: string, cb: (...args: any[]) => void) {
    const list = this.listeners.get(event) || []
    this.listeners.set(event, list.filter((x) => x !== cb))
  }

  emit(event: string, ...args: any[]) {
    for (const cb of [...(this.listeners.get(event) || [])]) {
      cb(...args)
    }
  }

  isDestroyed() {
    return this.destroyed
  }

  async loadURL(targetUrl: string) {
    this.loadedUrls.push(targetUrl)
  }

  getURL() {
    return this.loadedUrls[this.loadedUrls.length - 1] || ''
  }

  send(channel: string, ...args: any[]) {
    this.sentMessages.push({ channel, args })
  }

  focus() {
    this.focused = true
  }

  reload() {
    this.reloaded++
  }

  reloadIgnoringCache() {}
  toggleDevTools() {}

  close() {
    if (!this.destroyed) {
      this.destroyed = true
      this.emit('destroyed')
    }
  }
}

class FakeBrowserWindow {
  public options: any
  public webContents = new FakeWebContents()
  public contentView = {
    children: [] as any[],
    addChildView: (view: any) => {
      if (!this.contentView.children.includes(view)) {
        this.contentView.children.push(view)
      }
    },
    removeChildView: (view: any) => {
      this.contentView.children = this.contentView.children.filter((v) => v !== view)
    },
  }
  private listeners = new Map<string, Array<(...args: any[]) => void>>()
  private destroyed = false
  private visible = true
  private focused = true
  public loadedFiles: string[] = []
  public closedCount = 0

  constructor(options: any) {
    this.options = options
  }

  on(event: string, cb: (...args: any[]) => void) {
    const list = this.listeners.get(event) || []
    list.push(cb)
    this.listeners.set(event, list)
  }

  emit(event: string, ...args: any[]) {
    for (const cb of [...(this.listeners.get(event) || [])]) {
      cb(...args)
    }
  }

  removeMenu() {}
  getContentSize(): [number, number] {
    return [1280, 800]
  }
  isDestroyed() { return this.destroyed }
  isVisible() { return this.visible }
  isFocused() { return this.focused }
  isMinimized() { return false }
  restore() {}
  show() { this.visible = true }
  hide() { this.visible = false }
  focus() { this.focused = true }

  async loadFile(filePath: string) {
    this.loadedFiles.push(filePath)
  }

  async loadURL(targetUrl: string) {
    await this.webContents.loadURL(targetUrl)
    this.webContents.emit('did-finish-load')
  }

  close() {
    this.closedCount++
    let prevented = false
    this.emit('close', { preventDefault: () => { prevented = true } })
    if (!prevented) {
      this.destroy()
    }
  }

  destroy() {
    if (!this.destroyed) {
      this.destroyed = true
      this.webContents.close()
      this.emit('closed')
    }
  }
}

class FakeWebContentsView {
  public options: any
  public webContents = new FakeWebContents()
  public visible = true
  public bounds: any = null

  constructor(options: any) {
    this.options = options
  }

  setVisible(v: boolean) {
    this.visible = v
  }

  setBounds(b: any) {
    this.bounds = b
  }
}

describe('WindowManager multi-connection pool', () => {
  const originalLoad = (Module as any)._load
  let WindowManager: typeof import('../src/main/window-manager').WindowManager
  let TOP_BAR_HEIGHT: number
  let getPartitionForConnection: typeof import('../src/main/window-manager').getPartitionForConnection

  before(async () => {
    const fakeElectron = {
      BrowserWindow: FakeBrowserWindow,
      WebContentsView: FakeWebContentsView,
      globalShortcut: {
        unregisterAll: () => {},
        register: () => true,
      },
      Menu: {
        buildFromTemplate: () => ({}),
      },
      Tray: class {
        setToolTip() {}
        setContextMenu() {}
        on() {}
        destroy() {}
      },
      nativeImage: {
        createFromPath: () => ({}),
        createEmpty: () => ({}),
      },
    }

    ;(Module as any)._load = function (request: string, parent: any, isMain: boolean) {
      if (request === 'electron') {
        return fakeElectron
      }
      return originalLoad.call(this, request, parent, isMain)
    }

    const mod = await import('../src/main/window-manager')
    WindowManager = mod.WindowManager
    TOP_BAR_HEIGHT = mod.TOP_BAR_HEIGHT
    getPartitionForConnection = mod.getPartitionForConnection
  })

  after(() => {
    ;(Module as any)._load = originalLoad
  })

  it('ships shell.html asset and compiles shell preload', () => {
    const shellHtmlPath = path.resolve(__dirname, '../../assets/shell.html')
    assert.ok(fs.existsSync(shellHtmlPath), 'desktop/assets/shell.html should exist')
    const html = fs.readFileSync(shellHtmlPath, 'utf-8')
    assert.ok(html.includes('shellAPI'))
  })

  it('creates isolated WebContentsViews per connection, layouts below 36px bar, and toggles visibility without reload', async () => {
    const wm = new WindowManager({
      onQuitRequested: () => {},
      onOpenShortcutQuickAssistant: () => {},
      onOpenShortcutTerminal: () => {},
    })

    const viewLocal = (await wm.activateConnectionView('local', 30001)) as unknown as FakeWebContentsView
    assert.strictEqual(viewLocal.options.webPreferences.partition, getPartitionForConnection('local'))
    assert.deepStrictEqual(viewLocal.bounds, { x: 0, y: TOP_BAR_HEIGHT, width: 1280, height: 800 - TOP_BAR_HEIGHT })
    assert.strictEqual(viewLocal.visible, true)
    assert.deepStrictEqual(viewLocal.webContents.loadedUrls, ['http://127.0.0.1:30001'])
    assert.strictEqual(wm.getConnectionIdBySender(viewLocal.webContents.id), 'local')

    const viewRemote = (await wm.activateConnectionView('rem-1', 30002)) as unknown as FakeWebContentsView
    assert.strictEqual(viewRemote.options.webPreferences.partition, 'persist:conn_rem-1')
    assert.strictEqual(viewLocal.visible, false)
    assert.strictEqual(viewRemote.visible, true)
    assert.strictEqual(wm.getConnectionIdBySender(viewRemote.webContents.id), 'rem-1')

    // Switching back reuses existing WebContentsView without reloading URL
    const reusedLocal = (await wm.activateConnectionView('local', 30001)) as unknown as FakeWebContentsView
    assert.strictEqual(reusedLocal, viewLocal)
    assert.strictEqual(viewLocal.visible, true)
    assert.strictEqual(viewRemote.visible, false)
    assert.strictEqual(viewLocal.webContents.loadedUrls.length, 1)

    // Navigation check respects /login guard
    viewLocal.webContents.loadedUrls.push('http://127.0.0.1:30001/login')
    const loginNavRes = await wm.navigateActiveViewToConnections()
    assert.deepStrictEqual(loginNavRes, { navigated: false, reason: 'login' })

    viewLocal.webContents.loadedUrls.push('http://127.0.0.1:30001/')
    const okNavRes = await wm.navigateActiveViewToConnections()
    assert.deepStrictEqual(okNavRes, { navigated: true })
    assert.ok(viewLocal.webContents.sentMessages.some((m) => m.channel === 'desktop:navigate' && m.args[0] === '/settings/connections'))

    wm.closeConnectionView('rem-1')
    assert.strictEqual(wm.isConnectionViewLoaded('rem-1'), false)
    assert.strictEqual(wm.getConnectionIdBySender(viewRemote.webContents.id), null)
    assert.strictEqual(wm.isConnectionViewLoaded('local'), true)

    wm.cleanup()
  })

  it('isolates per-connection terminal windows and quick assistant partitions', async () => {
    const wm = new WindowManager({
      onQuitRequested: () => {},
      onOpenShortcutQuickAssistant: () => {},
      onOpenShortcutTerminal: () => {},
    })

    await wm.openTerminalWindow('local', '本地内置服务', 40001, { type: 'local', cwd: '/repo/a' })
    await wm.openTerminalWindow('rem-1', '远程服务器', 40002, { type: 'local', cwd: '/repo/b' })

    const entries = wm.getAllWebContentsWithConnId()
    const localTerm = entries.find((e) => e.connId === 'local')?.webContents as unknown as FakeWebContents
    const remTerm = entries.find((e) => e.connId === 'rem-1')?.webContents as unknown as FakeWebContents
    assert.ok(localTerm && remTerm)
    assert.notStrictEqual(localTerm.id, remTerm.id)
    assert.ok(localTerm.sentMessages.some((m) => m.channel === 'desktop:terminal-tab-append' && m.args[0].cwd === '/repo/a'))
    assert.ok(remTerm.sentMessages.some((m) => m.channel === 'desktop:terminal-tab-append' && m.args[0].cwd === '/repo/b'))

    // Close response targets only the matching senderId
    wm.respondTerminalClose(remTerm.id, true)
    assert.strictEqual(remTerm.isDestroyed(), true)
    assert.strictEqual(localTerm.isDestroyed(), false)

    // Quick Assistant binds to shortcut connection partition and resets cleanly
    await wm.toggleQuickAssistantWindow('rem-1', '远程服务器', 40002)
    assert.strictEqual(wm.getQuickAssistantConnId(), 'rem-1')
    wm.resetQuickAssistantWindow()
    assert.strictEqual(wm.hasQuickAssistantWindow(), false)

    wm.cleanup()
  })

  it('dynamically toggles top bar height between 0 and 36px and relayouts active view', async () => {
    const wm = new WindowManager({
      onQuitRequested: () => {},
      onOpenShortcutQuickAssistant: () => {},
      onOpenShortcutTerminal: () => {},
    })

    wm.setTopBarVisible(false)
    assert.strictEqual(wm.getTopBarHeight(), 0)

    const viewLocal = (await wm.activateConnectionView('local', 30001)) as unknown as FakeWebContentsView
    assert.deepStrictEqual(viewLocal.bounds, { x: 0, y: 0, width: 1280, height: 800 })

    wm.setTopBarVisible(true)
    assert.strictEqual(wm.getTopBarHeight(), TOP_BAR_HEIGHT)
    assert.deepStrictEqual(viewLocal.bounds, { x: 0, y: TOP_BAR_HEIGHT, width: 1280, height: 800 - TOP_BAR_HEIGHT })

    wm.setTopBarVisible(false)
    assert.strictEqual(wm.getTopBarHeight(), 0)
    assert.deepStrictEqual(viewLocal.bounds, { x: 0, y: 0, width: 1280, height: 800 })

    const shellHtmlPath = path.resolve(__dirname, '../../assets/shell.html')
    const html = fs.readFileSync(shellHtmlPath, 'utf-8')
    assert.ok(html.includes('is-hidden'))
    assert.ok(html.includes('openIds.length <= 1'))

    wm.cleanup()
  })
})
