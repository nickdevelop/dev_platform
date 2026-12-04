<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { ElMessage } from 'element-plus'
import { listAgentBackendModels, type BackendId, type ModelInfo } from '../../api/agents'
import { describeApiError } from '../../api/client'
import type { ScheduleType, Task } from '../../api/tasks'
import { useAgentsStore } from '../../stores/agents'
import { useProjectsStore } from '../../stores/projects'
import { useTasksStore } from '../../stores/tasks'
import EntityFormDialog from '../../shared/components/EntityFormDialog.vue'
import CronBuilder from '../../shared/components/CronBuilder.vue'
import BackendIcon from '../../shared/components/BackendIcon.vue'

const props = defineProps<{
  task?: Task | null
}>()

const emit = defineEmits<{
  close: []
  saved: [task: Task]
}>()

const projectsStore = useProjectsStore()
const agentsStore = useAgentsStore()
const tasksStore = useTasksStore()

const title = ref(props.task?.title ?? '')
const description = ref(props.task?.description ?? '')
const selectedProjectId = ref<number>(props.task?.projectId ?? 0)
const selectedBackend = ref<BackendId | ''>(props.task?.backend ?? '')
const selectedModel = ref(props.task?.model ?? '')
const promptTemplate = ref(props.task?.promptTemplate ?? '')

// Scheduling
const scheduleType = ref<ScheduleType>(props.task?.scheduleType ?? 'manual')
const scheduledAtDate = ref(props.task?.scheduledAt ? props.task.scheduledAt.slice(0, 16) : '')
const cronExpr = ref(props.task?.cronExpr ?? '0 9 * * *')

const models = ref<ModelInfo[]>([])
const loadingModels = ref(false)
const saving = ref(false)

const isEditing = computed(() => !!props.task)

const selectableBackends = computed(() =>
  agentsStore.backends.filter((b) => b.enabled !== false),
)

function backendLabel(value: BackendId | ''): string {
  return backendOptions.value.find((opt) => opt.value === value)?.label ?? String(value)
}

const backendOptions = computed<Array<{ value: BackendId | ''; label: string }>>(() =>
  selectableBackends.value.map((b) => ({ value: b.backend, label: b.label || b.backend })),
)

onMounted(async () => {
  await Promise.all([projectsStore.load(), agentsStore.loadBackends()])

  if (!isEditing.value) {
    if (selectedProjectId.value === 0 && projectsStore.projects.length > 0) {
      selectedProjectId.value = projectsStore.projects[0].id
    }
    if (selectedBackend.value === '' && selectableBackends.value.length > 0) {
      selectedBackend.value = selectableBackends.value[0].backend
    }
  }

  void loadModels()
})

async function loadModels() {
  if (selectedBackend.value === '') {
    models.value = []
    return
  }
  loadingModels.value = true
  try {
    const list = await listAgentBackendModels(selectedBackend.value)
    models.value = list.models.filter((m) => m.enabled !== false)
    if (
      models.value.length > 0 &&
      (!selectedModel.value || !models.value.some((m) => m.id === selectedModel.value))
    ) {
      selectedModel.value = models.value[0].id
    }
  } catch (err) {
    console.error('Failed to load models for backend', err)
  } finally {
    loadingModels.value = false
  }
}

// The catalog is platform-wide, so only a backend change needs a reload.
watch(selectedBackend, () => {
  void loadModels()
})

async function submit() {
  if (!title.value.trim()) {
    ElMessage.warning('请输入任务名称')
    return
  }
  if (!selectedProjectId.value) {
    ElMessage.warning('请选择关联项目')
    return
  }
  if (!selectedBackend.value) {
    ElMessage.warning('请选择 Agent 类型')
    return
  }
  if (!selectedModel.value.trim()) {
    ElMessage.warning('请选择或输入模型')
    return
  }
  if (!promptTemplate.value.trim()) {
    ElMessage.warning('请填写执行提示词模板')
    return
  }

  let scheduledAt: string | undefined
  let scheduleEnabled = false
  let cron: string | undefined

  if (scheduleType.value === 'once') {
    if (!scheduledAtDate.value) {
      ElMessage.warning('请设置定时执行时间')
      return
    }
    const targetDate = new Date(scheduledAtDate.value)
    scheduledAt = targetDate.toISOString()
    scheduleEnabled = true
  } else if (scheduleType.value === 'cron') {
    if (!cronExpr.value.trim()) {
      ElMessage.warning('请输入有效的 Cron 表达式')
      return
    }
    cron = cronExpr.value.trim()
    scheduleEnabled = true
  }

  saving.value = true

  try {
    let savedTask: Task
    if (isEditing.value && props.task) {
      savedTask = await tasksStore.updateTask(props.task.id, {
        title: title.value.trim(),
        description: description.value.trim(),
        projectId: selectedProjectId.value,
        backend: selectedBackend.value,
        model: selectedModel.value.trim(),
        promptTemplate: promptTemplate.value.trim(),
        scheduleType: scheduleType.value,
        scheduledAt,
        cronExpr: cron,
        scheduleEnabled,
      })
    } else {
      savedTask = await tasksStore.createTask({
        title: title.value.trim(),
        description: description.value.trim(),
        taskType: 'standard',
        projectId: selectedProjectId.value,
        backend: selectedBackend.value,
        model: selectedModel.value.trim(),
        promptTemplate: promptTemplate.value.trim(),
        scheduleType: scheduleType.value,
        scheduledAt,
        cronExpr: cron,
        scheduleEnabled,
      })
    }
    emit('saved', savedTask)
  } catch (err: any) {
    ElMessage.error(describeApiError(err) || '保存失败')
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <EntityFormDialog
    :title="isEditing ? '编辑任务模板' : '新建任务模板'"
    :identifier="task?.id ?? null"
    :width="640"
    :save-label="saving ? '保存中…' : '保存修改'"
    :saving="saving"
    @save="submit"
    @cancel="emit('close')"
  >
    <div class="field">
      <label for="dlg-task-title">任务名称 <span class="required-mark">*</span></label>
      <el-input id="dlg-task-title" v-model="title" required placeholder="例如：每日生产服务健康巡检" />
    </div>

    <div class="field">
      <label for="dlg-task-desc">任务描述 (可选)</label>
      <el-input id="dlg-task-desc" v-model="description" placeholder="任务目标与简要说明" />
    </div>

    <div class="field-row">
      <div class="field">
        <label for="dlg-task-project">关联项目 <span class="required-mark">*</span></label>
        <el-select id="dlg-task-project" v-model="selectedProjectId" placeholder="选择项目…">
          <el-option v-for="p in projectsStore.projects" :key="p.id" :value="p.id" :label="p.name" />
        </el-select>
      </div>

      <div class="field">
        <label for="dlg-task-backend">Agent 后端 <span class="required-mark">*</span></label>
        <el-select id="dlg-task-backend" v-model="selectedBackend" placeholder="选择 Agent…">
          <template #label="{ value }">
            <span class="backend-choice">
              <BackendIcon :backend="value" size="sm" />
              {{ backendLabel(value) }}
            </span>
          </template>
          <el-option
            v-for="opt in backendOptions"
            :key="opt.value"
            :value="opt.value"
            :label="opt.label"
          >
            <span class="backend-choice">
              <BackendIcon :backend="opt.value" size="sm" />
              {{ opt.label }}
            </span>
          </el-option>
        </el-select>
      </div>
    </div>

    <div class="field">
      <label for="dlg-task-model">运行模型 <span class="required-mark">*</span></label>
      <div class="model-row">
        <el-select
          v-if="models.length > 0"
          id="dlg-task-model"
          v-model="selectedModel"
          :loading="loadingModels"
          placeholder="选择模型…"
        >
          <el-option v-for="m in models" :key="m.id" :value="m.id" :label="m.name || m.id" />
        </el-select>
        <el-input
          v-else
          id="dlg-task-model"
          v-model="selectedModel"
          placeholder="输入模型标识符，如 claude-3-5-sonnet"
          :disabled="loadingModels"
        />
        <span v-if="loadingModels" class="field-hint">加载模型列表中…</span>
      </div>
    </div>

    <div class="field">
      <label for="dlg-task-prompt">执行提示词模板 <span class="required-mark">*</span></label>
      <el-input
        id="dlg-task-prompt"
        v-model="promptTemplate"
        type="textarea"
        :rows="4"
        resize="vertical"
        placeholder="每次启动执行会话时发送给 Agent 的任务提示词模板…"
      />
    </div>

    <div class="field">
      <span class="field-label">执行方式选项</span>
      <el-radio-group v-model="scheduleType" class="schedule-radios">
        <el-radio value="manual">手动执行</el-radio>
        <el-radio value="once">定时执行</el-radio>
        <el-radio value="cron">周期执行 (Cron)</el-radio>
      </el-radio-group>
    </div>

    <div v-if="scheduleType === 'once'" class="field schedule-subfield">
      <label for="dlg-task-time">触发时间点 <span class="required-mark">*</span></label>
      <el-input id="dlg-task-time" v-model="scheduledAtDate" type="datetime-local" required />
    </div>

    <div v-if="scheduleType === 'cron'" class="field schedule-subfield">
      <CronBuilder id="dlg-task-cron" v-model="cronExpr" />
    </div>
  </EntityFormDialog>
</template>

<style scoped>
/* entity-editor.css owns the field/label rhythm; this only lays out the pair
   rows and the L2 schedule inset. */
.field-row {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 12px;
}

.field-label {
  font-size: var(--text-size-12);
  font-weight: 500;
  color: var(--color-text);
}

.required-mark {
  color: var(--color-danger);
}

.model-row {
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.backend-choice {
  display: inline-flex;
  align-items: center;
  gap: 6px;
}

.schedule-radios {
  display: flex;
  align-items: center;
  gap: 16px;
}

.schedule-subfield {
  padding: 10px 14px;
  border: 1px solid var(--color-border);
  border-radius: var(--radius);
  background: var(--color-surface-muted);
}

@media (max-width: 640px) {
  .field-row {
    grid-template-columns: minmax(0, 1fr);
  }
}
</style>
