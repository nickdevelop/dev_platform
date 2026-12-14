<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { ElMessageBox } from 'element-plus'
import { useProjectTerminalStore, type TerminalTab } from '../../stores/projectTerminal'
import { useTerminalStore } from '../../stores/terminal'
import type { OpenTerminalTabPayload } from '../../shared/desktop'
import WorkbenchTabStrip from '../../shared/components/WorkbenchTabStrip.vue'
import XtermView from './XtermView.vue'

const store = useProjectTerminalStore()
const terminalStore = useTerminalStore()
const openMenu = ref(false)
let defaultTabTimer: ReturnType<typeof setTimeout> | null = null
let removeAppendListener: (() => void) | null = null
let removeCloseCheckListener: (() => void) | null = null
let checkingClose = false

const activeWindow = computed(() => store.mainWindow ?? store.windows[0] ?? null)
const tabs = computed(() => {
  const win = activeWindow.value
  if (!win) return store.tabs
  return store.tabs.filter((t) => t.windowId === win.id)
})
const activeTabId = computed(() => activeWindow.value?.activeTabId ?? '')

function appendTabFromPayload(payload: OpenTerminalTabPayload) {
  if (defaultTabTimer) {
    clearTimeout(defaultTabTimer)
    defaultTabTimer = null
  }
  if (payload.type === 'server' && payload.serverId) {
    store.openServerTab(payload.serverId, payload.serverName)
  } else {
    store.openLocalTab(payload.cwd, payload.projectName)
  }
}

async function handleCheckClose() {
  if (checkingClose) return
  const hasRunning = store.tabs.some((t) => t.status === 'connected' || t.status === 'connecting')
  if (!hasRunning) {
    window.desktopAPI?.respondTerminalClose?.(true)
    return
  }

  checkingClose = true
  try {
    await ElMessageBox.confirm(
      '当前终端仍有正在运行的会话，关闭窗口将终止这些进程，确定要关闭吗？',
      '确认关闭终端',
      {
        type: 'warning',
        confirmButtonText: '确定关闭',
        cancelButtonText: '取消',
      },
    )
    window.desktopAPI?.respondTerminalClose?.(true)
  } catch {
    window.desktopAPI?.respondTerminalClose?.(false)
  } finally {
    checkingClose = false
  }
}

function onGlobalPointerDown(e: PointerEvent) {
  const target = e.target as HTMLElement | null
  if (!target?.closest('.new-tab-menu') && !target?.closest('.new-tab-btn')) {
    openMenu.value = false
  }
}

function toggleNewTabMenu() {
  openMenu.value = !openMenu.value
  if (openMenu.value) {
    void terminalStore.loadServers()
  }
}

function createLocalTab() {
  openMenu.value = false
  store.openLocalTab()
}

function createServerTab(serverId: number, serverName: string) {
  openMenu.value = false
  store.openServerTab(serverId, serverName)
}

function onAuxClick(tab: TerminalTab, e: MouseEvent) {
  if (e.button !== 1) return
  store.closeTab(tab.id)
}

onMounted(async () => {
  window.addEventListener('pointerdown', onGlobalPointerDown)
  await Promise.all([terminalStore.loadStatus(), terminalStore.loadServers()])

  if (window.desktopAPI?.onTerminalTabAppend) {
    removeAppendListener = window.desktopAPI.onTerminalTabAppend(appendTabFromPayload)
  }
  if (window.desktopAPI?.onTerminalCheckClose) {
    removeCloseCheckListener = window.desktopAPI.onTerminalCheckClose(() => {
      void handleCheckClose()
    })
  }

  defaultTabTimer = setTimeout(() => {
    if (store.tabs.length === 0) {
      store.openLocalTab()
    }
  }, 80)
})

onBeforeUnmount(() => {
  window.removeEventListener('pointerdown', onGlobalPointerDown)
  if (defaultTabTimer) clearTimeout(defaultTabTimer)
  removeAppendListener?.()
  removeCloseCheckListener?.()
})
</script>

<template>
  <div
    class="w-screen h-screen flex flex-col bg-surface text-platform-text overflow-hidden select-none"
    data-test="standalone-terminal-view"
  >
    <!-- Session-style VS Code Card Tabs -->
    <div class="standalone-terminal-tabs shrink-0 relative z-20">
      <WorkbenchTabStrip aria-label="终端标签页" :active-key="activeTabId">
        <div
          v-for="tab in tabs"
          :key="tab.id"
          class="wb-tab"
          :class="{ active: tab.id === activeTabId }"
          role="tab"
          :aria-selected="tab.id === activeTabId"
          :title="tab.cwd ? `${tab.title} (${tab.cwd})` : tab.title"
          data-test="standalone-tab-item"
          @auxclick="onAuxClick(tab, $event)"
          @mousedown.middle.prevent
        >
          <button
            type="button"
            class="wb-tab-select"
            @click="activeWindow && store.setActiveTab(activeWindow.id, tab.id)"
          >
            <span
              class="status-dot-sm shrink-0"
              :class="{
                'bg-emerald-500': tab.status === 'connected',
                'status-dot-sm--warning': tab.status === 'connecting',
                'status-dot-sm--danger': tab.status === 'error',
                'status-dot-sm--muted': tab.status === 'disconnected',
              }"
            />
            <span class="wb-tab-label">{{ tab.title }}</span>
          </button>
          <button
            type="button"
            class="wb-tab-close"
            title="关闭标签"
            aria-label="关闭标签"
            data-test="standalone-close-tab-btn"
            @click.stop="store.closeTab(tab.id)"
          >
            <svg viewBox="0 0 16 16" width="10" height="10" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round">
              <line x1="3" y1="3" x2="13" y2="13" />
              <line x1="13" y1="3" x2="3" y2="13" />
            </svg>
          </button>
        </div>

        <template #trailing>
          <div class="relative inline-flex items-center shrink-0">
            <button
              type="button"
              class="wb-tab-action-btn new-tab-btn"
              title="新建终端连接"
              aria-label="新建终端连接"
              data-test="standalone-new-tab-btn"
              @click.stop="toggleNewTabMenu"
            >
              <svg viewBox="0 0 16 16" width="12" height="12" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round">
                <line x1="8" y1="3" x2="8" y2="13" />
                <line x1="3" y1="8" x2="13" y2="8" />
              </svg>
            </button>

            <div
              v-if="openMenu"
              class="new-tab-menu absolute right-0 top-full mt-1.5 w-60 bg-[#1a1b20] border border-white/20 rounded-md shadow-2xl py-1 z-50 text-xs backdrop-blur-md text-slate-200"
            >
              <button
                type="button"
                class="w-full text-left px-3 py-1.5 flex items-center gap-2 hover:bg-white/10 text-white cursor-pointer transition-colors"
                @click.stop="createLocalTab"
              >
                <span class="status-dot-sm bg-emerald-500 shrink-0" />
                <span>新建本地终端 (Localhost)</span>
              </button>

              <div class="border-t border-white/10 my-1" />
              <div class="px-3 py-1 text-2xs font-medium text-slate-400 uppercase tracking-wider">
                第三方服务器
              </div>

              <template v-if="terminalStore.servers.filter((s) => !s.is_local && s.id !== 0).length > 0">
                <button
                  v-for="server in terminalStore.servers.filter((s) => !s.is_local && s.id !== 0)"
                  :key="server.id"
                  type="button"
                  class="w-full text-left px-3 py-1.5 flex items-center justify-between hover:bg-white/10 text-slate-200 cursor-pointer transition-colors"
                  @click.stop="createServerTab(server.id, server.name)"
                >
                  <span class="truncate font-medium">{{ server.name }}</span>
                  <span class="text-2xs text-slate-400 font-mono">{{ server.host }}:{{ server.port }}</span>
                </button>
              </template>
              <div v-else class="px-3 py-1.5 text-slate-500 text-2xs italic">
                暂无配置的第三方服务器
              </div>
            </div>
          </div>
        </template>
      </WorkbenchTabStrip>
    </div>

    <!-- Terminal Body -->
    <div class="flex-1 min-h-0 bg-[#121316] relative overflow-hidden select-text">
      <div v-if="tabs.length === 0" class="w-full h-full flex items-center justify-center text-platform-text-muted text-xs">
        <span>暂无打开的终端标签，点击右上角「+」新建终端</span>
      </div>
      <template v-for="tab in tabs" :key="tab.id">
        <div
          v-show="tab.id === activeTabId"
          class="w-full h-full"
          :data-tab-content="tab.id"
        >
          <XtermView
            :tab-id="tab.id"
            :server-id="tab.serverId"
            :cwd="tab.cwd"
            :active="tab.id === activeTabId"
            :visible="tab.id === activeTabId"
            style="width: 100%; height: 100%;"
          />
        </div>
      </template>
    </div>
  </div>
</template>
