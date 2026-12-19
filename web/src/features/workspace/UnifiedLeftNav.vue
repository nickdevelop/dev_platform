<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ElMessageBox } from 'element-plus'
import {
  Clock,
  Connection,
  Fold,
  Grid,
  Notebook,
  Plus,
  Search,
  Setting,
  SwitchButton,
  User,
} from '@element-plus/icons-vue'
import { useSessionsStore } from '../../stores/sessions'
import { useInteractionsStore } from '../../stores/interactions'
import { useTasksStore } from '../../stores/tasks'
import { useMcpStore } from '../../stores/mcp'
import { useAgentsStore } from '../../stores/agents'
import { useDesktopConnection } from '../../shared/desktop'
import RunningIndicator from '../../shared/components/RunningIndicator.vue'
import ProjectTree from '../projects/ProjectTree.vue'

const props = defineProps<{
  activeProjectId: number | null
  activeSessionId: string | null
  width: number
  isResizing?: boolean
}>()

const emit = defineEmits<{
  collapse: []
  'open-settings': [tab?: string]
  'open-projects-management': []
  'select-session': [projectId: number, sessionId: string]
  'new-session': [projectId?: number]
  'delete-session': [projectId: number, sessionId: string]
  'open-project-settings': [projectId: number]
  logout: []
  'resize-start': [event: MouseEvent]
  'resize-reset': []
}>()

const route = useRoute()
const router = useRouter()
const sessionsStore = useSessionsStore()
const interactionsStore = useInteractionsStore()
const tasksStore = useTasksStore()
const mcpStore = useMcpStore()
const agentsStore = useAgentsStore()

const {
  isDesktop,
  status: desktopStatus,
  connections,
  openTarget,
} = useDesktopConnection()

const showAllRecent = ref(false)
const search = ref('')
const connPopoverOpen = ref(false)

const SHOW_TASK_SESSIONS_STORAGE_KEY = 'dev-platform-show-task-sessions'
const showTaskSessions = ref(false)
try {
  const saved = localStorage.getItem(SHOW_TASK_SESSIONS_STORAGE_KEY)
  if (saved !== null) {
    showTaskSessions.value = saved === 'true'
  }
} catch {
  showTaskSessions.value = false
}

function onShowTaskSessionsChange(val: boolean | string | number) {
  showTaskSessions.value = Boolean(val)
  try {
    localStorage.setItem(SHOW_TASK_SESSIONS_STORAGE_KEY, String(showTaskSessions.value))
  } catch {
    // Persistence is best-effort only.
  }
}

onMounted(() => {
  void sessionsStore.loadRecentSessions({ limit: 20, includeRunning: true })
  if (tasksStore.tasks.length === 0) {
    void tasksStore.loadTasks()
  }
  if (mcpStore.overview === null && !mcpStore.loading) {
    void mcpStore.loadOverview()
  }
})

// Active route checks for the 5 primary entries
const isNewSessionActive = computed(
  () => route?.name === 'session-new' || route?.name === 'session-new-global',
)
const isTasksActive = computed(
  () => route?.meta?.tasks === true || (route?.path?.startsWith('/tasks') ?? false),
)
const isKnowledgeActive = computed(
  () => route?.meta?.knowledge === true || (route?.path?.startsWith('/knowledge') ?? false),
)
const isOrgActive = computed(
  () =>
    route?.meta?.org === true ||
    (route?.path?.startsWith('/org') ?? false) ||
    (route?.path?.startsWith('/groups') ?? false),
)
const isMcpActive = computed(
  () => route?.meta?.mcp === true || (route?.path?.startsWith('/mcp') ?? false),
)

const tasksBadgeCount = computed(() => tasksStore.tasks.length)
const mcpBadgeCount = computed(() => mcpStore.servers.filter((s) => s.enabled).length)

// Live-reconciled recent sessions across projects
const reconciledRecent = computed(() => {
  const list = sessionsStore.recentSessions.map((item) => {
    const liveTurn = sessionsStore.sessionTurns[item.id] ?? item.turn
    const livePerms = interactionsStore.permissions[item.id]?.length
    const liveForms = interactionsStore.forms[item.id]?.length
    const hasLocalSubscription =
      livePerms !== undefined || liveForms !== undefined
    const pending = hasLocalSubscription
      ? (livePerms ?? 0) + (liveForms ?? 0)
      : item.pendingInteractions
    return {
      ...item,
      turn: liveTurn,
      pendingInteractions: pending,
    }
  })

  // Keep running & pending interactions pinned on top in real time
  return [...list].sort((a, b) => {
    const aPin = a.pendingInteractions > 0 || a.turn === 'running'
    const bPin = b.pendingInteractions > 0 || b.turn === 'running'
    if (aPin !== bPin) return aPin ? -1 : 1
    if (aPin && (a.pendingInteractions > 0) !== (b.pendingInteractions > 0)) {
      return a.pendingInteractions > 0 ? -1 : 1
    }
    const bt = Date.parse(b.updatedAt) || 0
    const at = Date.parse(a.updatedAt) || 0
    return bt - at
  })
})

const visibleRecent = computed(() =>
  showAllRecent.value ? reconciledRecent.value : reconciledRecent.value.slice(0, 4),
)

function formatRelativeTime(isoString?: string): string {
  if (!isoString) return ''
  const ts = Date.parse(isoString)
  if (isNaN(ts)) return ''
  const diffSec = Math.max(0, Math.floor((Date.now() - ts) / 1000))
  if (diffSec < 60) return '刚刚'
  const diffMin = Math.floor(diffSec / 60)
  if (diffMin < 60) return `${diffMin}分钟前`
  const diffHour = Math.floor(diffMin / 60)
  if (diffHour < 24) return `${diffHour}小时前`
  const diffDay = Math.floor(diffHour / 24)
  return `${diffDay}天前`
}

function backendDisplayLabel(backend: string, kind?: string): string {
  if (kind === 'collab') return 'AI 团队'
  return agentsStore.backendLabel(backend)
}

function navigateTo(name: string) {
  void router.push({ name })
}

function handleNewSessionClick() {
  emit('new-session', props.activeProjectId ?? undefined)
}

function handleSelectRecent(projectId: number, sessionId: string) {
  emit('select-session', projectId, sessionId)
}

async function handleSwitchConnection(id: string) {
  connPopoverOpen.value = false
  await openTarget(id)
}

function openConnectionsSettings() {
  connPopoverOpen.value = false
  emit('open-settings', 'connections')
}

async function handleLogoutClick() {
  try {
    await ElMessageBox.confirm(
      '退出后将清除当前会话凭证并返回登录页面，后台正在运行的 Agent 任务不会中断。',
      '确认退出登录',
      {
        confirmButtonText: '退出登录',
        cancelButtonText: '取消',
        confirmButtonType: 'danger',
        type: 'warning',
      },
    )
  } catch {
    return
  }
  emit('logout')
}
</script>

<template>
  <aside
    class="unified-left-nav"
    :class="{ 'is-resizing': isResizing }"
    :style="{ width: `${width}px`, flex: `0 0 ${width}px` }"
    aria-label="主导航"
    data-test="unified-left-nav"
  >
    <!-- Brand Header -->
    <div class="left-brand">
      <div class="brand-title">
        <span class="brand-logo" aria-hidden="true">DP</span>
        <span class="brand-name">AI-Dev-Platform</span>
        <el-tag type="info" disable-transitions data-test="env-badge">
          {{ isDesktop ? 'Desktop' : 'Web' }}
        </el-tag>
      </div>
      <el-button
        link
        size="small"
        :icon="Fold"
        title="收起左侧导航栏 (Alt+1)"
        aria-label="收起左侧导航栏"
        data-test="collapse-left-nav-btn"
        @click="emit('collapse')"
      />
    </div>

    <!-- Primary Navigation (5 items) -->
    <nav class="primary-nav" aria-label="功能入口" data-test="primary-nav">
      <button
        type="button"
        class="nav-item is-cta"
        :class="{ active: isNewSessionActive }"
        data-test="nav-new-session"
        @click="handleNewSessionClick"
      >
        <el-icon class="nav-icon"><Plus /></el-icon>
        <span class="nav-label">新建会话</span>
      </button>

      <button
        type="button"
        class="nav-item"
        :class="{ active: isTasksActive }"
        data-test="nav-tasks"
        @click="navigateTo('tasks')"
      >
        <el-icon class="nav-icon"><Clock /></el-icon>
        <span class="nav-label">任务</span>
        <span v-if="tasksBadgeCount > 0" class="nav-badge font-mono">{{ tasksBadgeCount }}</span>
      </button>

      <button
        type="button"
        class="nav-item"
        :class="{ active: isKnowledgeActive }"
        data-test="nav-knowledge"
        @click="navigateTo('knowledge')"
      >
        <el-icon class="nav-icon"><Notebook /></el-icon>
        <span class="nav-label">知识库</span>
      </button>

      <button
        type="button"
        class="nav-item"
        :class="{ active: isOrgActive }"
        data-test="nav-org"
        @click="navigateTo('org-prompts')"
      >
        <el-icon class="nav-icon"><User /></el-icon>
        <span class="nav-label">组织与团队</span>
      </button>

      <button
        type="button"
        class="nav-item"
        :class="{ active: isMcpActive }"
        data-test="nav-mcp"
        @click="navigateTo('mcp-gateway')"
      >
        <el-icon class="nav-icon"><Grid /></el-icon>
        <span class="nav-label">MCP 与技能</span>
        <span v-if="mcpBadgeCount > 0" class="nav-badge font-mono">{{ mcpBadgeCount }}</span>
      </button>
    </nav>

    <!-- Scrollable Middle: Cross-project Recent + Accordion Project Tree -->
    <div class="left-scroll">
      <section class="nav-section" aria-label="最近会话" data-test="recent-sessions-section">
        <div class="section-head">
          <span class="section-title">最近（跨项目）</span>
          <el-button
            v-if="reconciledRecent.length > 4"
            link
            size="small"
            data-test="toggle-more-recent"
            @click="showAllRecent = !showAllRecent"
          >
            {{ showAllRecent ? '收起' : `全部 (${reconciledRecent.length})` }}
          </el-button>
        </div>

        <div v-if="visibleRecent.length === 0" class="recent-empty">
          暂无最近会话
        </div>
        <div v-else class="recent-list">
          <button
            v-for="item in visibleRecent"
            :key="item.id"
            type="button"
            class="recent-row"
            :class="{ active: activeSessionId === item.id }"
            data-test="recent-session-row"
            :data-session-id="item.id"
            @click="handleSelectRecent(item.projectId, item.id)"
          >
            <RunningIndicator v-if="item.turn === 'running' && item.pendingInteractions === 0" />
            <span
              v-else
              class="status-dot-sm"
              :class="item.pendingInteractions > 0 ? 'status-dot-sm--warning' : 'status-dot-sm--muted'"
            />

            <div class="recent-row-main">
              <div class="recent-row-title" :title="item.title || '未命名会话'">
                {{ item.title || '未命名会话' }}
              </div>
              <div class="recent-row-sub">
                <span class="proj-chip">{{ item.projectName }}</span>
                <span aria-hidden="true">·</span>
                <span class="backend-sub">{{ backendDisplayLabel(item.backend, item.kind) }}</span>
              </div>
            </div>

            <el-tag
              v-if="item.pendingInteractions > 0"
              type="warning"
              disable-transitions
              data-test="recent-pending-badge"
            >
              待审批
            </el-tag>
            <el-tag
              v-else-if="item.turn === 'running'"
              type="primary"
              disable-transitions
              data-test="recent-running-badge"
            >
              运行中
            </el-tag>
            <span v-else class="recent-time font-mono">
              {{ formatRelativeTime(item.updatedAt) }}
            </span>
          </button>
        </div>
      </section>

      <section class="nav-section" aria-label="项目列表" data-test="projects-section">
        <div class="section-head">
          <span class="section-title">项目</span>
          <div class="section-head-actions">
            <span class="task-switch-wrap" title="显示任务会话">
              <el-switch
                :model-value="showTaskSessions"
                size="small"
                aria-label="显示任务会话"
                data-test="show-task-sessions"
                @update:model-value="onShowTaskSessionsChange"
              />
            </span>
            <el-button
              link
              size="small"
              data-test="btn-projects-management"
              @click="emit('open-projects-management')"
            >
              管理
            </el-button>
          </div>
        </div>

        <div class="proj-search-wrap">
          <el-input
            v-model="search"
            class="sidebar-search-input"
            size="small"
            :prefix-icon="Search"
            clearable
            placeholder="搜索项目或会话..."
            aria-label="搜索项目或会话"
            data-test="project-search-input"
          />
        </div>

        <ProjectTree
          :active-project-id="activeProjectId"
          :active-session-id="activeSessionId"
          :search="search"
          :show-task-sessions="showTaskSessions"
          @open-settings="emit('open-project-settings', $event)"
          @select-session="(pId, sId) => emit('select-session', pId, sId)"
          @new-session="emit('new-session', $event)"
          @delete-session="(pId, sId) => emit('delete-session', pId, sId)"
        />
      </section>
    </div>

    <!-- Bottom Footer: Settings / Connect / Logout -->
    <div class="left-footer">
      <button
        type="button"
        class="footer-btn"
        title="系统与 AI 能力设置"
        data-test="footer-settings-btn"
        @click="emit('open-settings', 'appearance')"
      >
        <el-icon><Setting /></el-icon>
        <span>设置</span>
      </button>

      <el-popover
        v-if="isDesktop"
        v-model:visible="connPopoverOpen"
        placement="top-start"
        :width="280"
        trigger="click"
        :teleported="false"
      >
        <template #reference>
          <button
            type="button"
            class="footer-btn"
            title="切换本地或远程服务连接"
            data-test="footer-connect-btn"
          >
            <span class="status-dot-sm" />
            <span>连接</span>
          </button>
        </template>

        <div class="conn-popover-body" data-test="conn-popover">
          <div class="conn-popover-head">
            <span class="conn-popover-title">服务连接切换</span>
            <el-button link size="small" @click="openConnectionsSettings">管理</el-button>
          </div>
          <div class="conn-popover-list">
            <button
              v-for="conn in connections"
              :key="conn.id"
              type="button"
              class="conn-row"
              :class="{ active: conn.id === desktopStatus?.activeConnectionId }"
              data-test="conn-option"
              @click="handleSwitchConnection(conn.id)"
            >
              <span
                class="status-dot-sm"
                :class="desktopStatus?.runtimes?.[conn.id]?.state === 'connected' ? '' : 'status-dot-sm--muted'"
              />
              <div class="conn-row-main">
                <div class="conn-row-name">{{ conn.name }}</div>
                <div class="conn-row-sub font-mono">
                  {{ desktopStatus?.runtimes?.[conn.id]?.runningSessions ?? 0 }} 运行中 ·
                  {{ desktopStatus?.runtimes?.[conn.id]?.pendingInteractions ?? 0 }} 待审批
                </div>
              </div>
              <el-tag
                v-if="conn.id === desktopStatus?.activeConnectionId"
                type="primary"
                disable-transitions
              >
                当前
              </el-tag>
            </button>
          </div>
        </div>
      </el-popover>

      <button
        v-else
        type="button"
        class="footer-btn is-disabled"
        disabled
        title="仅桌面客户端支持多连接切换"
        data-test="footer-connect-btn"
      >
        <el-icon><Connection /></el-icon>
        <span>连接</span>
      </button>

      <button
        type="button"
        class="footer-btn is-danger"
        title="退出登录"
        data-test="footer-logout-btn"
        @click="handleLogoutClick"
      >
        <el-icon><SwitchButton /></el-icon>
        <span>退出</span>
      </button>
    </div>

    <!-- Right-edge width resizer -->
    <div
      class="left-nav-resizer"
      data-test="sidebar-resizer"
      title="拖拽调整左栏宽度（双击恢复默认）"
      @mousedown="emit('resize-start', $event)"
      @dblclick="emit('resize-reset')"
    >
      <span class="left-nav-resizer-line" />
    </div>
  </aside>
</template>

<style scoped>
.unified-left-nav {
  position: relative;
  display: flex;
  flex-direction: column;
  height: 100%;
  min-height: 0;
  min-width: 0;
  background: var(--color-surface-muted);
  border-right: 1px solid var(--color-border);
  user-select: none;
}

.left-brand {
  height: 46px;
  padding: 0 10px 0 12px;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  flex-shrink: 0;
}

.brand-title {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
}

.brand-logo {
  width: 24px;
  height: 24px;
  border-radius: var(--radius);
  background: var(--color-primary);
  color: var(--color-on-primary);
  display: grid;
  place-items: center;
  font-weight: 700;
  font-size: var(--text-size-12);
  flex-shrink: 0;
}

.brand-name {
  font-weight: 600;
  font-size: var(--text-size-13);
  color: var(--color-text);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.primary-nav {
  padding: 4px 8px 8px;
  display: flex;
  flex-direction: column;
  gap: 2px;
  border-bottom: 1px solid var(--color-border);
  flex-shrink: 0;
}

.nav-item {
  height: 32px;
  padding: 0 10px;
  border: none;
  background: transparent;
  border-radius: var(--radius);
  display: flex;
  align-items: center;
  gap: 8px;
  cursor: pointer;
  color: var(--color-text);
  font-size: var(--text-size-13);
  text-align: left;
  width: 100%;
  transition: background-color 0.12s ease-out, color 0.12s ease-out;
}

.nav-item:hover {
  background: var(--color-surface);
}

.nav-item.active {
  background: var(--color-primary-soft);
  color: var(--color-primary);
  font-weight: 600;
}

.nav-item.is-cta {
  font-weight: 600;
}

.nav-icon {
  font-size: var(--text-size-14);
  flex-shrink: 0;
}

.nav-label {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.nav-badge {
  margin-left: auto;
  font-size: var(--text-size-10);
  padding: 1px 6px;
  border-radius: 9999px;
  background: var(--color-surface);
  border: 1px solid var(--color-border);
  color: var(--color-text-muted);
}

.nav-item.active .nav-badge {
  background: var(--color-surface);
  border-color: var(--color-primary);
  color: var(--color-primary);
}

.left-scroll {
  flex: 1;
  min-height: 0;
  overflow-y: auto;
  padding: 8px;
  display: flex;
  flex-direction: column;
  gap: 12px;
}

.nav-section {
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.section-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 0 4px;
  min-height: 24px;
}

.section-title {
  font-size: var(--text-size-11);
  font-weight: 600;
  color: var(--color-text-muted);
}

.section-head-actions {
  display: flex;
  align-items: center;
  gap: 6px;
}

.task-switch-wrap {
  display: inline-flex;
  align-items: center;
}

.recent-empty {
  padding: 8px 6px;
  font-size: var(--text-size-11);
  color: var(--color-text-muted);
}

.recent-list {
  display: flex;
  flex-direction: column;
  gap: 2px;
}

.recent-row {
  width: 100%;
  padding: 6px 8px;
  border-radius: var(--radius);
  border: 1px solid transparent;
  background: transparent;
  cursor: pointer;
  display: flex;
  align-items: center;
  gap: 7px;
  text-align: left;
  min-width: 0;
  transition: background-color 0.12s ease-out, border-color 0.12s ease-out;
}

.recent-row:hover {
  background: var(--color-surface);
}

.recent-row.active {
  background: var(--color-surface);
  border-color: var(--color-border);
  box-shadow: inset 2px 0 0 var(--color-accent);
}

.recent-row-main {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 1px;
}

.recent-row-title {
  font-size: var(--text-size-12);
  color: var(--color-text);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.recent-row.active .recent-row-title {
  font-weight: 600;
}

.recent-row-sub {
  display: flex;
  align-items: center;
  gap: 4px;
  font-size: var(--text-size-11);
  color: var(--color-text-muted);
  white-space: nowrap;
  overflow: hidden;
}

.proj-chip {
  max-width: 84px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.backend-sub {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.recent-time {
  font-size: var(--text-size-10);
  color: var(--color-text-muted);
  flex-shrink: 0;
}

.proj-search-wrap {
  padding: 0 2px 4px;
}

.left-footer {
  border-top: 1px solid var(--color-border);
  padding: 6px 8px;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 4px;
  flex-shrink: 0;
  background: var(--color-surface-muted);
}

.footer-btn {
  flex: 1;
  height: 28px;
  border: none;
  background: transparent;
  border-radius: var(--radius);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 4px;
  cursor: pointer;
  font-size: var(--text-size-12);
  color: var(--color-text-muted);
  transition: background-color 0.12s ease-out, color 0.12s ease-out;
}

.footer-btn:hover:not(:disabled) {
  background: var(--color-surface);
  color: var(--color-text);
}

.footer-btn.is-danger:hover:not(:disabled) {
  background: var(--color-danger-soft);
  color: var(--color-danger);
}

.footer-btn.is-disabled,
.footer-btn:disabled {
  opacity: 0.45;
  cursor: not-allowed;
}

.conn-popover-body {
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.conn-popover-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 0 4px;
}

.conn-popover-title {
  font-size: var(--text-size-12);
  font-weight: 600;
  color: var(--color-text);
}

.conn-popover-list {
  display: flex;
  flex-direction: column;
  gap: 2px;
}

.conn-row {
  width: 100%;
  padding: 6px 8px;
  border-radius: var(--radius);
  border: 1px solid transparent;
  background: transparent;
  display: flex;
  align-items: center;
  gap: 8px;
  text-align: left;
  cursor: pointer;
}

.conn-row:hover {
  background: var(--color-surface-muted);
}

.conn-row.active {
  background: var(--color-primary-soft);
  border-color: var(--color-border);
}

.conn-row-main {
  flex: 1;
  min-width: 0;
}

.conn-row-name {
  font-size: var(--text-size-12);
  font-weight: 500;
  color: var(--color-text);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.conn-row-sub {
  font-size: var(--text-size-10);
  color: var(--color-text-muted);
}

.left-nav-resizer {
  position: absolute;
  right: 0;
  top: 0;
  bottom: 0;
  width: 4px;
  cursor: col-resize;
  z-index: 20;
  display: flex;
  align-items: center;
  justify-content: center;
  transition: background-color 0.12s ease-out;
}

.left-nav-resizer:hover,
.unified-left-nav.is-resizing .left-nav-resizer {
  background: var(--color-accent-soft);
}

.left-nav-resizer-line {
  width: 2px;
  height: 24px;
  border-radius: 1px;
  background: var(--color-border-strong);
  opacity: 0;
  transition: opacity 0.12s ease-out;
}

.left-nav-resizer:hover .left-nav-resizer-line,
.unified-left-nav.is-resizing .left-nav-resizer-line {
  opacity: 1;
}
</style>
