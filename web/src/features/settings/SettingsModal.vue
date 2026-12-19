<script setup lang="ts">
import { computed, nextTick, onMounted, ref, watch } from 'vue'
import {
  ArrowRight,
  Brush,
  Close,
  Connection,
  Cpu,
  Key,
  Monitor,
  Plus,
  Search,
  Setting,
  Share,
  Stopwatch,
} from '@element-plus/icons-vue'
import { isDesktopApp } from '../../shared/desktop'
import { useModelsStore } from '../../stores/models'
import { useSettingsStore } from '../../stores/settings'
import { useAgentsStore } from '../../stores/agents'
import { useEnginesStore } from '../../stores/engines'
import AppearanceSettings from './AppearanceSettings.vue'
import ConnectionSettings from './ConnectionSettings.vue'
import ProxySettings from './ProxySettings.vue'
import TerminalSettingsView from './TerminalSettingsView.vue'
import ShortcutSettings from './ShortcutSettings.vue'
import ModelServiceView from '../models/ModelServiceView.vue'
import AgentSettingsView from '../agents/AgentSettingsView.vue'
import AssistantEngineView from '../engines/AssistantEngineView.vue'
import CoderEngineView from '../engines/CoderEngineView.vue'
import OrchestratorEngineView from '../engines/OrchestratorEngineView.vue'

const props = withDefaults(
  defineProps<{
    visible: boolean
    activeTab?: string
    activeSubKey?: string
  }>(),
  {
    activeTab: 'appearance',
    activeSubKey: '',
  },
)

const emit = defineEmits<{
  'update:visible': [val: boolean]
  'update:activeTab': [tab: string]
  'update:activeSubKey': [subKey: string]
}>()

const modelsStore = useModelsStore()
const settingsStore = useSettingsStore()
const agentsStore = useAgentsStore()
const enginesStore = useEnginesStore()

const searchQuery = ref('')
const modelServiceRef = ref<InstanceType<typeof ModelServiceView> | null>(null)

// Expandable state for the 3 multi-item AI capability sections
const expandedGroups = ref<Record<string, boolean>>({
  models: true,
  agents: true,
  engines: true,
})

const isDesktop = computed(
  () => isDesktopApp || (typeof window !== 'undefined' && Boolean(window.desktopAPI?.getShortcuts)),
)

const currentTab = computed(() => props.activeTab || 'appearance')

const systemItems = computed(() => {
  const items = [
    { key: 'appearance', label: '外观', route: '/settings/appearance', icon: Brush, keywords: '外观 主题 配色 字号 plantuml 润色' },
    { key: 'connections', label: '服务连接', route: '/settings/connections', icon: Connection, keywords: '连接 远程 本地 desktop' },
    { key: 'proxies', label: '服务代理', route: '/settings/proxies', icon: Share, keywords: '代理 端口 转发 proxy' },
    { key: 'terminal', label: '终端服务器', route: '/settings/terminal', icon: Monitor, keywords: '终端 ssh 服务器 shell 字体' },
  ]
  if (isDesktop.value) {
    items.push({
      key: 'shortcuts',
      label: '快捷键',
      route: '/settings/shortcuts',
      icon: Key,
      keywords: '快捷键 全局 shortcut',
    })
  }
  return items
})

const engineSubItems = [
  { key: 'assistant', label: '助手引擎', route: '/engines/assistant', keywords: '助手 steward 平台工具' },
  { key: 'coder', label: '会话引擎', route: '/engines/coder', keywords: '会话 coder 步数 插件' },
  { key: 'orchestrator', label: '协同引擎', route: '/engines/orchestrator', keywords: '协同 orchestrator 编排' },
]

const normalizedQuery = computed(() => searchQuery.value.trim().toLowerCase())

const visibleSystemItems = computed(() => {
  const q = normalizedQuery.value
  if (!q) return systemItems.value
  return systemItems.value.filter(
    (item) => item.label.toLowerCase().includes(q) || item.keywords.includes(q),
  )
})

const modelSubItems = computed(() =>
  modelsStore.services.map((s) => ({
    key: String(s.id),
    id: s.id,
    label: s.name,
    enabled: s.enabled,
    keywords: `${s.name} ${s.baseUrl} 模型`.toLowerCase(),
  })),
)

const visibleModelSubItems = computed(() => {
  const q = normalizedQuery.value
  if (!q || '模型服务 models'.includes(q)) return modelSubItems.value
  return modelSubItems.value.filter((item) => item.keywords.includes(q))
})

const showModelsGroup = computed(() => {
  const q = normalizedQuery.value
  if (!q) return true
  return '模型服务 models'.includes(q) || visibleModelSubItems.value.length > 0
})

const agentSubItems = computed(() => [
  { key: 'general', label: '全局设置', enabled: true, keywords: '全局设置 agents.md 系统提示词' },
  ...settingsStore.agents.map((a) => ({
    key: a.backend,
    label: agentsStore.backendLabel(a.backend),
    enabled: a.enabled,
    keywords: `${agentsStore.backendLabel(a.backend)} ${a.backend} agent`.toLowerCase(),
  })),
])

const visibleAgentSubItems = computed(() => {
  const q = normalizedQuery.value
  if (!q || 'agent 配置'.includes(q)) return agentSubItems.value
  return agentSubItems.value.filter((item) => item.keywords.includes(q))
})

const showAgentsGroup = computed(() => {
  const q = normalizedQuery.value
  if (!q) return true
  return 'agent 配置'.includes(q) || visibleAgentSubItems.value.length > 0
})

const visibleEngineSubItems = computed(() => {
  const q = normalizedQuery.value
  if (!q || '引擎配置 engines'.includes(q)) return engineSubItems
  return engineSubItems.filter(
    (item) => item.label.toLowerCase().includes(q) || item.keywords.includes(q),
  )
})

const showEnginesGroup = computed(() => {
  const q = normalizedQuery.value
  if (!q) return true
  return '引擎配置 engines'.includes(q) || visibleEngineSubItems.value.length > 0
})

// Active sub-key resolution with sensible defaults
const activeModelServiceId = computed<number | undefined>(() => {
  if (currentTab.value !== 'models') return undefined
  const raw = Number(props.activeSubKey)
  if (!Number.isNaN(raw) && modelsStore.services.some((s) => s.id === raw)) {
    return raw
  }
  return modelsStore.services[0]?.id
})

const activeAgentSection = computed<string>(() => {
  if (currentTab.value !== 'agents') return 'general'
  return props.activeSubKey || 'general'
})

const activeEngineSection = computed<string>(() => {
  if (currentTab.value !== 'engines') return 'assistant'
  if (props.activeSubKey === 'coder' || props.activeSubKey === 'orchestrator') {
    return props.activeSubKey
  }
  return 'assistant'
})

const currentHeaderMeta = computed(() => {
  const sys = systemItems.value.find((i) => i.key === currentTab.value)
  if (sys) {
    return { title: sys.label, route: sys.route }
  }
  if (currentTab.value === 'models') {
    const srv = modelsStore.services.find((s) => s.id === activeModelServiceId.value)
    return {
      title: srv ? `模型服务 · ${srv.name}` : '模型服务',
      route: srv ? `/models/${srv.id}` : '/models',
    }
  }
  if (currentTab.value === 'agents') {
    const sec = activeAgentSection.value
    const label = sec === 'general' ? '全局设置' : agentsStore.backendLabel(sec)
    return {
      title: `Agent 配置 · ${label}`,
      route: `/agents/${sec}`,
    }
  }
  if (currentTab.value === 'engines') {
    const item = engineSubItems.find((e) => e.key === activeEngineSection.value) ?? engineSubItems[0]
    return {
      title: `引擎配置 · ${item.label}`,
      route: item.route,
    }
  }
  return { title: '设置', route: '/settings' }
})

function ensureDataLoaded() {
  if (modelsStore.services.length === 0 && !modelsStore.loading) {
    void modelsStore.load()
  }
  if (settingsStore.agents.length === 0) {
    void settingsStore.loadAgents()
  }
  if (agentsStore.orderedBackends.length === 0) {
    void agentsStore.loadBackends()
  }
  if (!enginesStore.settings) {
    void enginesStore.loadSettings()
  }
}

onMounted(() => {
  if (props.visible) {
    ensureDataLoaded()
  }
})

watch(
  () => props.visible,
  (open) => {
    if (open) {
      searchQuery.value = ''
      ensureDataLoaded()
    }
  },
)

function selectSystemItem(key: string) {
  emit('update:activeTab', key)
  emit('update:activeSubKey', '')
}

function toggleGroup(groupKey: 'models' | 'agents' | 'engines') {
  expandedGroups.value[groupKey] = !expandedGroups.value[groupKey]
  if (expandedGroups.value[groupKey] && currentTab.value !== groupKey) {
    selectGroupDefault(groupKey)
  }
}

function selectGroupDefault(groupKey: 'models' | 'agents' | 'engines') {
  emit('update:activeTab', groupKey)
  if (groupKey === 'models') {
    emit('update:activeSubKey', modelsStore.services[0] ? String(modelsStore.services[0].id) : '')
  } else if (groupKey === 'agents') {
    emit('update:activeSubKey', 'general')
  } else {
    emit('update:activeSubKey', 'assistant')
  }
}

function selectSubItem(groupKey: 'models' | 'agents' | 'engines', subKey: string) {
  expandedGroups.value[groupKey] = true
  emit('update:activeTab', groupKey)
  emit('update:activeSubKey', subKey)
}

async function openCreateModelService() {
  expandedGroups.value.models = true
  emit('update:activeTab', 'models')
  await nextTick()
  modelServiceRef.value?.openCreateService()
}

function onModelServiceSelected(id: number) {
  emit('update:activeSubKey', id > 0 ? String(id) : '')
}

function isGroupExpanded(groupKey: 'models' | 'agents' | 'engines'): boolean {
  if (normalizedQuery.value !== '') return true
  return expandedGroups.value[groupKey] !== false
}
</script>

<template>
  <el-dialog
    :model-value="visible"
    class="settings-modal-dialog"
    :show-close="false"
    :teleported="false"
    destroy-on-close
    data-test="settings-modal"
    @update:model-value="emit('update:visible', $event)"
  >
    <div class="settings-modal-layout">
      <!-- Left Search & Expandable Two-Level Nav (224px) -->
      <aside class="settings-nav-col" aria-label="设置导航" data-test="settings-modal-nav">
        <div class="settings-search-box">
          <el-input
            v-model="searchQuery"
            size="small"
            :prefix-icon="Search"
            clearable
            placeholder="搜索设置项..."
            aria-label="搜索设置项"
            data-test="settings-search-input"
          />
        </div>

        <div class="settings-nav-scroll">
          <!-- Group 1: System & Environment -->
          <div v-if="visibleSystemItems.length > 0" class="settings-group">
            <div class="settings-group-title">系统与环境</div>
            <button
              v-for="item in visibleSystemItems"
              :key="item.key"
              type="button"
              class="settings-nav-item"
              :class="{ active: currentTab === item.key }"
              :data-test="`settings-nav-${item.key}`"
              @click="selectSystemItem(item.key)"
            >
              <el-icon class="nav-item-icon"><component :is="item.icon" /></el-icon>
              <span>{{ item.label }}</span>
            </button>
          </div>

          <!-- Group 2: AI Capabilities & Engines (Expandable 2nd-level items) -->
          <div
            v-if="showModelsGroup || showAgentsGroup || showEnginesGroup"
            class="settings-group"
          >
            <div class="settings-group-title">AI 能力与引擎</div>

            <!-- Models expandable section -->
            <div v-if="showModelsGroup" class="settings-expand-block">
              <button
                type="button"
                class="settings-nav-item is-group-parent"
                :class="{ active: currentTab === 'models' }"
                data-test="settings-nav-models"
                @click="toggleGroup('models')"
              >
                <el-icon class="nav-item-icon"><Cpu /></el-icon>
                <span class="flex-1 truncate">模型服务</span>
                <el-icon class="expand-arrow" :class="{ expanded: isGroupExpanded('models') }">
                  <ArrowRight />
                </el-icon>
              </button>

              <div v-if="isGroupExpanded('models')" class="settings-sub-list">
                <button
                  v-for="srv in visibleModelSubItems"
                  :key="srv.key"
                  type="button"
                  class="settings-sub-item"
                  :class="{ active: currentTab === 'models' && String(activeModelServiceId) === srv.key }"
                  :data-test="`settings-sub-model-${srv.key}`"
                  @click="selectSubItem('models', srv.key)"
                >
                  <span class="truncate">{{ srv.label }}</span>
                  <span
                    class="status-dot-sm"
                    :class="srv.enabled ? '' : 'status-dot-sm--muted'"
                  />
                </button>
                <button
                  type="button"
                  class="settings-sub-item is-add-action"
                  data-test="settings-sub-add-model"
                  @click="openCreateModelService"
                >
                  <el-icon><Plus /></el-icon>
                  <span>新增服务</span>
                </button>
              </div>
            </div>

            <!-- Agents expandable section -->
            <div v-if="showAgentsGroup" class="settings-expand-block">
              <button
                type="button"
                class="settings-nav-item is-group-parent"
                :class="{ active: currentTab === 'agents' }"
                data-test="settings-nav-agents"
                @click="toggleGroup('agents')"
              >
                <el-icon class="nav-item-icon"><Setting /></el-icon>
                <span class="flex-1 truncate">Agent 配置</span>
                <el-icon class="expand-arrow" :class="{ expanded: isGroupExpanded('agents') }">
                  <ArrowRight />
                </el-icon>
              </button>

              <div v-if="isGroupExpanded('agents')" class="settings-sub-list">
                <button
                  v-for="ag in visibleAgentSubItems"
                  :key="ag.key"
                  type="button"
                  class="settings-sub-item"
                  :class="{ active: currentTab === 'agents' && activeAgentSection === ag.key }"
                  :data-test="`settings-sub-agent-${ag.key}`"
                  @click="selectSubItem('agents', ag.key)"
                >
                  <span class="truncate">{{ ag.label }}</span>
                  <span
                    v-if="ag.key !== 'general'"
                    class="status-dot-sm"
                    :class="ag.enabled ? '' : 'status-dot-sm--muted'"
                  />
                </button>
              </div>
            </div>

            <!-- Engines expandable section -->
            <div v-if="showEnginesGroup" class="settings-expand-block">
              <button
                type="button"
                class="settings-nav-item is-group-parent"
                :class="{ active: currentTab === 'engines' }"
                data-test="settings-nav-engines"
                @click="toggleGroup('engines')"
              >
                <el-icon class="nav-item-icon"><Stopwatch /></el-icon>
                <span class="flex-1 truncate">引擎配置</span>
                <el-icon class="expand-arrow" :class="{ expanded: isGroupExpanded('engines') }">
                  <ArrowRight />
                </el-icon>
              </button>

              <div v-if="isGroupExpanded('engines')" class="settings-sub-list">
                <button
                  v-for="eng in visibleEngineSubItems"
                  :key="eng.key"
                  type="button"
                  class="settings-sub-item"
                  :class="{ active: currentTab === 'engines' && activeEngineSection === eng.key }"
                  :data-test="`settings-sub-engine-${eng.key}`"
                  @click="selectSubItem('engines', eng.key)"
                >
                  <span class="truncate">{{ eng.label }}</span>
                </button>
              </div>
            </div>
          </div>

          <div
            v-if="visibleSystemItems.length === 0 && !showModelsGroup && !showAgentsGroup && !showEnginesGroup"
            class="settings-nav-empty"
          >
            无匹配设置项
          </div>
        </div>
      </aside>

      <!-- Right Content Pane -->
      <div class="settings-content-col">
        <header class="settings-content-head">
          <div class="settings-head-left">
            <h2 class="settings-head-title" data-test="settings-modal-title">
              {{ currentHeaderMeta.title }}
            </h2>
            <span class="settings-route-hint font-mono">{{ currentHeaderMeta.route }}</span>
          </div>
          <el-button
            link
            size="small"
            :icon="Close"
            title="关闭设置 (Esc)"
            aria-label="关闭设置"
            data-test="settings-modal-close"
            @click="emit('update:visible', false)"
          />
        </header>

        <div class="settings-content-body">
          <AppearanceSettings v-if="currentTab === 'appearance'" :hide-header="true" />
          <ConnectionSettings v-else-if="currentTab === 'connections'" :hide-header="true" />
          <ProxySettings v-else-if="currentTab === 'proxies'" :hide-header="true" />
          <TerminalSettingsView v-else-if="currentTab === 'terminal'" :hide-header="true" />
          <ShortcutSettings v-else-if="currentTab === 'shortcuts'" :hide-header="true" />
          <ModelServiceView
            v-else-if="currentTab === 'models'"
            ref="modelServiceRef"
            :service-id="activeModelServiceId"
            :hide-header="true"
            @service-selected="onModelServiceSelected"
          />
          <AgentSettingsView
            v-else-if="currentTab === 'agents'"
            :section="activeAgentSection"
            :hide-header="true"
          />
          <template v-else-if="currentTab === 'engines'">
            <AssistantEngineView v-if="activeEngineSection === 'assistant'" :hide-header="true" />
            <CoderEngineView v-else-if="activeEngineSection === 'coder'" :hide-header="true" />
            <OrchestratorEngineView v-else :hide-header="true" />
          </template>
        </div>
      </div>
    </div>
  </el-dialog>
</template>

<style scoped>
.settings-modal-layout {
  flex: 1 1 auto;
  min-height: 0;
  height: 100%;
  display: flex;
  overflow: hidden;
  background: var(--color-surface);
}

.settings-nav-col {
  width: 224px;
  flex: 0 0 224px;
  background: var(--color-surface-muted);
  border-right: 1px solid var(--color-border);
  display: flex;
  flex-direction: column;
  min-height: 0;
  overflow: hidden;
}

.settings-search-box {
  padding: 12px 10px 8px;
  flex-shrink: 0;
}

.settings-nav-scroll {
  flex: 1;
  min-height: 0;
  overflow-y: auto;
  padding: 2px 8px 12px;
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.settings-group {
  display: flex;
  flex-direction: column;
  gap: 2px;
}

.settings-group-title {
  font-size: var(--text-size-11);
  font-weight: 600;
  color: var(--color-text-muted);
  padding: 4px 8px 2px;
}

.settings-nav-item {
  width: 100%;
  height: 32px;
  padding: 0 10px;
  border-radius: var(--radius);
  border: none;
  background: transparent;
  display: flex;
  align-items: center;
  gap: 8px;
  font-size: var(--text-size-12);
  color: var(--color-text);
  cursor: pointer;
  text-align: left;
  transition: background-color 0.12s ease-out, color 0.12s ease-out;
}

.settings-nav-item:hover {
  background: var(--color-surface);
}

.settings-nav-item.active {
  background: var(--color-surface);
  color: var(--color-primary);
  font-weight: 600;
  box-shadow: inset 2px 0 0 var(--color-accent);
}

.nav-item-icon {
  font-size: var(--text-size-14);
  flex-shrink: 0;
}

.expand-arrow {
  font-size: var(--text-size-11);
  color: var(--color-text-muted);
  transition: transform 0.12s ease-out;
}

.expand-arrow.expanded {
  transform: rotate(90deg);
}

.settings-expand-block {
  display: flex;
  flex-direction: column;
  gap: 2px;
}

.settings-sub-list {
  display: flex;
  flex-direction: column;
  gap: 1px;
  padding-left: 16px;
}

.settings-sub-item {
  width: 100%;
  height: 28px;
  padding: 0 8px;
  border-radius: var(--radius);
  border: none;
  background: transparent;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 6px;
  font-size: var(--text-size-12);
  color: var(--color-text-muted);
  cursor: pointer;
  text-align: left;
  transition: background-color 0.12s ease-out, color 0.12s ease-out;
}

.settings-sub-item:hover {
  background: var(--color-surface);
  color: var(--color-text);
}

.settings-sub-item.active {
  background: var(--color-primary-soft);
  color: var(--color-primary);
  font-weight: 500;
}

.settings-sub-item.is-add-action {
  justify-content: flex-start;
  color: var(--color-primary);
}

.settings-nav-empty {
  padding: 16px 8px;
  font-size: var(--text-size-12);
  color: var(--color-text-muted);
  text-align: center;
}

.settings-content-col {
  flex: 1;
  min-width: 0;
  min-height: 0;
  display: flex;
  flex-direction: column;
  overflow: hidden;
  background: var(--color-bg);
}

.settings-content-head {
  height: 52px;
  padding: 0 20px;
  border-bottom: 1px solid var(--color-border);
  background: var(--color-surface);
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  flex-shrink: 0;
}

.settings-head-left {
  display: flex;
  align-items: baseline;
  gap: 10px;
  min-width: 0;
}

.settings-head-title {
  margin: 0;
  font-size: var(--text-size-14);
  font-weight: 600;
  color: var(--color-text);
}

.settings-route-hint {
  font-size: var(--text-size-11);
  color: var(--color-text-muted);
}

.settings-content-body {
  flex: 1;
  min-height: 0;
  display: flex;
  flex-direction: column;
  overflow: hidden;
}

.settings-content-body > :deep(*) {
  flex: 1 1 auto;
  min-height: 0;
  height: 100%;
  display: flex;
  flex-direction: column;
  overflow: hidden;
}
</style>
