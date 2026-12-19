<script setup lang="ts">
// Workspace Coder Engine settings panel (Type 02 · 配置画布).
//
// The v3 skeleton (docs/architecture/frontend-ui-system.md §2.3): one
// full-bleed `.page-header` on the shared 24px baseline, an L0 `.page-scroll-body`
// canvas carrying L1 `.surface-card`s, and L2 `--color-surface-muted` insets for
// the numbered rule cascade and the tool roster. Never the other way round.
import { onMounted, ref, watch } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import {
  createCoderPlugin,
  deleteCoderPlugin,
  listCoderPlugins,
  updateCoderPlugin,
  type CoderPlugin,
  type CoderPluginPayload,
} from '../../api/engines'
import { useEnginesStore } from '../../stores/engines'
import CoderPluginDialog from './CoderPluginDialog.vue'
import EngineStepControl, { type StepPreset } from './EngineStepControl.vue'

const props = withDefaults(
  defineProps<{
    hideHeader?: boolean
  }>(),
  {
    hideHeader: false,
  },
)

const enginesStore = useEnginesStore()

onMounted(() => {
  if (!enginesStore.settings) {
    void enginesStore.loadSettings()
  }
})

const localConfig = ref(
  enginesStore.settings?.coder
    ? { subagentMaxSteps: 30, ...enginesStore.settings.coder }
    : null,
)

watch(
  () => enginesStore.settings?.coder,
  (val) => {
    if (val && !localConfig.value) {
      localConfig.value = { subagentMaxSteps: 30, ...val }
    }
  },
  { immediate: true },
)

const stepPresets: StepPreset[] = [
  { value: 10, label: '10 步' },
  { value: 20, label: '20 步' },
  { value: 30, label: '30 步' },
  { value: 50, label: '50 步' },
  { value: -1, label: '不限制' },
]

const subagentStepPresets: StepPreset[] = [
  { value: 15, label: '15 步' },
  { value: 30, label: '30 步' },
  { value: 50, label: '50 步' },
  { value: 100, label: '100 步' },
  { value: -1, label: '不限制' },
]

const workspaceTools = [
  { name: 'read', label: '读文件' },
  { name: 'write', label: '写文件' },
  { name: 'edit', label: '精准替换' },
  { name: 'ls', label: '目录列表' },
  { name: 'find', label: '文件查找' },
  { name: 'grep', label: '内容检索' },
  { name: 'bash', label: '终端执行' },
  { name: 'ask_user', label: '人机提问' },
  { name: 'todo_write', label: '任务锚点' },
  { name: 'subagent', label: '探索子代理' },
]

const ruleLayers = [
  {
    num: '01',
    title: '平台通用规范',
    path: 'dataDir/AGENTS.md',
    desc: '由平台系统运维部署，对平台所有内置会话底座生效，承载全局安全边界与系统级指令。',
  },
  {
    num: '02',
    title: '个人偏好规范',
    path: '~/.agents/AGENTS.md',
    desc: '读取当前宿主操作者家目录，承载开发者个人的编码风格、语言习惯与交互约束。',
  },
  {
    num: '03',
    title: '工程约定规范',
    path: '<project>/AGENTS.md',
    desc: '位于当前项目代码根目录，定义工程分层架构、测试守卫、提交规范与质量门禁。',
  },
  {
    num: '04',
    title: '扩展技能套件',
    path: '<available_skills>',
    desc: '根据项目上下文动态探测并注入 SKILL 元数据，指导模型按需激活外部专业能力。',
  },
]

async function save() {
  if (!localConfig.value || !enginesStore.settings) return
  const full = {
    ...enginesStore.settings,
    coder: { ...localConfig.value },
  }
  const ok = await enginesStore.saveSettings(full)
  if (ok) {
    ElMessage.success('会话引擎配置已保存')
  } else {
    ElMessage.error(enginesStore.error || '保存会话引擎配置失败')
  }
}

const plugins = ref<CoderPlugin[]>([])
const pluginsLoading = ref(false)
const pluginSaving = ref(false)
const pluginDialogVisible = ref(false)
const editingPlugin = ref<CoderPlugin | null>(null)

async function loadPlugins() {
  pluginsLoading.value = true
  try {
    plugins.value = await listCoderPlugins()
  } catch (err: unknown) {
    ElMessage.error(err instanceof Error ? err.message : '加载 Plugin 列表失败')
  } finally {
    pluginsLoading.value = false
  }
}

onMounted(() => {
  void loadPlugins()
})

function openCreatePlugin() {
  editingPlugin.value = null
  pluginDialogVisible.value = true
}

function openEditPlugin(plugin: CoderPlugin) {
  editingPlugin.value = plugin
  pluginDialogVisible.value = true
}

function closePluginDialog() {
  pluginDialogVisible.value = false
  editingPlugin.value = null
}

function activeHookLabels(plugin: CoderPlugin): string[] {
  const labels: string[] = []
  if (plugin.beforeUserMessage?.prompt) labels.push('用户消息发送时')
  if (plugin.beforeToolCall?.prompt) labels.push('工具执行前')
  if (plugin.afterToolCall?.prompt) labels.push('工具执行后')
  if (plugin.beforeTurnEnd?.prompt) labels.push('回合结束前')
  if (plugin.beforeCompact?.prompt) labels.push('上下文压缩前')
  return labels
}

async function handleSavePlugin(payload: CoderPluginPayload) {
  pluginSaving.value = true
  try {
    if (editingPlugin.value) {
      const updated = await updateCoderPlugin(editingPlugin.value.id, payload)
      plugins.value = plugins.value.map((item) => (item.id === updated.id ? updated : item))
      ElMessage.success('Plugin 已更新')
    } else {
      const created = await createCoderPlugin(payload)
      plugins.value = [...plugins.value, created]
      ElMessage.success('Plugin 已创建')
    }
    closePluginDialog()
  } catch (err: unknown) {
    ElMessage.error(err instanceof Error ? err.message : '保存 Plugin 失败')
  } finally {
    pluginSaving.value = false
  }
}

async function togglePluginEnabled(plugin: CoderPlugin, enabled: boolean) {
  try {
    const updated = await updateCoderPlugin(plugin.id, {
      name: plugin.name,
      description: plugin.description,
      enabled,
      beforeUserMessage: plugin.beforeUserMessage,
      beforeToolCall: plugin.beforeToolCall,
      afterToolCall: plugin.afterToolCall,
      beforeTurnEnd: plugin.beforeTurnEnd,
      beforeCompact: plugin.beforeCompact,
    })
    plugins.value = plugins.value.map((item) => (item.id === updated.id ? updated : item))
    ElMessage.success(enabled ? '已启用 Plugin' : '已停用 Plugin')
  } catch (err: unknown) {
    ElMessage.error(err instanceof Error ? err.message : '切换状态失败')
  }
}

async function handleDeletePlugin(plugin: CoderPlugin) {
  try {
    await ElMessageBox.confirm(`确认删除 Plugin「${plugin.name}」吗？删除后将不再触发其 Hook 动作。`, '删除确认', {
      confirmButtonText: '删除',
      cancelButtonText: '取消',
      type: 'warning',
    })
  } catch {
    return
  }
  try {
    await deleteCoderPlugin(plugin.id)
    plugins.value = plugins.value.filter((item) => item.id !== plugin.id)
    ElMessage.success('Plugin 已删除')
  } catch (err: unknown) {
    ElMessage.error(err instanceof Error ? err.message : '删除 Plugin 失败')
  }
}
</script>

<template>
  <section class="engine-panel" aria-label="会话引擎">
    <header v-if="!props.hideHeader" class="page-header">
      <div class="page-header-left">
        <div class="page-title-row">
          <h1 class="page-title">会话引擎</h1>
          <span class="entity-id-chip font-mono">Workspace Coder</span>
        </div>
        <p class="page-subtitle">
          直连工程工作区代码树，负责自主读取、编辑工程源码并驱动终端验证的内置编码 Agent 引擎。
        </p>
      </div>
      <div class="page-header-actions">
        <el-button type="primary" :loading="enginesStore.saving" data-test="save-coder-engine" @click="save">
          保存配置
        </el-button>
      </div>
    </header>

    <div v-if="localConfig" class="page-scroll-body">
      <!-- Section 1: Execution Step Budget -->
      <section class="surface-card" aria-labelledby="coder-budget-title">
        <header class="surface-card-head">
          <h2 id="coder-budget-title" class="surface-card-title">执行控制与步数预算</h2>
          <el-button
            v-if="props.hideHeader"
            type="primary"
            size="small"
            :loading="enginesStore.saving"
            data-test="save-coder-engine"
            @click="save"
          >
            保存配置
          </el-button>
        </header>
        <div class="form-measure space-y-6">
          <EngineStepControl
            v-model="localConfig.maxSteps"
            label="单回合最大执行步数"
            hint="单次会话轮次中允许编码 Agent 连续执行工具调用的最大步数上限。设为 -1 表示不作硬性循环限制。"
            input-id="coder-max-steps-input"
            :presets="stepPresets"
          />
          <EngineStepControl
            :model-value="localConfig.subagentMaxSteps ?? 30"
            label="探索子代理最大执行步数"
            hint="单次派生只读探索子代理（Explore Subagent）允许检索的最大步数；达到上限后将自动禁用工具并强制汇总已发现线索。设为 -1 表示不限制。"
            input-id="coder-subagent-max-steps-input"
            :presets="subagentStepPresets"
            @update:model-value="(val: number) => { if (localConfig) localConfig.subagentMaxSteps = val }"
          />
        </div>
      </section>

      <!-- Section 2: AGENTS.md Hierarchy Cascade (collapsed inside modal) -->
      <details class="spec-fold" :open="!props.hideHeader" aria-labelledby="coder-rules-title">
        <summary class="spec-fold-summary">
          <span id="coder-rules-title">规范注入与上下文分层体系（只读参考）</span>
          <span class="field-hint font-mono">4 层</span>
        </summary>
        <div class="spec-fold-body">
          <div class="form-measure">
            <ol class="cascade-list">
              <li v-for="rule in ruleLayers" :key="rule.num" class="cascade-item">
                <span class="cascade-num font-mono">{{ rule.num }}</span>
                <div class="cascade-body">
                  <div class="cascade-head">
                    <strong class="cascade-title">{{ rule.title }}</strong>
                    <code class="cascade-path font-mono">{{ rule.path }}</code>
                  </div>
                  <p class="cascade-desc">{{ rule.desc }}</p>
                </div>
              </li>
            </ol>
          </div>
        </div>
      </details>

      <!-- Section 3: Workspace Tools Summary (collapsed inside modal) -->
      <details class="spec-fold" :open="!props.hideHeader" aria-labelledby="coder-tools-title">
        <summary class="spec-fold-summary">
          <span id="coder-tools-title">工作空间与内核编排工具集（只读参考）</span>
          <span class="field-hint font-mono">{{ workspaceTools.length }} 项工具</span>
        </summary>
        <div class="spec-fold-body">
          <div class="form-measure">
            <div class="option-card-grid">
              <div v-for="tool in workspaceTools" :key="tool.name" class="option-card-item tool-cell">
                <span class="tool-name font-mono">{{ tool.name }}</span>
                <span class="tool-label">{{ tool.label }}</span>
              </div>
            </div>
          </div>
        </div>
      </details>

      <!-- Section 4: Coder Hook Plugins (Preview) -->
      <section class="surface-card" aria-labelledby="coder-plugins-title">
        <header class="surface-card-head surface-card-head-split">
          <div>
            <div class="flex items-center gap-2">
              <h2 id="coder-plugins-title" class="surface-card-title">Plugin 生命周期扩展</h2>
              <el-tag type="info">预览版</el-tag>
            </div>
            <p class="surface-card-desc">
              在内置编码 Agent 关键生命周期节点注入提示词（预留脚本支持），启用后全局生效。
            </p>
          </div>
          <el-button type="primary" data-test="create-coder-plugin" @click="openCreatePlugin">
            新建 Plugin
          </el-button>
        </header>
        <div class="form-measure">
          <div v-if="pluginsLoading" class="py-2">
            <el-skeleton :rows="2" />
          </div>
          <div v-else-if="plugins.length === 0" class="plugin-empty">
            暂无已配置的 Plugin。点击右上角「新建 Plugin」即可通过 Hook 注入提示词验证新能力。
          </div>
          <ul v-else class="plugin-list">
            <li v-for="plugin in plugins" :key="plugin.id" class="plugin-row">
              <div class="plugin-main">
                <div class="plugin-title-line">
                  <strong class="plugin-name">{{ plugin.name }}</strong>
                  <el-tag :type="plugin.enabled ? 'success' : 'info'">
                    {{ plugin.enabled ? '已启用' : '已停用' }}
                  </el-tag>
                </div>
                <p v-if="plugin.description" class="plugin-desc">{{ plugin.description }}</p>
                <div v-if="activeHookLabels(plugin).length > 0" class="plugin-hooks">
                  <el-tag v-for="label in activeHookLabels(plugin)" :key="label">
                    {{ label }}
                  </el-tag>
                </div>
              </div>
              <div class="plugin-actions">
                <el-switch
                  :model-value="plugin.enabled"
                  :aria-label="`切换 ${plugin.name} 启用状态`"
                  @change="(val: boolean | string | number) => togglePluginEnabled(plugin, Boolean(val))"
                />
                <el-button link type="primary" size="small" @click="openEditPlugin(plugin)">编辑</el-button>
                <el-button link type="danger" size="small" @click="handleDeletePlugin(plugin)">删除</el-button>
              </div>
            </li>
          </ul>
        </div>
      </section>

      <!-- Section 5: Extensibility Slots (collapsed inside modal) -->
      <details class="spec-fold" :open="!props.hideHeader" aria-labelledby="coder-ext-title">
        <summary class="spec-fold-summary">
          <span id="coder-ext-title">规划中扩展能力（只读参考）</span>
          <span class="field-hint font-mono">2 项</span>
        </summary>
        <div class="spec-fold-body">
          <div class="form-measure">
            <ul class="roadmap-list">
              <li>
                <strong class="roadmap-term">沙箱容器执行隔离</strong>
                <span class="roadmap-desc">将高危 Bash 命令调度至轻量 Docker 或 MicroVM 运行时中，保障宿主数据安全。</span>
              </li>
              <li>
                <strong class="roadmap-term">编码 MCP 插件</strong>
                <span class="roadmap-desc">为编码 Agent 挂载数据库连接器、OpenAPI 接口解析等外部专业能力。</span>
              </li>
            </ul>
          </div>
        </div>
      </details>
    </div>
    <div v-else class="page-scroll-body">
      <el-skeleton :rows="3" />
    </div>

    <CoderPluginDialog
      v-if="pluginDialogVisible"
      :plugin="editingPlugin"
      :saving="pluginSaving"
      @save="handleSavePlugin"
      @cancel="closePluginDialog"
    />
  </section>
</template>

<style scoped>
.engine-panel {
  min-width: 0;
  flex: 1 1 auto;
  height: 100%;
  min-height: 0;
  display: flex;
  flex-direction: column;
  overflow: hidden;
  background: var(--color-bg);
}

/* L2 numbered cascade: one muted inset per AGENTS.md layer, never a white row
   inside a grey card (iron law 3). */
.cascade-list {
  margin: 0;
  padding: 0;
  list-style: none;
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.cascade-item {
  display: flex;
  align-items: flex-start;
  gap: 12px;
  padding: 10px 14px;
  border: 1px solid var(--color-border);
  border-radius: var(--radius);
  background: var(--color-surface-muted);
}

.cascade-num {
  flex: none;
  padding: 0 6px;
  height: 16px;
  line-height: 14px;
  border: 1px solid var(--color-border-strong);
  border-radius: var(--radius);
  background: var(--color-surface);
  font-size: var(--text-size-10);
  color: var(--color-text-muted);
  font-variant-numeric: tabular-nums;
}

.cascade-body {
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 2px;
}

.cascade-head {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  gap: 8px;
  flex-wrap: wrap;
}

.cascade-title {
  font-size: var(--text-size-12);
  font-weight: 500;
  color: var(--color-text);
}

.cascade-path {
  font-size: var(--text-size-11);
  color: var(--color-text-muted);
}

.cascade-desc {
  margin: 0;
  font-size: var(--text-size-11);
  line-height: 1.6;
  color: var(--color-text-muted);
}

/* The six workspaces tools ride the shared `.option-card-grid` rhythm (L2). */
.tool-cell {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  cursor: default;
}

.tool-name {
  font-size: var(--text-size-12);
  font-weight: 500;
  color: var(--color-text);
}

.tool-label {
  font-size: var(--text-size-11);
  color: var(--color-text-muted);
}

.roadmap-list {
  margin: 0;
  padding: 0;
  list-style: none;
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.roadmap-list li {
  display: flex;
  align-items: baseline;
  gap: 8px;
  font-size: var(--text-size-12);
  line-height: 1.6;
}

.roadmap-list li::before {
  content: '';
  width: 4px;
  height: 4px;
  flex: none;
  border-radius: 9999px;
  background: var(--color-accent);
}

.roadmap-term {
  font-weight: 500;
  color: var(--color-text);
  white-space: nowrap;
}

.roadmap-desc {
  color: var(--color-text-muted);
}

.plugin-empty {
  padding: 12px 14px;
  border: 1px dashed var(--color-border);
  border-radius: var(--radius);
  background: var(--color-surface-muted);
  font-size: var(--text-size-12);
  color: var(--color-text-muted);
}

.plugin-list {
  margin: 0;
  padding: 0;
  list-style: none;
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.plugin-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 10px 14px;
  border: 1px solid var(--color-border);
  border-radius: var(--radius);
  background: var(--color-surface-muted);
}

.plugin-main {
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.plugin-title-line {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
}

.plugin-name {
  font-size: var(--text-size-12);
  font-weight: 500;
  color: var(--color-text);
}

.plugin-desc {
  margin: 0;
  font-size: var(--text-size-11);
  color: var(--color-text-muted);
}

.plugin-hooks {
  display: flex;
  align-items: center;
  gap: 6px;
  flex-wrap: wrap;
}

.plugin-actions {
  flex: none;
  display: flex;
  align-items: center;
  gap: 8px;
}

.spec-fold {
  border: 1px solid var(--color-border);
  border-radius: var(--radius);
  background: var(--color-surface);
  overflow: hidden;
  flex-shrink: 0;
}

.spec-fold-summary {
  padding: 10px 16px;
  display: flex;
  align-items: center;
  justify-content: space-between;
  font-size: var(--text-size-12);
  font-weight: 500;
  color: var(--color-text-muted);
  cursor: pointer;
  list-style: none;
}

.spec-fold[open] .spec-fold-summary {
  border-bottom: 1px solid var(--color-border);
  color: var(--color-text);
}

.spec-fold-body {
  padding: 12px 16px;
  background: var(--color-surface-muted);
}
</style>
