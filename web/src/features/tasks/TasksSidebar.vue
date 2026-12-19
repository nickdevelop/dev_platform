<script setup lang="ts">
// The task center's middle column: the task list and its filters.
// Selecting a task navigates to the task-detail route; clicking "新建" navigates to task-new.
import { computed, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { Plus, Search } from '@element-plus/icons-vue'
import type { Task, TaskType } from '../../api/tasks'
import { useOpenTabsStore } from '../../stores/openTabs'
import { useProjectsStore } from '../../stores/projects'
import { useTasksStore } from '../../stores/tasks'
import {
  getRunStatusLabel,
  getRunStatusTagType,
  getScheduleTypeLabel,
  getTaskTypeLabel,
} from './status'

const props = withDefaults(
  defineProps<{
    hideCreateButton?: boolean
  }>(),
  {
    hideCreateButton: false,
  },
)

const route = useRoute()
const router = useRouter()
const tasksStore = useTasksStore()
const projectsStore = useProjectsStore()
const openTabs = useOpenTabsStore()

const searchKeyword = ref('')
const selectedProjectFilter = ref<string>('all')
const selectedTypeFilter = ref<string>('all')

const projectFilterOptions = computed(() => {
  const items: Array<{ value: string; label: string }> = [{ value: 'all', label: '全部项目' }]
  const list = Array.isArray(projectsStore.projects) ? projectsStore.projects : []
  for (const p of list) {
    items.push({ value: String(p.id), label: p.name })
  }
  return items
})

const typeFilterOptions = computed<Array<{ value: string; label: string }>>(() => [
  { value: 'all', label: '全部任务' },
  { value: 'standard', label: '普通任务' },
])

onMounted(async () => {
  await Promise.all([tasksStore.loadTasks(), projectsStore.load()])
})

const isNewRoute = computed(() => route.name === 'task-new')

const activeTaskId = computed<number | null>(() => {
  if (isNewRoute.value) return null
  return route.params.taskId === undefined ? null : Number(route.params.taskId)
})

const filteredTasks = computed(() => {
  return tasksStore.tasks.filter((t) => {
    if (searchKeyword.value.trim()) {
      const q = searchKeyword.value.trim().toLowerCase()
      const matchTitle = t.title.toLowerCase().includes(q)
      const matchDesc = t.description?.toLowerCase().includes(q)
      if (!matchTitle && !matchDesc) return false
    }
    if (selectedProjectFilter.value !== 'all' && String(t.projectId) !== selectedProjectFilter.value) {
      return false
    }
    if (selectedTypeFilter.value !== 'all' && t.taskType !== selectedTypeFilter.value) {
      return false
    }
    return true
  })
})

// Update tab strip title with readable task name
watch(
  () => tasksStore.tasks.map((entry) => `${entry.id}:${entry.title}`).join(','),
  () => {
    for (const task of tasksStore.tasks) {
      openTabs.updateTaskTitle(task.id, task.title)
    }
  },
)

function selectTask(id: number) {
  void router.push({ name: 'task-detail', params: { taskId: id } })
}

function openCreateView() {
  void router.push({ name: 'task-new' })
}

function getProjectName(pid: number) {
  return projectsStore.byId(pid)?.name ?? `项目 #${pid}`
}
</script>

<template>
  <div class="tasks-sidebar sidebar-panel" aria-label="任务列表">
    <!-- Top dedicated action button (hidden when hosted in TasksView with top header button) -->
    <div v-if="!props.hideCreateButton" class="sidebar-actions">
      <el-button
        type="primary"
        size="small"
        :icon="Plus"
        class="new-task-btn"
        data-test="btn-new-task"
        title="新建定时或流式任务"
        @click="openCreateView"
      >
        新建任务
      </el-button>
    </div>

    <!-- Search input with inset magnifier -->
    <div class="sidebar-search-bar">
      <el-input
        v-model="searchKeyword"
        class="search-input sidebar-search-input"
        size="small"
        :prefix-icon="Search"
        clearable
        placeholder="搜索任务名称或描述"
        aria-label="搜索任务名称或描述"
      />
    </div>

    <!-- Filter dropdowns -->
    <div class="sidebar-filters">
      <el-select
        v-model="selectedProjectFilter"
        class="filter-select project-filter"
        size="small"
        aria-label="按项目筛选"
        placeholder="全部项目"
      >
        <el-option
          v-for="opt in projectFilterOptions"
          :key="String(opt.value)"
          :value="opt.value"
          :label="opt.label"
        />
      </el-select>

      <el-select
        v-model="selectedTypeFilter"
        class="filter-select type-filter"
        size="small"
        aria-label="按任务类型筛选"
        placeholder="全部类型"
      >
        <el-option
          v-for="opt in typeFilterOptions"
          :key="String(opt.value)"
          :value="opt.value"
          :label="opt.label"
        />
      </el-select>
    </div>

    <!-- Task list items -->
    <div class="task-list sidebar-list-container" role="list">
      <p v-if="filteredTasks.length === 0" class="empty-list sidebar-empty">
        {{ searchKeyword.trim() ? '暂无匹配任务' : '暂无任务，点击上方新建' }}
      </p>

      <div
        v-for="t in filteredTasks"
        :key="t.id"
        class="task-card sidebar-card"
        :class="[
          { active: activeTaskId === t.id },
          `status-${t.lastRunStatus || 'idle'}`
        ]"
        data-test="task-card"
        tabindex="0"
        role="button"
        :aria-label="t.title"
        @click="selectTask(t.id)"
        @keydown.enter.prevent="selectTask(t.id)"
        @keydown.space.prevent="selectTask(t.id)"
      >
        <!-- Row 1: Title + Status Pill -->
        <div class="task-row-top sidebar-card-row-top">
          <span class="task-title sidebar-card-title" :title="t.title">{{ t.title }}</span>
          <el-tag class="status-badge" :type="getRunStatusTagType(t.lastRunStatus)" disable-transitions>
            {{ getRunStatusLabel(t.lastRunStatus) }}
          </el-tag>
        </div>

        <!-- Row 2: Type pill, Project name & Schedule tag -->
        <div class="task-row-bottom sidebar-card-row-bottom">
          <div class="flex items-center gap-1.5 min-w-0 overflow-hidden">
            <el-tag class="type-pill" :type="t.taskType === 'flow' ? 'primary' : 'info'" disable-transitions>
              {{ getTaskTypeLabel(t.taskType) }}
            </el-tag>
            <span class="meta-project sidebar-card-meta" :title="getProjectName(t.projectId)">
              {{ getProjectName(t.projectId) }}
            </span>
          </div>

          <div class="flex items-center gap-1 shrink-0">
            <span
              v-if="t.scheduleEnabled && t.scheduleType === 'cron'"
              class="schedule-tag"
              :title="`Cron: ${t.cronExpr}`"
            >
              <svg viewBox="0 0 16 16" width="10" height="10" fill="none" stroke="currentColor" stroke-width="1.8" aria-hidden="true">
                <circle cx="8" cy="8" r="6" />
                <polyline points="8 4.5 8 8 10.5 9.5" />
              </svg>
              <span>{{ t.cronExpr }}</span>
            </span>
            <span v-else class="meta-schedule">
              {{ getScheduleTypeLabel(t.scheduleType) }}
            </span>
          </div>
        </div>
      </div>
    </div>
  </div>
</template>

<style scoped>
@import './tasks-view.css';
</style>
