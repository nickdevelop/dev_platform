<script setup lang="ts">
// Collaborative Orchestrator Engine settings panel (Type 02 · 配置画布).
//
// The v3 skeleton (docs/architecture/frontend-ui-system.md §2.3): the same
// full-bleed `.page-header` as every list page, an L0 `.page-scroll-body`
// carrying L1 `.surface-card`s, and L2 insets for the orchestration roster.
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

const localConfig = ref(enginesStore.settings?.orchestrator ? { ...enginesStore.settings.orchestrator } : null)

watch(
  () => enginesStore.settings?.orchestrator,
  (val) => {
    if (val && !localConfig.value) {
      localConfig.value = { ...val }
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

const orchestrationTools = [
  {
    num: '01 · 分派',
    name: 'flow_dispatch_role',
    desc: '向架构师、开发工程师、审查员等角色分配明确的子任务目标与工作区上下文约束。',
  },
  {
    num: '02 · 等待',
    name: 'flow_wait_session',
    desc: '显式挂起流程等待指定子会话完成，并在恢复时自动汇总其生成的文件与测试结果。',
  },
  {
    num: '03 · 对齐',
    name: 'flow_ask_user',
    desc: '在协同遇到架构歧义、高危破坏性操作或重大技术选型时，主动向操作者提问。',
  },
  {
    num: '04 · 验收',
    name: 'flow_complete_task',
    desc: '核对并归纳各成员的阶段性交付物，输出综合完成报告并将协同任务归档。',
  },
]

async function save() {
  if (!localConfig.value || !enginesStore.settings) return
  const full = {
    ...enginesStore.settings,
    orchestrator: { ...localConfig.value },
  }
  const ok = await enginesStore.saveSettings(full)
  if (ok) {
    ElMessage.success('协同引擎配置已保存')
  } else {
    ElMessage.error(enginesStore.error || '保存协同引擎配置失败')
  }
}
</script>

<template>
  <section class="engine-panel" aria-label="协同引擎">
    <header v-if="!props.hideHeader" class="page-header">
      <div class="page-header-left">
        <div class="page-title-row">
          <h1 class="page-title">协同引擎</h1>
          <span class="entity-id-chip font-mono">Team Orchestrator</span>
        </div>
        <p class="page-subtitle">
          多 Agent 协作流程的顶层调度中枢，负责目标拆解、角色分派、异步等待与综合验收。
        </p>
      </div>
      <div class="page-header-actions">
        <el-button type="primary" :loading="enginesStore.saving" data-test="save-orchestrator-engine" @click="save">
          保存配置
        </el-button>
      </div>
    </header>

    <div v-if="localConfig" class="page-scroll-body">
      <!-- Section 1: Effective Orchestration Controls -->
      <section class="surface-card" aria-labelledby="orchestrator-budget-title">
        <header class="surface-card-head">
          <h2 id="orchestrator-budget-title" class="surface-card-title">流程调度与步数预算</h2>
          <el-button
            v-if="props.hideHeader"
            type="primary"
            size="small"
            :loading="enginesStore.saving"
            data-test="save-orchestrator-engine"
            @click="save"
          >
            保存配置
          </el-button>
        </header>
        <div class="form-measure">
          <EngineStepControl
            v-model="localConfig.maxSteps"
            label="协同任务最大编排步数"
            hint="控制单个协同任务生命周期中允许中控大脑发起调度的最大轮次上限。设为 -1 表示不限制中控调度步数。"
            input-id="orchestrator-max-steps-input"
            :presets="stepPresets"
          />
        </div>
      </section>

      <!-- Section 2: Collaboration Tools Summary (collapsed inside modal) -->
      <details class="spec-fold" :open="!props.hideHeader" aria-labelledby="orchestrator-tools-title">
        <summary class="spec-fold-summary">
          <span id="orchestrator-tools-title">中枢协同调度工具集（只读参考）</span>
          <span class="field-hint font-mono">4 项工具</span>
        </summary>
        <div class="spec-fold-body">
          <div class="form-measure">
            <div class="tool-grid">
              <div v-for="tool in orchestrationTools" :key="tool.name" class="tool-cell">
                <div class="tool-head">
                  <code class="tool-name font-mono">{{ tool.name }}</code>
                  <span class="tool-num font-mono">{{ tool.num }}</span>
                </div>
                <p class="tool-desc">{{ tool.desc }}</p>
              </div>
            </div>
          </div>
        </div>
      </details>

      <!-- Section 3: Extensibility Slots (collapsed inside modal) -->
      <details class="spec-fold" :open="!props.hideHeader" aria-labelledby="orchestrator-ext-title">
        <summary class="spec-fold-summary">
          <span id="orchestrator-ext-title">规划中扩展能力（只读参考）</span>
          <span class="field-hint font-mono">2 项</span>
        </summary>
        <div class="spec-fold-body">
          <div class="form-measure">
            <ul class="roadmap-list">
              <li>
                <strong class="roadmap-term">中枢只读代码巡检</strong>
                <span class="roadmap-desc">允许编排中枢直接查阅 Git 工作区代码树与 Diff 记录，量化校验交付物。</span>
              </li>
              <li>
                <strong class="roadmap-term">动态多中枢竞争与投票</strong>
                <span class="roadmap-desc">引入副中枢与评审仲裁机制，复杂技术方案由多视角独立打分。</span>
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

/* L2 roster cells on the 12px grid; 960px 以下折为单列（与 .option-card-grid 同律）。 */
.tool-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 12px;
}

.tool-cell {
  display: flex;
  flex-direction: column;
  gap: 6px;
  padding: 10px 12px;
  border: 1px solid var(--color-border);
  border-radius: var(--radius);
  background: var(--color-surface-muted);
}

.tool-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}

.tool-name {
  font-size: var(--text-size-12);
  font-weight: 500;
  color: var(--color-accent);
}

.tool-num {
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

.tool-desc {
  margin: 0;
  font-size: var(--text-size-11);
  line-height: 1.6;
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

@media (max-width: 960px) {
  .tool-grid {
    grid-template-columns: minmax(0, 1fr);
  }
}
</style>
