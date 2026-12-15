import { contextBridge, ipcRenderer } from 'electron'
import { ShellIpcApi, ShellState } from '../shared/types'

const api: ShellIpcApi = {
  getState: () => ipcRenderer.invoke('shell:get-state'),
  onStateChanged: (callback) => {
    const subscription = (_event: Electron.IpcRendererEvent, state: ShellState) => callback(state)
    ipcRenderer.on('shell:state-changed', subscription)
    return () => {
      ipcRenderer.removeListener('shell:state-changed', subscription)
    }
  },
  activateConnection: (id: string) => ipcRenderer.invoke('shell:activate-connection', id),
  closeConnection: (id: string) => ipcRenderer.invoke('shell:close-connection', id),
  showTabContextMenu: (id: string) => ipcRenderer.invoke('shell:show-tab-context-menu', id),
  showAddConnectionMenu: () => ipcRenderer.invoke('shell:show-add-connection-menu'),
}

contextBridge.exposeInMainWorld('shellAPI', api)
