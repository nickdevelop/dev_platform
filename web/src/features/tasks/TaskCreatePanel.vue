<script setup lang="ts">
// Task Creation Panel: structured with clean session template fields,
// task type selector and execution mode configuration.
import { computed, onMounted, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { ElMessage } from 'element-plus'
import { Close } from '@element-plus/icons-vue'
import type { BackendId } from '../../api/agents'
import type { ScheduleType } from '../../api/tasks'
import ModelSelect from '../../shared/components/ModelSelect.vue'
import { useAgentsStore } from '../../stores/agents'
import { useProjectsStore } from '../../stores/projects'
import { usePromptsStore } from '../../stores/prompts'
import { useTasksStore } from '../../stores/tasks'
import { useDraftsStore } from '../../stores/drafts'
import CronBuilder from '../../shared/components/CronBuilder.vue'
import BackendIcon from '../../shared/components/BackendIcon.vue'

const props = defineProps<{
  initialProjectId?: number
}>()

const emit = defineEmits<{
  created: [taskId: number]
  cancel: []
}>()

const router = useRouter()
const agentsStore = useAgentsStore()
const projectsStore = useProjectsStore()
const promptsStore = usePromptsStore()
const tasksStore = useTasksStore()
const draftsStore = useDraftsStore()

const draft = draftsStore.taskCreateDraft

// Basic Task Info
const title = ref(draft.title ?? '')
const description = ref(draft.description ?? '')

// Template / Session Info
const selectedProjectId = ref<number | null>(
  props.initialProjectId ?? (draft.projectId !== null && draft.projectId !== undefined ? Number(draft.projectId) : null),
)
const selectedBackend = ref<BackendId | ''>(draft.backend ?? '')
const selectedModel = ref(draft.model ?? '')
const modelOk = ref(false)
const promptText = ref(draft.promptText ?? '')
const selectedPromptId = ref<number | ''>(draft.promptId ?? '')

// Execution Mode / Schedule Info
const scheduleType = ref<ScheduleType>(draft.scheduleType ?? 'manual')
const scheduledAtDate = ref(draft.scheduledAtDate ?? '')
const cronShortcut = ref(draft.cronShortcut ?? 'custom')
const customCronExpr = ref(draft.customCronExpr ?? '0 9 * * *')

watch(
  [
    title,
    description,
    selectedProjectId,
    selectedBackend,
    selectedModel,
    promptText,
    selectedPromptId,
    scheduleType,
    scheduledAtDate,
    cronShortcut,
    customCronExpr,
  ],
  () => {
    draftsStore.setTaskCreateDraft({
      taskType: 'standard',
      title: title.value,
      description: description.value,
      projectId: selectedProjectId.value,
      backend: selectedBackend.value,
      model: selectedModel.value,
      promptText: promptText.value,
      promptId: selectedPromptId.value,
      scheduleType: scheduleType.value,
      scheduledAtDate: scheduledAtDate.value,
      cronShortcut: cronShortcut.value,
      customCronExpr: customCronExpr.value,
    })
  },
)

const creating = ref(false)
const initializing = ref(true)

const selectableBackends = computed(() =>
  agentsStore.backends.filter((entry) => entry.enabled !== false),
)

const selectedCapabilities = computed(() =>
  selectedBackend.value === '' ? null : agentsStore.capabilitiesFor(selectedBackend.value),
)

const selectedPrompt = computed(() =>
  selectedPromptId.value !== '' ? promptsStore.byId(Number(selectedPromptId.value)) ?? null : null,
)

// Synchronize cron shortcut with customCronExpr
watch(cronShortcut, (val) => {
  if (val === 'hourly') {
    customCronExpr.value = '0 * * * *'
  } else if (val === 'daily_9am') {
    customCronExpr.value = '0 9 * * *'
  } else if (val === 'weekly_mon') {
    customCronExpr.value = '0 9 * * 1'
  }
})

onMounted(async () => {
  await Promise.all([
    projectsStore.load(),
    agentsStore.loadBackends(),
    promptsStore.loadPrompts(),
  ])

  if (!selectedProjectId.value && projectsStore.projects.length > 0) {
    selectedProjectId.value = projectsStore.projects[0].id
  }
  if (selectedBackend.value === '' && selectableBackends.value.length > 0) {
    selectedBackend.value = selectableBackends.value[0].backend
  }

  // Clear expired schedule time from persisted draft
  if (scheduledAtDate.value) {
    const t = new Date(scheduledAtDate.value).getTime()
    if (isNaN(t) || t <= Date.now()) {
      scheduledAtDate.value = ''
    }
  }
  initializing.value = false
})

function selectBackend(backend: BackendId) {
  if (!agentsStore.backendEnabledFor(backend)) return
  if (selectedBackend.value === backend) return
  selectedBackend.value = backend
  selectedModel.value = ''
  modelOk.value = false
}

function onPromptTemplateChange() {
  if (selectedPrompt.value) {
    // If user prompt hasn't been edited, fill with template content
    if (!promptText.value.trim()) {
      promptText.value = selectedPrompt.value.content
    }
  }
}

async function handleCreateTask() {
  if (initializing.value) {
    ElMessage.warning('配置正在加载中，请稍候…')
    return
  }
  if (!title.value.trim()) {
    ElMessage.warning('请输入任务名称')
    return
  }
  if (!selectedProjectId.value) {
    ElMessage.warning('请选择关联项目')
    return
  }

  // Validate schedule settings
  let scheduledAt: string | undefined
  let cronExpr: string | undefined
  let scheduleEnabled = false

  if (scheduleType.value === 'once') {
    if (!scheduledAtDate.value) {
      ElMessage.warning('请选择定时执行的具体时间')
      return
    }
    const targetDate = new Date(scheduledAtDate.value)
    if (isNaN(targetDate.getTime()) || targetDate.getTime() <= Date.now()) {
      ElMessage.warning('定时执行时间已过期，请选择未来的时间点')
      return
    }
    scheduledAt = targetDate.toISOString()
    scheduleEnabled = true
  } else if (scheduleType.value === 'cron') {
    if (!customCronExpr.value.trim()) {
      ElMessage.warning('请输入有效的 Cron 表达式')
      return
    }
    cronExpr = customCronExpr.value.trim()
    scheduleEnabled = true
  }

  // Standard Session Template Task Creation
  if (!selectedBackend.value) {
    ElMessage.warning('请选择 Agent 后端')
    return
  }
  if (selectedCapabilities.value?.modelSelection && !selectedModel.value) {
    ElMessage.warning('请选择使用的模型')
    return
  }
  if (!promptText.value.trim() && !selectedPrompt.value) {
    ElMessage.warning('请填写执行提示词模板')
    return
  }

  // The textarea is the task's prompt. Selecting a preset seeds it; the user
  // may edit it freely. There is no placeholder substitution.
  const finalPrompt = selectedPrompt.value
    ? promptText.value.trim() || selectedPrompt.value.content
    : promptText.value.trim()

  creating.value = true

  try {
    const created = await tasksStore.createTask({
      title: title.value.trim(),
      description: description.value.trim(),
      taskType: 'standard',
      projectId: selectedProjectId.value,
      backend: selectedBackend.value,
      model: selectedModel.value || 'default',
      promptTemplate: finalPrompt,
      scheduleType: scheduleType.value,
      scheduledAt,
      cronExpr,
      scheduleEnabled,
    })

    emit('created', created.id)
    draftsStore.clearTaskCreateDraft()
  } catch (err: any) {
    ElMessage.error(err.message || '创建任务失败')
  } finally {
    creating.value = false
  }
}
</script>

<template>
  <div class="task-create-container" data-test="task-create-panel">
    <div class="create-card form-measure">
      <!-- Header -->
      <header class="create-header">
        <div class="header-titles">
          <h1 class="page-title">新建任务</h1>
          <p class="page-subtitle">配置自动化会话模板与排期调度策略</p>
        </div>
        <el-button link size="small" :icon="Close" title="取消" aria-label="关闭面板" @click="emit('cancel')" />
      </header>

      <form class="create-form" @submit.prevent="handleCreateTask">
        <!-- 1. Basic Info -->
        <div class="form-section">
          <span class="form-section-title">基本信息</span>
          <div class="form-group">
            <label for="task-title">
              任务名称 <span class="required-mark">*</span>
            </label>
            <el-input
              id="task-title"
              v-model="title"
              placeholder="例如：每日生产服务健康巡检与错误汇总"
              required
            />
          </div>
          <div class="form-group">
            <label for="task-desc">
              任务描述 (可选)
            </label>
            <el-input
              id="task-desc"
              v-model="description"
              placeholder="简要说明此任务的目的、触发背景或交付物"
            />
          </div>
        </div>

        <!-- 2. Session Template Configuration -->
        <div class="form-section">
          <span class="form-section-title">会话执行模板</span>

          <!-- Project Selector -->
          <div class="form-group">
            <label for="project-select">
              关联项目 <span class="required-mark">*</span>
            </label>
            <el-select id="project-select" v-model="selectedProjectId" placeholder="请选择项目…">
              <el-option
                v-for="p in projectsStore.projects ?? []"
                :key="p.id"
                :value="p.id"
                :label="`${p.name} (${p.path})`"
              />
            </el-select>
          </div>

          <!-- Agent Backend -->
          <div class="form-group">
            <label>
              Agent 后端 <span class="required-mark">*</span>
            </label>
            <div class="backend-switch" role="radiogroup">
              <button
                v-for="b in selectableBackends"
                :key="b.backend"
                type="button"
                role="radio"
                class="backend-option"
                :class="{ 'is-selected': selectedBackend === b.backend }"
                :aria-checked="selectedBackend === b.backend"
                @click="selectBackend(b.backend)"
              >
                <BackendIcon :backend="b.backend" size="sm" />
                <span class="backend-name">{{ b.label || b.backend }}</span>
              </button>
            </div>
          </div>

          <!-- Model Select -->
          <div
            v-if="selectedCapabilities?.modelSelection && selectedBackend !== ''"
            class="form-group"
          >
            <label>
              运行模型 <span class="required-mark">*</span>
            </label>
            <div class="model-select-wrapper">
              <ModelSelect
                v-model="selectedModel"
                :key="selectedBackend"
                :backend="selectedBackend"
                :model-selection="true"
                @status="modelOk = $event"
              />
            </div>
          </div>

          <!-- Prompt Preset -->
          <div class="form-group">
            <label for="prompt-select">
              预设提示词模板 (可选)
            </label>
            <el-select id="prompt-select" v-model="selectedPromptId" @change="onPromptTemplateChange">
              <el-option :value="''" label="不使用预设模板（直接在下方输入）" />
              <el-option
                v-for="p in promptsStore.prompts"
                :key="p.id"
                :value="p.id"
                :label="p.description ? `${p.name} (${p.description})` : p.name"
              />
            </el-select>
          </div>

          <!-- Prompt Template Textarea -->
          <div class="form-group">
            <label for="task-prompt">
              执行提示词模板 <span class="required-mark">*</span>
              <span class="label-hint">（每次执行此任务时，Agent 将使用该提示词开启新会话）</span>
            </label>
            <el-input
              id="task-prompt"
              v-model="promptText"
              type="textarea"
              :rows="5"
              resize="vertical"
              placeholder="详细描述任务要求、执行步骤与产出规范…"
            />
          </div>
        </div>

        <!-- 4. Execution Mode Options -->
        <div class="form-section">
          <span class="form-section-title">执行方式选项</span>
          <div class="schedule-mode-grid">
            <div
              class="mode-card"
              :class="{ 'is-selected': scheduleType === 'manual' }"
              @click="scheduleType = 'manual'"
            >
              <input
                v-model="scheduleType"
                type="radio"
                value="manual"
                class="sr-only"
              />
              <div class="mode-header">
                <svg viewBox="0 0 16 16" width="13" height="13" fill="none" stroke="currentColor" stroke-width="1.8">
                  <polygon points="5 3 13 8 5 13 5 3" />
                </svg>
                <span>手动执行</span>
              </div>
              <p class="mode-desc">仅在任务创建完成后，由人工在任务详情页点击按钮立即触发。</p>
            </div>

            <div
              class="mode-card"
              :class="{ 'is-selected': scheduleType === 'once' }"
              @click="scheduleType = 'once'"
            >
              <input
                v-model="scheduleType"
                type="radio"
                value="once"
                class="sr-only"
              />
              <div class="mode-header">
                <svg viewBox="0 0 16 16" width="13" height="13" fill="none" stroke="currentColor" stroke-width="1.8">
                  <circle cx="8" cy="8" r="6" />
                  <polyline points="8 4.5 8 8 10.5 9.5" />
                </svg>
                <span>定时执行 (单次)</span>
              </div>
              <p class="mode-desc">在设定的未来时间点自动启动并执行一次任务会话。</p>
            </div>

            <div
              class="mode-card"
              :class="{ 'is-selected': scheduleType === 'cron' }"
              @click="scheduleType = 'cron'"
            >
              <input
                v-model="scheduleType"
                type="radio"
                value="cron"
                class="sr-only"
              />
              <div class="mode-header">
                <svg viewBox="0 0 16 16" width="13" height="13" fill="none" stroke="currentColor" stroke-width="1.8">
                  <path d="M2.5 8a5.5 5.5 0 0 1 9.4-3.9L13.5 6" />
                  <polyline points="13.5 2.5 13.5 6 10 6" />
                  <path d="M13.5 8a5.5 5.5 0 0 1-9.4 3.9L2.5 10" />
                  <polyline points="2.5 13.5 2.5 10 6 10" />
                </svg>
                <span>周期执行 (Cron)</span>
              </div>
              <p class="mode-desc">按照预设周期或 Cron 表达式自动循环执行任务并沉淀历史。</p>
            </div>
          </div>

          <!-- Once config -->
          <div v-if="scheduleType === 'once'" class="schedule-config-box">
            <label for="schedule-datetime">
              定时触发时间 <span class="required-mark">*</span>
            </label>
            <el-input id="schedule-datetime" v-model="scheduledAtDate" type="datetime-local" required />
          </div>

          <!-- Cron config -->
          <div v-if="scheduleType === 'cron'" class="schedule-config-box">
            <CronBuilder id="cron-expr" v-model="customCronExpr" />
          </div>
        </div>

        <!-- Actions -->
        <div class="form-actions">
          <el-button class="btn-cancel" @click="emit('cancel')">取消</el-button>
          <el-button
            native-type="submit"
            type="primary"
            class="btn-submit"
            :loading="creating"
          >
            {{ creating ? '创建中…' : '创建任务' }}
          </el-button>
        </div>
      </form>
    </div>
  </div>
</template>

<style scoped>
@import './tasks-view.css';
</style>
