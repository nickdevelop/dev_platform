<script setup lang="ts">
// Task Detail View: displays session template info, allows manual execution,
// shows key execution metrics in a KPI strip, and presents run history as a clean table.
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { CaretRight, Clock, CopyDocument, Delete, Edit, Refresh, VideoPlay } from '@element-plus/icons-vue'
import type { Task, TaskRun } from '../../api/tasks'
import BackendTag from '../../shared/components/BackendTag.vue'
import { useProjectsStore } from '../../stores/projects'
import { useTasksStore } from '../../stores/tasks'
import {
  formatDateTime,
  getRunStatusLabel,
  getRunStatusTagType,
  getScheduleTypeLabel,
  getTaskTypeLabel,
} from './status'
import TaskChatDialog from './TaskChatDialog.vue'
import TaskManageDialog from './TaskManageDialog.vue'

const props = withDefaults(
  defineProps<{
    taskId: number
    embedded?: boolean
  }>(),
  {
    embedded: false,
  },
)

const emit = defineEmits<{
  deleted: []
}>()

const tasksStore = useTasksStore()
const projectsStore = useProjectsStore()

const triggering = ref(false)
const showEditDialog = ref(false)
const copiedTemplate = ref(false)

// Session Dialog State
const activeSessionId = ref<string | null>(null)
const viewingRun = ref<TaskRun | null>(null)
const showChatDialog = ref(false)

let pollTimer: ReturnType<typeof setInterval> | null = null

const task = computed<Task | null>(() => tasksStore.byId(props.taskId) ?? null)

const taskRuns = computed<TaskRun[]>(() => tasksStore.runsByTaskId(props.taskId))

const projectName = computed(() => {
  if (!task.value) return '-'
  return projectsStore.byId(task.value.projectId)?.name ?? `项目 #${task.value.projectId}`
})

// Metrics for the KPI strip
const totalRunsCount = computed(() => taskRuns.value.length)

const successRate = computed(() => {
  if (taskRuns.value.length === 0) return '-'
  const finished = taskRuns.value.filter((r) => r.status === 'success' || r.status === 'failed')
  if (finished.length === 0) return '-'
  const successes = finished.filter((r) => r.status === 'success').length
  const pct = Math.round((successes / finished.length) * 100)
  return `${pct}%`
})

const lastDurationText = computed(() => {
  if (taskRuns.value.length === 0) return '-'
  const latest = taskRuns.value[0]
  return calculateDuration(latest)
})

async function refreshData() {
  if (!props.taskId) return
  await Promise.all([
    tasksStore.loadTask(props.taskId),
    tasksStore.loadTaskRuns(props.taskId),
  ])
}

// Watch running states and start polling if needed
watch(
  taskRuns,
  (runs) => {
    const hasRunning = runs.some((r) => r.status === 'running')
    if (hasRunning && !pollTimer) {
      pollTimer = setInterval(() => {
        void refreshData()
      }, 3000)
    } else if (!hasRunning && pollTimer) {
      clearInterval(pollTimer)
      pollTimer = null
    }
  },
  { immediate: true },
)

watch(
  () => props.taskId,
  async (newId) => {
    if (newId) {
      await refreshData()
    }
  },
  { immediate: true },
)

onMounted(async () => {
  await projectsStore.load()
  await refreshData()
})

onBeforeUnmount(() => {
  if (pollTimer) {
    clearInterval(pollTimer)
    pollTimer = null
  }
})

// Trigger Manual Execution
async function handleManualTrigger() {
  if (!task.value || triggering.value) return
  triggering.value = true
  try {
    const res = await tasksStore.triggerExecution(task.value.id, 'manual')
    if (res.run) {
      openRunSession(res.run)
    }
  } catch (err: any) {
    ElMessage.error(err.message || '手动执行失败')
  } finally {
    triggering.value = false
  }
}

function openRunSession(run: TaskRun) {
  viewingRun.value = run
  activeSessionId.value = run.sessionId
  showChatDialog.value = true
}

// el-table's scoped slots hand the row over untyped (`DefaultRow`); the
// table's `row-key="id"` guarantees it is a `TaskRun`, so this is the one cast.
function asRun(row: unknown): TaskRun {
  return row as TaskRun
}

function onRowClick(row: unknown) {
  openRunSession(asRun(row))
}

async function handleDelete() {
  if (!task.value) return
  const target = task.value
  try {
    await ElMessageBox.confirm(
      `确定要删除任务「${target.title}」吗？任务配置与全部执行记录将被删除，且无法恢复。`,
      '删除任务',
      { type: 'warning', confirmButtonText: '删除', cancelButtonText: '取消', confirmButtonClass: 'el-button--danger' },
    )
  } catch {
    return
  }
  try {
    await tasksStore.deleteTask(target.id)
    emit('deleted')
  } catch (err: any) {
    ElMessage.error(err.message || '删除任务失败')
  }
}

function calculateDuration(run: TaskRun): string {
  if (!run.finishedAt) {
    return run.status === 'running' ? '运行中…' : '-'
  }
  const start = new Date(run.triggeredAt).getTime()
  const end = new Date(run.finishedAt).getTime()
  if (isNaN(start) || isNaN(end) || end < start) return '-'
  const sec = Math.round((end - start) / 1000)
  if (sec < 60) return `${sec}s`
  const min = Math.floor(sec / 60)
  const remSec = sec % 60
  return `${min}m ${remSec}s`
}

async function copyPromptTemplate() {
  if (!task.value?.promptTemplate) return
  try {
    await navigator.clipboard.writeText(task.value.promptTemplate)
    copiedTemplate.value = true
    setTimeout(() => {
      copiedTemplate.value = false
    }, 2000)
  } catch {
    // Ignore clipboard error
  }
}
</script>

<template>
  <div v-if="task" class="task-detail" data-test="task-detail-view">
    <!-- 1. Standalone page header when rendered outside Master-Detail -->
    <header v-if="!embedded" class="page-header">
      <div class="page-header-left">
        <div class="page-title-row">
          <h1 class="page-title task-title">{{ task.title }}</h1>
          <el-tag class="type-pill" type="info" disable-transitions>{{ getTaskTypeLabel(task.taskType) }}</el-tag>
          <el-tag :type="getRunStatusTagType(task.lastRunStatus)" disable-transitions>
            {{ getRunStatusLabel(task.lastRunStatus) }}
          </el-tag>
          <el-tag v-if="task.scheduleEnabled" type="primary" :icon="Clock" disable-transitions>
            {{ getScheduleTypeLabel(task.scheduleType) }}已激活
          </el-tag>
        </div>
        <p v-if="task.description" class="page-subtitle">{{ task.description }}</p>
      </div>

      <div class="page-header-actions">
        <el-button
          type="primary"
          :icon="CaretRight"
          :loading="triggering"
          data-test="btn-trigger-task"
          class="btn-trigger"
          @click="handleManualTrigger"
        >
          {{ triggering ? '启动执行中…' : '手动执行' }}
        </el-button>
        <el-button :icon="Edit" data-test="btn-edit-task" @click="showEditDialog = true">编辑配置</el-button>
        <el-button type="danger" plain :icon="Delete" data-test="btn-delete-task" @click="handleDelete">删除</el-button>
      </div>
    </header>

    <!-- 2. L0 scrolling canvas -->
    <div class="page-scroll-body">
      <!-- Embedded summary card inside Master-Detail right pane -->
      <section v-if="embedded" class="surface-card task-summary-card" data-test="task-summary-card">
        <div class="task-summary-left">
          <div class="page-title-row">
            <h1 class="task-title task-summary-title">{{ task.title }}</h1>
            <el-tag class="type-pill" type="info" disable-transitions>{{ getTaskTypeLabel(task.taskType) }}</el-tag>
            <el-tag :type="getRunStatusTagType(task.lastRunStatus)" disable-transitions>
              {{ getRunStatusLabel(task.lastRunStatus) }}
            </el-tag>
            <el-tag v-if="task.scheduleEnabled" type="primary" :icon="Clock" disable-transitions>
              {{ getScheduleTypeLabel(task.scheduleType) }}已激活
            </el-tag>
          </div>
          <p v-if="task.description" class="task-summary-desc">{{ task.description }}</p>
        </div>

        <div class="page-header-actions">
          <el-button
            type="primary"
            :icon="CaretRight"
            :loading="triggering"
            data-test="btn-trigger-task"
            class="btn-trigger"
            @click="handleManualTrigger"
          >
            {{ triggering ? '启动执行中…' : '手动执行' }}
          </el-button>
          <el-button :icon="Edit" data-test="btn-edit-task" @click="showEditDialog = true">编辑配置</el-button>
          <el-button type="danger" plain :icon="Delete" data-test="btn-delete-task" @click="handleDelete">删除</el-button>
        </div>
      </section>

      <!-- 关联项目 / Agent / 运行模型 / 调度类型: four L1 cards on one grid (§2.5) -->
      <div class="meta-grid-4">
        <div class="surface-card meta-card">
          <span class="meta-label">关联项目</span>
          <span class="meta-val truncate">{{ projectName }}</span>
        </div>
        <div class="surface-card meta-card">
          <span class="meta-label">Agent</span>
          <span class="meta-val"><BackendTag :backend="task.backend" /></span>
        </div>
        <div class="surface-card meta-card">
          <span class="meta-label">运行模型</span>
          <span class="meta-val model-val font-mono truncate">{{ task.model }}</span>
        </div>
        <div class="surface-card meta-card">
          <span class="meta-label">调度类型</span>
          <span class="meta-val">{{ getScheduleTypeLabel(task.scheduleType) }}</span>
        </div>
      </div>

      <!-- KPI strip: the 4-part divided bar with a single accent focus -->
      <section class="task-kpi-strip" aria-label="执行概览指标">
        <div class="kpi-cell">
          <span class="kpi-label">累计运行次数</span>
          <span class="kpi-value font-mono">{{ totalRunsCount }}</span>
          <span class="kpi-sub">历史所有执行</span>
        </div>
        <div class="kpi-cell is-focus">
          <span class="kpi-label">执行成功率</span>
          <span class="kpi-value font-mono">{{ successRate }}</span>
          <span class="kpi-sub">已完成任务比例</span>
        </div>
        <div class="kpi-cell">
          <span class="kpi-label">最近执行耗时</span>
          <span class="kpi-value font-mono">{{ lastDurationText }}</span>
          <span class="kpi-sub">最新一次执行消耗</span>
        </div>
        <div class="kpi-cell">
          <span class="kpi-label">计划调度状态</span>
          <span class="kpi-value kpi-value--text truncate">
            {{ task.scheduleEnabled ? (task.scheduleType === 'cron' ? task.cronExpr : '定时等待中') : '未开启自动调度' }}
          </span>
          <span class="kpi-sub truncate">
            {{ task.nextRunAt ? `下次: ${formatDateTime(task.nextRunAt)}` : '仅支持手动触发' }}
          </span>
        </div>
      </section>

      <!-- 3. Session template & scheduling summary -->
      <section class="surface-card" aria-labelledby="task-template-title">
        <header class="surface-card-head surface-card-head-split">
          <h2 id="task-template-title" class="surface-card-title">会话执行模板</h2>
          <el-button link size="small" :icon="CopyDocument" @click="copyPromptTemplate">
            {{ copiedTemplate ? '已复制' : '复制模板' }}
          </el-button>
        </header>

        <div class="template-box">
          <span class="field-hint">提示词模板内容（启动会话时自动发送给 Agent）</span>
          <pre class="template-content code-pre">{{ task.promptTemplate }}</pre>
        </div>

        <div v-if="task.scheduleType !== 'manual'" class="schedule-summary-bar">
          <div v-if="task.scheduleType === 'once'" class="summary-line">
            <span class="summary-term">定时执行时间：</span>
            <span class="font-mono tabular-nums">{{ formatDateTime(task.scheduledAt) }}</span>
            <el-tag :type="task.scheduleEnabled ? 'primary' : 'info'" disable-transitions>
              {{ task.scheduleEnabled ? '等待触发' : '已完成 / 已停用' }}
            </el-tag>
          </div>
          <div v-else class="summary-line">
            <span class="summary-term">Cron 周期表达式：</span>
            <code class="cron-chip font-mono">{{ task.cronExpr }}</code>
            <el-tag :type="task.scheduleEnabled ? 'success' : 'info'" disable-transitions>
              {{ task.scheduleEnabled ? '持续调度中' : '已停用' }}
            </el-tag>
            <span v-if="task.nextRunAt" class="field-hint font-mono tabular-nums">
              (预计下次运行: {{ formatDateTime(task.nextRunAt) }})
            </span>
          </div>
        </div>
      </section>

      <!-- 4. Execution history: the L1 card holding the band table (§3.2) -->
      <section class="surface-card surface-card--flush" aria-labelledby="task-history-title">
        <header class="surface-card-head surface-card-head-split">
          <h2 id="task-history-title" class="surface-card-title">任务执行历史</h2>
          <div class="head-actions">
            <span class="field-hint font-mono tabular-nums">共 {{ taskRuns.length }} 次记录</span>
            <el-button link size="small" :icon="Refresh" title="刷新历史记录" @click="refreshData">刷新</el-button>
          </div>
        </header>

        <el-table
          v-if="taskRuns.length"
          :data="taskRuns"
          row-key="id"
          class="history-table"
          data-test="task-runs-table"
          @row-click="onRowClick"
        >
          <el-table-column label="序号" width="80">
            <template #default="{ row }">
              <span data-test="task-run-row" class="font-mono tabular-nums cell-muted">#{{ asRun(row).id }}</span>
            </template>
          </el-table-column>
          <el-table-column label="触发方式" width="110">
            <template #default="{ row }">
              {{
                asRun(row).triggerType === 'cron'
                  ? '周期触发'
                  : asRun(row).triggerType === 'once'
                  ? '定时触发'
                  : '手动触发'
              }}
            </template>
          </el-table-column>
          <el-table-column label="运行状态" width="120">
            <template #default="{ row }">
              <el-tag :type="getRunStatusTagType(asRun(row).status)" disable-transitions>
                {{ getRunStatusLabel(asRun(row).status) }}
              </el-tag>
            </template>
          </el-table-column>
          <el-table-column label="触发时间" min-width="150">
            <template #default="{ row }">
              <span class="font-mono tabular-nums cell-muted">{{ formatDateTime(asRun(row).triggeredAt) }}</span>
            </template>
          </el-table-column>
          <el-table-column label="耗时" width="100" align="right">
            <template #default="{ row }">
              <span class="font-mono tabular-nums cell-muted">{{ calculateDuration(asRun(row)) }}</span>
            </template>
          </el-table-column>
          <el-table-column label="会话 ID" min-width="160">
            <template #default="{ row }">
              <code class="session-id-chip font-mono">{{ asRun(row).sessionId }}</code>
            </template>
          </el-table-column>
          <el-table-column label="操作" width="110" align="right">
            <template #default="{ row }">
              <el-button link size="small" type="primary" data-test="btn-view-session" @click.stop="openRunSession(asRun(row))">
                查看会话
              </el-button>
            </template>
          </el-table-column>
        </el-table>

        <!-- Empty runs: guidance copy plus one primary action, no large illustration -->
        <div v-else class="empty-runs-box">
          <p class="empty-title">暂无执行记录</p>
          <p class="empty-desc">点击上方或下方的「手动执行」，系统将立即使用该模板启动一次独立的 Agent 会话。</p>
          <el-button type="primary" size="small" :icon="VideoPlay" :loading="triggering" @click="handleManualTrigger">
            立即开启首次执行
          </el-button>
        </div>
      </section>
    </div>

    <TaskManageDialog
      v-if="showEditDialog"
      :task="task"
      @close="showEditDialog = false"
      @saved="() => { showEditDialog = false; refreshData() }"
    />

    <TaskChatDialog
      v-if="showChatDialog && activeSessionId && task"
      :title="`任务会话 [${viewingRun?.triggerType || '执行'}] - ${task.title}`"
      :project-id="task.projectId"
      :session-id="activeSessionId"
      :backend="task.backend"
      :model="task.model"
      @close="showChatDialog = false"
    />
  </div>
</template>

<style scoped>
/* The route hands this slot over; the page owns the full-bleed header and the
   L0 canvas underneath it (§2.4). */
.task-detail {
  min-width: 0;
  flex: 1 1 auto;
  height: 100%;
  min-height: 0;
  display: flex;
  flex-direction: column;
  overflow: hidden;
  background: var(--color-bg);
}

/* Embedded Master-Detail summary card */
.task-summary-card {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 16px;
  padding: 16px 18px;
  margin-bottom: 16px;
  flex-wrap: wrap;
}

.task-summary-left {
  flex: 1 1 280px;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.task-summary-title {
  margin: 0;
  font-size: var(--text-size-14);
  font-weight: 600;
  color: var(--color-text);
  line-height: 1.3;
}

.task-summary-desc {
  margin: 0;
  font-size: var(--text-size-12);
  color: var(--color-text-muted);
  line-height: 1.5;
}

/* The four metadata cards take the L1 recipe with the template's tight 12/14
   padding; .meta-label / .meta-val carry the 11px + 13px/500 pair. */
.meta-card {
  padding: 12px 14px;
  min-width: 0;
}

.meta-card .meta-val {
  display: flex;
  align-items: center;
}

.model-val {
  font-size: var(--text-size-12);
}

/* KPI 分隔条：4 格等分 + 1px 竖分隔线，仅一格以 accent 强调。 */
.task-kpi-strip {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  border: 1px solid var(--color-border);
  border-radius: var(--radius);
  background: var(--color-surface);
  overflow: hidden;
  margin-bottom: 16px;
}

.kpi-cell {
  display: flex;
  flex-direction: column;
  gap: 2px;
  min-width: 0;
  padding: 12px 16px;
  border-right: 1px solid var(--color-border);
}

.kpi-cell:last-child {
  border-right: none;
}

.kpi-label {
  font-size: var(--text-size-11);
  color: var(--color-text-muted);
}

.kpi-value {
  font-size: var(--text-size-20);
  font-weight: 600;
  line-height: 1.2;
  letter-spacing: -0.01em;
  color: var(--color-text);
}

.kpi-value--text {
  font-size: var(--text-size-13);
  font-weight: 500;
}

.kpi-cell.is-focus .kpi-value {
  color: var(--color-accent);
}

.kpi-sub {
  font-size: var(--text-size-11);
  color: var(--color-text-muted);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.template-box {
  display: flex;
  flex-direction: column;
  gap: 6px;
}

/* The prompt body is a preview block: L2 muted ground, 1px rule, mono 12px. */
.template-content {
  max-height: 260px;
  overflow: auto;
  white-space: pre-wrap;
  word-break: break-word;
  user-select: text;
}

.schedule-summary-bar {
  margin-top: 12px;
  padding-top: 12px;
  border-top: 1px solid var(--color-border);
}

.summary-line {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
  font-size: var(--text-size-12);
}

.summary-term {
  font-weight: 500;
  color: var(--color-text);
}

.cron-chip {
  padding: 0 6px;
  height: 18px;
  line-height: 16px;
  border: 1px solid var(--color-border-strong);
  border-radius: var(--radius);
  background: var(--color-surface-muted);
  font-size: var(--text-size-11);
  color: var(--color-text);
}

.head-actions {
  display: flex;
  align-items: center;
  gap: 8px;
}

.cell-muted {
  color: var(--color-text-muted);
}

.session-id-chip {
  padding: 0 6px;
  height: 18px;
  line-height: 16px;
  display: inline-block;
  border: 1px solid var(--color-border);
  border-radius: var(--radius);
  background: var(--color-surface-muted);
  font-size: var(--text-size-12);
  color: var(--color-text-muted);
}

.empty-runs-box {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 8px;
  padding: 40px 24px;
  text-align: center;
}

.empty-title {
  margin: 0;
  font-size: var(--text-size-13);
  font-weight: 500;
  color: var(--color-text);
}

.empty-desc {
  margin: 0;
  max-width: 420px;
  font-size: var(--text-size-12);
  line-height: 1.6;
  color: var(--color-text-muted);
}

/* 960px 以下：KPI 条与元数据格折为 2 列（与 .option-card-grid 同律）。 */
@media (max-width: 960px) {
  .task-kpi-strip {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }

  .kpi-cell:nth-child(2) {
    border-right: none;
  }

  .kpi-cell:nth-child(3) {
    border-bottom: 1px solid var(--color-border);
  }

  .task-meta-grid {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
}
</style>
