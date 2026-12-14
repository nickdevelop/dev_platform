import { app, BrowserWindow, globalShortcut, Menu, nativeImage, Tray } from 'electron'
import * as path from 'node:path'
import { getAppIconPath } from './icon'
import { registerWindowShortcuts } from './shortcuts'
import { OpenTerminalTabPayload, SaveShortcutsResult, ShortcutConfig } from '../shared/types'

export class WindowManager {
  private mainWindow: BrowserWindow | null = null
  private quickAssistantWindow: BrowserWindow | null = null
  private terminalWindow: BrowserWindow | null = null
  private tray: Tray | null = null
  private proxyPort = 0
  private isQuitting = false
  private forceClosingTerminal = false
  private terminalLoaded = false
  private pendingTerminalPayloads: OpenTerminalTabPayload[] = []
  private onQuitRequested: () => void

  constructor(onQuitRequested: () => void) {
    this.onQuitRequested = onQuitRequested
  }

  public setProxyPort(port: number): void {
    this.proxyPort = port
  }

  public getMainWindow(): BrowserWindow | null {
    return this.mainWindow && !this.mainWindow.isDestroyed() ? this.mainWindow : null
  }

  public getAllWindows(): BrowserWindow[] {
    return [this.mainWindow, this.quickAssistantWindow, this.terminalWindow].filter(
      (w): w is BrowserWindow => Boolean(w && !w.isDestroyed()),
    )
  }

  public setQuitting(quitting: boolean): void {
    this.isQuitting = quitting
  }

  public initTray(): void {
    if (this.tray) return
    const iconPath = getAppIconPath()
    const icon = iconPath ? nativeImage.createFromPath(iconPath) : nativeImage.createEmpty()
    this.tray = new Tray(icon)
    this.tray.setToolTip('AI-Dev-Platform')

    const contextMenu = Menu.buildFromTemplate([
      {
        label: '显示主窗口',
        click: () => {
          void this.showMainWindow()
        },
      },
      {
        label: '快捷助手',
        click: () => {
          void this.toggleQuickAssistantWindow()
        },
      },
      {
        label: '打开终端',
        click: () => {
          void this.openTerminalWindow()
        },
      },
      { type: 'separator' },
      {
        label: '退出应用',
        click: () => {
          this.isQuitting = true
          this.onQuitRequested()
        },
      },
    ])

    this.tray.setContextMenu(contextMenu)
    this.tray.on('click', () => {
      void this.showMainWindow()
    })
  }

  public async createMainWindow(): Promise<BrowserWindow> {
    if (this.mainWindow && !this.mainWindow.isDestroyed()) {
      return this.mainWindow
    }

    const iconPath = getAppIconPath()
    const win = new BrowserWindow({
      width: 1280,
      height: 800,
      minWidth: 1024,
      minHeight: 650,
      title: 'AI-Dev-Platform',
      ...(iconPath ? { icon: iconPath } : {}),
      autoHideMenuBar: true,
      webPreferences: {
        preload: path.join(__dirname, '../preload/index.js'),
        nodeIntegration: false,
        contextIsolation: true,
        sandbox: false,
      },
    })

    win.removeMenu()
    registerWindowShortcuts(win)

    win.on('close', (e) => {
      if (!this.isQuitting) {
        e.preventDefault()
        win.hide()
      }
    })

    win.on('closed', () => {
      this.mainWindow = null
    })

    this.mainWindow = win
    await win.loadURL(`http://127.0.0.1:${this.proxyPort}`)
    return win
  }

  public async showMainWindow(): Promise<void> {
    const win = this.getMainWindow()
    if (!win) {
      await this.createMainWindow()
      return
    }
    if (win.isMinimized()) win.restore()
    win.show()
    win.focus()
  }

  /**
   * Switch behavior for Quick Assistant:
   * - Not created: create & focus
   * - Hidden or unfocused (covered): show & focus
   * - Visible & focused: hide (keep state, do not destroy)
   * Closing via window 'X' destroys the window completely.
   */
  public async toggleQuickAssistantWindow(): Promise<void> {
    const win = this.quickAssistantWindow && !this.quickAssistantWindow.isDestroyed()
      ? this.quickAssistantWindow
      : null

    if (win) {
      if (win.isVisible() && win.isFocused()) {
        win.hide()
      } else {
        if (win.isMinimized()) win.restore()
        win.show()
        win.focus()
      }
      return
    }

    const iconPath = getAppIconPath()
    const newWin = new BrowserWindow({
      width: 480,
      height: 640,
      minWidth: 380,
      minHeight: 480,
      title: '快捷助手',
      ...(iconPath ? { icon: iconPath } : {}),
      autoHideMenuBar: true,
      webPreferences: {
        preload: path.join(__dirname, '../preload/index.js'),
        nodeIntegration: false,
        contextIsolation: true,
        sandbox: false,
      },
    })

    newWin.removeMenu()
    registerWindowShortcuts(newWin)

    newWin.on('closed', () => {
      this.quickAssistantWindow = null
    })

    this.quickAssistantWindow = newWin
    await newWin.loadURL(`http://127.0.0.1:${this.proxyPort}/standalone/assistant`)
  }

  /**
   * Terminal window behavior:
   * - Pop-up / bring to front only, never hide on shortcut.
   * - If already visible & focused and no payload is passed, do nothing.
   * - If payload is passed, append a new tab to the terminal window.
   */
  public async openTerminalWindow(payload?: OpenTerminalTabPayload): Promise<void> {
    const win = this.terminalWindow && !this.terminalWindow.isDestroyed()
      ? this.terminalWindow
      : null

    if (win) {
      if (!payload && win.isVisible() && win.isFocused()) {
        return
      }
      if (win.isMinimized()) win.restore()
      win.show()
      win.focus()

      if (payload) {
        if (this.terminalLoaded) {
          win.webContents.send('desktop:terminal-tab-append', payload)
        } else {
          this.pendingTerminalPayloads.push(payload)
        }
      }
      return
    }

    const iconPath = getAppIconPath()
    this.terminalLoaded = false
    this.forceClosingTerminal = false
    if (payload) {
      this.pendingTerminalPayloads.push(payload)
    }

    const newWin = new BrowserWindow({
      width: 960,
      height: 600,
      minWidth: 640,
      minHeight: 400,
      maximizable: true,
      title: '终端',
      ...(iconPath ? { icon: iconPath } : {}),
      autoHideMenuBar: true,
      webPreferences: {
        preload: path.join(__dirname, '../preload/index.js'),
        nodeIntegration: false,
        contextIsolation: true,
        sandbox: false,
      },
    })

    newWin.removeMenu()
    registerWindowShortcuts(newWin)

    newWin.webContents.on('did-finish-load', () => {
      this.terminalLoaded = true
      while (this.pendingTerminalPayloads.length > 0) {
        const nextPayload = this.pendingTerminalPayloads.shift()
        if (nextPayload && !newWin.isDestroyed()) {
          newWin.webContents.send('desktop:terminal-tab-append', nextPayload)
        }
      }
    })

    newWin.on('close', (e) => {
      if (this.isQuitting || this.forceClosingTerminal || !this.terminalLoaded) {
        return
      }
      e.preventDefault()
      newWin.webContents.send('desktop:terminal-check-close')
    })

    newWin.on('closed', () => {
      this.terminalWindow = null
      this.terminalLoaded = false
      this.forceClosingTerminal = false
      this.pendingTerminalPayloads = []
    })

    this.terminalWindow = newWin
    await newWin.loadURL(`http://127.0.0.1:${this.proxyPort}/standalone/terminal`)
  }

  public respondTerminalClose(allowClose: boolean): void {
    const win = this.terminalWindow && !this.terminalWindow.isDestroyed()
      ? this.terminalWindow
      : null
    if (!win) return

    if (allowClose) {
      this.forceClosingTerminal = true
      win.close()
    }
  }

  public registerGlobalShortcuts(config: ShortcutConfig): SaveShortcutsResult {
    globalShortcut.unregisterAll()
    const errors: Partial<Record<keyof ShortcutConfig, string>> = {}

    const qaKey = (config.quickAssistant || '').trim()
    const termKey = (config.terminal || '').trim()

    if (qaKey) {
      try {
        const ok = globalShortcut.register(qaKey, () => {
          void this.toggleQuickAssistantWindow()
        })
        if (!ok) {
          errors.quickAssistant = `快捷键 ${qaKey} 注册失败，可能已被其他程序占用`
        }
      } catch (e: any) {
        errors.quickAssistant = e?.message || `快捷键 ${qaKey} 格式无效`
      }
    }

    if (termKey) {
      if (qaKey && termKey.toLowerCase() === qaKey.toLowerCase()) {
        errors.terminal = `快捷键 ${termKey} 与快捷助手冲突`
      } else {
        try {
          const ok = globalShortcut.register(termKey, () => {
            void this.openTerminalWindow()
          })
          if (!ok) {
            errors.terminal = `快捷键 ${termKey} 注册失败，可能已被其他程序占用`
          }
        } catch (e: any) {
          errors.terminal = e?.message || `快捷键 ${termKey} 格式无效`
        }
      }
    }

    return {
      ok: Object.keys(errors).length === 0,
      config: { quickAssistant: qaKey, terminal: termKey },
      ...(Object.keys(errors).length > 0 ? { errors } : {}),
    }
  }

  public cleanup(): void {
    this.isQuitting = true
    try {
      globalShortcut.unregisterAll()
    } catch {}

    if (this.tray) {
      this.tray.destroy()
      this.tray = null
    }

    for (const win of this.getAllWindows()) {
      win.destroy()
    }
    this.mainWindow = null
    this.quickAssistantWindow = null
    this.terminalWindow = null
  }
}
