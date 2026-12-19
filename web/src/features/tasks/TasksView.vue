<script setup lang="ts">
// Task workspace view: coordinates task creation, task detail display,
// and empty state guidance based on the active route.
import { computed, onMounted, watch } from 'vue'
import { ArrowRight, Calendar, Clock, Comment, Plus } from '@element-plus/icons-vue'
import { useRoute, useRouter } from 'vue-router'
import { useProjectsStore } from '../../stores/projects'
import { useTasksStore } from '../../stores/tasks'
import TaskCreatePanel from './TaskCreatePanel.vue'
import TaskDetailView from './TaskDetailView.vue'
import TasksSidebar from './TasksSidebar.vue'

const route = useRoute()
const router = useRouter()
const tasksStore = useTasksStore()
const projectsStore = useProjectsStore()

onMounted(async () => {
  await Promise.all([projectsStore.load(), tasksStore.loadTasks()])
})

const isNewRoute = computed(() => route.name === 'task-new')

const activeTaskId = computed<number | null>(() => {
  if (isNewRoute.value) return null
  if (route.params.taskId !== undefined) {
    const id = Number(route.params.taskId)
    return isNaN(id) ? null : id
  }
  // When visiting /tasks directly, fall back to first task if available
  return tasksStore.tasks.length > 0 ? tasksStore.tasks[0].id : null
})

// Auto-navigate to first task if on plain /tasks route and tasks exist
watch(
  [() => route.name, () => tasksStore.tasks.length],
  ([routeName, count]) => {
    if (routeName === 'tasks' && count > 0 && !isNewRoute.value) {
      const firstId = tasksStore.tasks[0].id
      void router.replace({ name: 'task-detail', params: { taskId: firstId } })
    }
  },
  { immediate: true },
)

function onTaskCreated(taskId: number) {
  void router.push({ name: 'task-detail', params: { taskId } })
}

function onTaskDeleted() {
  if (tasksStore.tasks.length > 0) {
    void router.push({ name: 'task-detail', params: { taskId: tasksStore.tasks[0].id } })
  } else {
    void router.push({ name: 'tasks' })
  }
}

function onCancelCreate() {
  if (tasksStore.tasks.length > 0) {
    void router.push({ name: 'task-detail', params: { taskId: tasksStore.tasks[0].id } })
  } else {
    void router.push({ name: 'tasks' })
  }
}
</script>

<template>
  <main class="tasks-workbench" data-test="tasks-workbench">
    <!-- Top Unified Page Header (matches v4 prototype & Type 04 baseline) -->
    <header class="page-header">
      <div class="page-header-left">
        <div class="page-title-row">
          <h1 class="page-title">任务管理</h1>
          <el-tag type="primary" disable-transitions>定时 / 自动化任务</el-tag>
        </div>
        <p class="page-subtitle">将 Agent 会话模板化并按需、定时或 Cron 周期自动执行</p>
      </div>

      <div class="page-header-actions">
        <el-button
          v-if="isNewRoute"
          data-test="btn-header-cancel-task"
          @click="onCancelCreate"
        >
          返回详情
        </el-button>
        <el-button
          v-else
          type="primary"
          :icon="Plus"
          data-test="btn-header-new-task"
          @click="router.push({ name: 'task-new' })"
        >
          新建任务
        </el-button>
      </div>
    </header>

    <!-- Master-Detail Horizontal Split -->
    <div class="tasks-master-detail">
      <aside class="tasks-master-col" aria-label="任务列表栏" data-test="tasks-master-col">
        <TasksSidebar :hide-create-button="true" />
      </aside>

      <div class="tasks-detail-col" data-test="tasks-detail-col">
        <!-- 1. Task Creation Panel -->
        <template v-if="isNewRoute">
          <TaskCreatePanel
            @created="onTaskCreated"
            @cancel="onCancelCreate"
          />
        </template>

        <!-- 2. Task Detail View -->
        <template v-else-if="activeTaskId">
          <TaskDetailView
            :task-id="activeTaskId"
            :embedded="true"
            @deleted="onTaskDeleted"
          />
        </template>

        <!-- 3. Empty workbench: the Type 05 focused card on the L0 stage -->
        <template v-else>
          <div class="focused-stage" data-test="empty-workbench">
          <div class="focused-card focused-card--wide">
            <header class="focused-card-head">
              <span class="stage-glyph" aria-hidden="true">
                <svg viewBox="0 0 16 16" width="18" height="18" fill="none" stroke="currentColor" stroke-width="1.8">
                  <circle cx="8" cy="8" r="6" />
                  <polyline points="8 4.5 8 8 10.5 9.5" />
                </svg>
              </span>
              <span class="stage-tag">自动化会话中枢</span>
              <h1 class="stage-title">任务中心</h1>
              <p class="stage-desc">
                任务模块支持将 Agent 会话配置为可复用的模板，支持手动触发、未来时间点定时执行或标准 Cron 周期性自动化循环运行。
              </p>
            </header>

            <div class="focused-card-body">
              <div class="option-card-grid feature-grid">
                <div class="option-card-item feature-card">
                  <span class="feature-title"><el-icon :size="13"><Calendar /></el-icon>会话模板化</span>
                  <p class="feature-desc">预设项目环境、模型与提示词规则，保障多轮执行的稳定性与一致性。</p>
                </div>
                <div class="option-card-item feature-card">
                  <span class="feature-title"><el-icon :size="13"><Clock /></el-icon>灵活调度策略</span>
                  <p class="feature-desc">支持手动单次、指定未来时刻运行，或按 Cron 表达式定期巡检。</p>
                </div>
                <div class="option-card-item feature-card">
                  <span class="feature-title"><el-icon :size="13"><Comment /></el-icon>独立运行记录</span>
                  <p class="feature-desc">每次执行自动生成完整对话历史与状态沉淀，随时回溯与介入操作。</p>
                </div>
              </div>
            </div>

            <footer class="stage-footer">
              <span>创建后即可在列表中直接执行与排期监控</span>
              <el-button type="primary" size="small" :icon="ArrowRight" data-test="btn-create-first-task" @click="router.push({ name: 'task-new' })">
                创建第一个任务
              </el-button>
            </footer>
          </div>
        </div>
        </template>
      </div>
    </div>
  </main>
</template>

<style scoped>
@import './tasks-view.css';

.tasks-master-col {
  width: 270px;
  flex: 0 0 270px;
  height: 100%;
  min-height: 0;
  display: flex;
  flex-direction: column;
  background: var(--color-surface);
  border-right: 1px solid var(--color-border);
  overflow: hidden;
}

.tasks-detail-col {
  flex: 1 1 0;
  min-width: 0;
  min-height: 0;
  height: 100%;
  display: flex;
  flex-direction: column;
  overflow: hidden;
}

/* The L2 head of the focused card: glyph, tag, 20px title, 12px desc. */
.stage-glyph {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 34px;
  height: 34px;
  margin-bottom: 10px;
  border: 1px solid var(--color-border);
  border-radius: var(--radius);
  background: var(--color-surface);
  color: var(--color-accent);
}

.stage-tag {
  display: block;
  font-size: var(--text-size-12);
  font-weight: 500;
  color: var(--color-text);
}

.stage-title {
  margin: 8px 0 0;
  font-size: var(--text-size-20);
  font-weight: 600;
  letter-spacing: -0.012em;
  line-height: 1.3;
  color: var(--color-text);
}

.stage-desc {
  margin: 4px 0 0;
  font-size: var(--text-size-12);
  line-height: 1.6;
  color: var(--color-text-muted);
}

/* The feature trio rides the shared 3-column option-card grid. */
.feature-grid {
  grid-template-columns: repeat(3, minmax(0, 1fr));
}

.feature-card {
  gap: 6px;
}

.feature-title {
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: var(--text-size-12);
  font-weight: 600;
  color: var(--color-text);
}

.feature-desc {
  margin: 0;
  font-size: var(--text-size-11);
  line-height: 1.6;
  color: var(--color-text-muted);
}

.stage-footer {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 10px 16px;
  border-top: 1px solid var(--color-border);
  background: var(--color-surface-muted);
  font-size: var(--text-size-11);
  color: var(--color-text-muted);
}

@media (max-width: 960px) {
  .feature-grid {
    grid-template-columns: minmax(0, 1fr);
  }
}
</style>
