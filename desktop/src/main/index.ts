import { app, BrowserWindow, ipcMain, dialog, Menu } from 'electron'
import * as http from 'node:http'
import * as https from 'node:https'
import * as url from 'node:url'
import { LocalServiceManager } from './service-manager'
import { ConnectionStore } from './connection-store'
import { ShortcutStore } from './shortcut-store'
import { DesktopProxy } from './proxy'
import { WindowManager } from './window-manager'
import { DesktopStatus, OpenTerminalTabPayload, ShortcutConfig, TestConnectionResult } from '../shared/types'

let serviceManager: LocalServiceManager
let connectionStore: ConnectionStore
let shortcutStore: ShortcutStore
let proxy: DesktopProxy
let windowManager: WindowManager

const isSingleInstance = app.requestSingleInstanceLock()
if (!isSingleInstance) {
  app.quit()
  process.exit(0)
}

app.on('second-instance', () => {
  if (windowManager) {
    void windowManager.showMainWindow()
  }
})

function broadcastStatus(status: DesktopStatus) {
  if (!windowManager) return
  for (const win of windowManager.getAllWindows()) {
    win.webContents.send('desktop:status-changed', status)
  }
}

function getDesktopStatus(): DesktopStatus {
  const activeConn = connectionStore.getActiveConnection()
  const localStatus = serviceManager.getStatus()
  const proxyPort = proxy ? proxy.getPort() : 0

  let connectionState: DesktopStatus['connectionState'] = 'connected'
  let statusMessage: string | undefined = undefined

  if (activeConn.type === 'local') {
    if (!localStatus.running) {
      connectionState = localStatus.error ? 'error' : 'connecting'
      statusMessage = localStatus.error || '正在启动本地服务...'
    }
  }

  return {
    activeConnectionId: activeConn.id,
    connectionState,
    statusMessage,
    localService: localStatus,
    proxyPort,
  }
}

async function testTargetHealth(targetUrl: string, _token?: string, allowInsecureTls?: boolean): Promise<TestConnectionResult> {
  const startTime = Date.now()
  try {
    const parsed = new url.URL(targetUrl)
    const isHttps = parsed.protocol === 'https:'
    const port = parsed.port ? parseInt(parsed.port, 10) : (isHttps ? 443 : 80)
    const client = isHttps ? https : http

    const basePath = parsed.pathname.replace(/\/+$/, '')
    const healthPath = (basePath ? basePath : '') + '/api/health'

    return new Promise<TestConnectionResult>((resolve) => {
      const req = client.request(
        {
          host: parsed.hostname,
          port,
          path: healthPath,
          method: 'GET',
          headers: { Host: `${parsed.hostname}:${port}` },
          rejectUnauthorized: !allowInsecureTls,
        },
        (res) => {
          let body = ''
          res.on('data', (chunk) => (body += chunk))
          res.on('end', () => {
            const latencyMs = Date.now() - startTime
            if (res.statusCode === 200) {
              let version = 'unknown'
              try {
                const parsedBody = JSON.parse(body)
                if (parsedBody.version) version = parsedBody.version
              } catch {}
              resolve({ ok: true, status: 200, latencyMs, version })
            } else {
              resolve({
                ok: false,
                status: res.statusCode,
                message: `HTTP ${res.statusCode}`,
                latencyMs,
              })
            }
          })
        },
      )

      req.on('error', (err) => {
        resolve({
          ok: false,
          message: err.message,
          latencyMs: Date.now() - startTime,
        })
      })

      req.setTimeout(5000, () => {
        req.destroy()
        resolve({
          ok: false,
          message: '连接超时（5秒）',
          latencyMs: Date.now() - startTime,
        })
      })

      req.end()
    })
  } catch (e: any) {
    return { ok: false, message: e.message, latencyMs: 0 }
  }
}

function registerIpcHandlers() {
  ipcMain.handle('desktop:get-connections', () => {
    return connectionStore.getConnections()
  })

  ipcMain.handle('desktop:save-connection', (_event, connection) => {
    const saved = connectionStore.saveConnection(connection)
    broadcastStatus(getDesktopStatus())
    return saved
  })

  ipcMain.handle('desktop:remove-connection', (_event, id) => {
    const ok = connectionStore.removeConnection(id)
    broadcastStatus(getDesktopStatus())
    return ok
  })

  ipcMain.handle('desktop:switch-connection', async (_event, id) => {
    connectionStore.setActiveId(id)
    // Cut piped robustness: any SSE stream or WebSocket tunnel established
    // against the previous target keeps delivering old-environment frames;
    // destroy them so clients self-heal and re-subscribe to the new backend.
    proxy.closeAllConnections()
    const active = connectionStore.getActiveConnection()

    if (active.type === 'local') {
      try {
        await serviceManager.start()
      } catch (e: any) {
        console.error('[Main] Failed to start local service on switch:', e.message)
      }
    } else {
      try {
        await serviceManager.stop()
      } catch (e: any) {
        console.error('[Main] Failed to stop local service on switch:', e.message)
      }
    }

    const status = getDesktopStatus()
    broadcastStatus(status)
    return status
  })

  ipcMain.handle('desktop:get-status', () => {
    return getDesktopStatus()
  })

  ipcMain.handle('desktop:test-connection', (_event, testUrl, token, allowInsecureTls) => {
    return testTargetHealth(testUrl, token, allowInsecureTls)
  })

  ipcMain.handle('desktop:open-directory-dialog', async (_event, defaultPath) => {
    const mainWin = windowManager?.getMainWindow()
    if (!mainWin) return null
    const result = await dialog.showOpenDialog(mainWin, {
      title: '选择工作区目录',
      defaultPath: defaultPath || undefined,
      properties: ['openDirectory', 'createDirectory'],
    })
    if (result.canceled || result.filePaths.length === 0) {
      return null
    }
    return result.filePaths[0]
  })

  ipcMain.handle('desktop:get-shortcuts', () => {
    return shortcutStore.getShortcuts()
  })

  ipcMain.handle('desktop:save-shortcuts', (_event, config: ShortcutConfig) => {
    const result = windowManager.registerGlobalShortcuts(config)
    if (result.ok) {
      shortcutStore.saveShortcuts(result.config)
    } else {
      // Restore previously valid shortcuts if registration failed
      windowManager.registerGlobalShortcuts(shortcutStore.getShortcuts())
    }
    return result
  })

  ipcMain.handle('desktop:reset-shortcuts', () => {
    const defaults = shortcutStore.resetShortcuts()
    return windowManager.registerGlobalShortcuts(defaults)
  })

  ipcMain.handle('desktop:open-quick-assistant', async () => {
    await windowManager.toggleQuickAssistantWindow()
  })

  ipcMain.handle('desktop:open-terminal-tab', async (_event, payload: OpenTerminalTabPayload) => {
    await windowManager.openTerminalWindow(payload)
  })

  ipcMain.on('desktop:respond-terminal-close', (_event, allowClose: boolean) => {
    windowManager.respondTerminalClose(allowClose)
  })
}

async function init() {
  await app.whenReady()
  Menu.setApplicationMenu(null)

  connectionStore = new ConnectionStore()
  shortcutStore = new ShortcutStore()
  serviceManager = new LocalServiceManager()
  windowManager = new WindowManager(() => {
    app.quit()
  })

  serviceManager.onStatusChange((_status) => {
    broadcastStatus(getDesktopStatus())
  })

  proxy = new DesktopProxy(connectionStore, serviceManager)

  const active = connectionStore.getActiveConnection()
  if (active.type === 'local') {
    try {
      await serviceManager.start()
    } catch (err: any) {
      console.error('[Main] Local service auto-start warning:', err.message)
    }
  }

  const proxyPort = await proxy.start()
  windowManager.setProxyPort(proxyPort)
  registerIpcHandlers()
  windowManager.initTray()
  windowManager.registerGlobalShortcuts(shortcutStore.getShortcuts())
  await windowManager.createMainWindow()

  app.on('activate', async () => {
    await windowManager.showMainWindow()
  })
}

app.on('window-all-closed', () => {
  // Keep application alive in system tray until explicitly quit
})

let isShuttingDown = false
app.on('before-quit', async (e) => {
  if (isShuttingDown) return
  isShuttingDown = true
  e.preventDefault()

  try {
    if (windowManager) {
      windowManager.cleanup()
    }
    if (serviceManager) {
      await serviceManager.stop()
    }
    if (proxy) {
      await proxy.stop()
    }
  } catch (err) {
    console.error('[Main] Shutdown error:', err)
  } finally {
    app.exit(0)
  }
})

init().catch((err) => {
  console.error('[Main] Application failed to initialize:', err)
  app.exit(1)
})
