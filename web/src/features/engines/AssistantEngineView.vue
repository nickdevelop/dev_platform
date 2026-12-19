<script setup lang="ts">
// Assistant Chat Engine settings panel (Type 02 · 配置画布).
// Element Plus owns the interaction surface: the save action is an `el-button`,
// the platform-tools permission an `el-checkbox`, and the save result is
// reported once through `ElMessage` (success and failure alike).
//
// The v3 skeleton (docs/architecture/frontend-ui-system.md §2.3): the one
// full-bleed `.page-header` shares its 24px baseline and 14px padding with every
// list page, the L0 `.page-scroll-body` canvas carries L1 `.surface-card`s, and
// each card clamps its form to `.form-measure` (880px, left aligned).
import { onMounted, ref, watch } from 'vue'
import { ElMessage } from 'element-plus'
import { useEnginesStore } from '../../stores/engines'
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

const localConfig = ref(enginesStore.settings?.steward ? { ...enginesStore.settings.steward } : null)

watch(
  () => enginesStore.settings?.steward,
  (val) => {
    if (val && !localConfig.value) {
      localConfig.value = { ...val }
    }
  },
  { immediate: true },
)

const stepPresets: StepPreset[] = [
  { value: 3, label: '3 步' },
  { value: 5, label: '5 步' },
  { value: 10, label: '10 步' },
  { value: 20, label: '20 步' },
  { value: -1, label: '不限制' },
]

async function save() {
  if (!localConfig.value || !enginesStore.settings) return
  const full = {
    ...enginesStore.settings,
    steward: { ...localConfig.value },
  }
  const ok = await enginesStore.saveSettings(full)
  if (ok) {
    ElMessage.success('助手引擎配置已保存')
  } else {
    ElMessage.error(enginesStore.error || '保存助手引擎配置失败')
  }
}
</script>

<template>
  <section class="engine-panel" aria-label="助手引擎">
    <header v-if="!props.hideHeader" class="page-header">
      <div class="page-header-left">
        <div class="page-title-row">
          <h1 class="page-title">助手引擎</h1>
          <span class="entity-id-chip font-mono">Platform Steward</span>
        </div>
        <p class="page-subtitle">
          负责平台日常对话、项目元数据检索与提示词库管理等对话助手的运行时引擎行为。
        </p>
      </div>
      <div class="page-header-actions">
        <el-button type="primary" :loading="enginesStore.saving" data-test="save-assistant-engine" @click="save">
          保存配置
        </el-button>
      </div>
    </header>

    <div v-if="localConfig" class="page-scroll-body">
      <!-- Section 1: Loop Control & Step Budget -->
      <section class="surface-card" aria-labelledby="assistant-budget-title">
        <header class="surface-card-head">
          <h2 id="assistant-budget-title" class="surface-card-title">对话循环与步数预算</h2>
          <el-button
            v-if="props.hideHeader"
            type="primary"
            size="small"
            :loading="enginesStore.saving"
            data-test="save-assistant-engine"
            @click="save"
          >
            保存配置
          </el-button>
        </header>
        <div class="form-measure">
          <EngineStepControl
            v-model="localConfig.maxSteps"
            label="单轮最大工具调用步数"
            hint="防止模型在连续调用平台内部工具时陷入死循环。达到步数上限后将强制结束工具调用并输出最终文本答复。"
            input-id="assistant-max-steps-input"
            :presets="stepPresets"
          />
        </div>
      </section>

      <!-- Section 2: Platform Capability Tools -->
      <section class="surface-card" aria-labelledby="assistant-tools-title">
        <header class="surface-card-head">
          <h2 id="assistant-tools-title" class="surface-card-title">平台能力与工具权限</h2>
        </header>
        <div class="form-measure">
          <div class="inset-switch-row">
            <div class="min-w-0">
              <el-checkbox
                v-model="localConfig.enablePlatformTools"
                class="platform-tool-checkbox"
                data-test="assistant-platform-tools"
              >
                <span class="inset-switch-title">开启平台管理权限（平台管家模式）</span>
              </el-checkbox>
              <p class="inset-switch-desc">
                允许对话助手调用内置系统级工具读取并管理平台资源（包含检索项目拓扑结构、提示词库读写、角色库查询等）。
              </p>
            </div>
          </div>
        </div>
      </section>

      <!-- Section 3: Extensibility Slots (collapsed by default inside modal) -->
      <details class="spec-fold" :open="!props.hideHeader" aria-labelledby="assistant-ext-title">
        <summary class="spec-fold-summary">
          <span id="assistant-ext-title">规划中扩展能力（只读参考）</span>
          <span class="field-hint font-mono">3 项</span>
        </summary>
        <div class="spec-fold-body">
          <div class="form-measure">
            <ul class="roadmap-list">
              <li>
                <strong class="roadmap-term">细粒度工具权限白名单</strong>
                <span class="roadmap-desc">支持按助手实例独立勾选开放的平台函数（如仅允许只读类工具，禁止写操作）。</span>
              </li>
              <li>
                <strong class="roadmap-term">联网搜索集成</strong>
                <span class="roadmap-desc">预留外部搜索引擎适配器，为日常对话助手补充最新互联网知识检索。</span>
              </li>
              <li>
                <strong class="roadmap-term">Model Context Protocol (MCP)</strong>
                <span class="roadmap-desc">支持通过标准 MCP 协议动态为助手挂载第三方数据源与自定义工具。</span>
              </li>
            </ul>
          </div>
        </div>
      </details>
    </div>
    <div v-else class="page-scroll-body">
      <el-skeleton :rows="3" />
    </div>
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

/* L2 勾选行里的标签与说明：与开关行同一字阶，只是控件换成 el-checkbox。 */
.platform-tool-checkbox {
  height: auto;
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
