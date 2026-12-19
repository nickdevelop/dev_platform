<script setup lang="ts">
// Three-pane shell: category rail, middle column, and the right pane chosen by
// the child route. The middle column renders the menu's own list — the project/
// session tree, the task list or the settings categories — and can be collapsed
// from the rail (the choice is persisted). The pane always mounts the tab strip
// pinned to the very top at full width: sessions, project settings, the
// new-session form, task details and the platform settings center all appear as
// tabs, so several pages stay open at once while only the body below scrolls. A
// project id that is not in the loaded list shows a not-found notice instead of
// any panel, so a stale or foreign URL never renders another project's content.
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { RouterLink, RouterView, useRoute, useRouter } from 'vue-router'
import { ElMessage } from 'element-plus'
import { useActivityPane } from '../../shared/composables/useActivityPane'
import { useAgentsStore } from '../../stores/agents'
import { useAuthStore } from '../../stores/auth'
import { useProjectsStore } from '../../stores/projects'
import { useSessionsStore } from '../../stores/sessions'
import { useOpenTabsStore, tabKey, type OpenTab } from '../../stores/openTabs'
import { useSettingsStore } from '../../stores/settings'
import { useTasksStore } from '../../stores/tasks'
import { useDraftsStore } from '../../stores/drafts'
import { useInteractionsStore } from '../../stores/interactions'
import { setOpenTabsTrimGuard } from '../../stores/openTabs'
import { useFileTreeStateStore } from '../../stores/fileTreeState'
import { isDesktopApp, isStandaloneWindow } from '../../shared/desktop'
import CategoryRail from './CategoryRail.vue'
import ProjectManageDialog from '../projects/ProjectManageDialog.vue'
import ProjectsManagementDialog from '../projects/ProjectsManagementDialog.vue'
import ProjectSettingsDialog from '../projects/ProjectSettingsDialog.vue'
import ProjectSidebar from '../projects/ProjectSidebar.vue'
import WorkspaceDockPanel from './WorkspaceDockPanel.vue'
import WorkspaceFileTreePanel from './WorkspaceFileTreePanel.vue'
import { useWorkspaceDockStore } from '../../stores/workspaceDock'
import SessionTabs from './SessionTabs.vue'
import TasksSidebar from '../tasks/TasksSidebar.vue'
import KnowledgeSidebar from '../knowledge/KnowledgeSidebar.vue'
import OrgSidebar from '../organization/OrgSidebar.vue'
import SettingsNav from '../settings/SettingsNav.vue'
import EnginesSidebar from '../engines/EnginesSidebar.vue'
import AgentsSidebar from '../agents/AgentsSidebar.vue'
import McpSidebar from '../mcp/McpSidebar.vue'
import ModelsSidebar from '../models/ModelsSidebar.vue'

type DialogKind = 'register' | 'create'

const route = useRoute()
const router = useRouter()
const auth = useAuthStore()
const projects = useProjectsStore()
const agents = useAgentsStore()
const sessions = useSessionsStore()
const openTabs = useOpenTabsStore()
const fileTreeState = useFileTreeStateStore()
const settings = useSettingsStore()
const tasksStore = useTasksStore()
const drafts = useDraftsStore()
const interactions = useInteractionsStore()
const workspaceDock = useWorkspaceDockStore()

function onAddCodeCommentFromDock(card: any) {
  if (sessionId.value) {
    const existing = drafts.getSessionDraft(sessionId.value)
    const cards = existing.commentCards ? [...existing.commentCards, card] : [card]
    drafts.setSessionDraft(sessionId.value, { commentCards: cards })
  } else if (newSessionRoute.value) {
    const pId = projectId.value ?? drafts.newSessionDraft.projectId
    const existing = drafts.getNewSessionDraft(pId)
    const cards = existing.commentCards ? [...existing.commentCards, card] : [card]
    drafts.setNewSessionDraft({ commentCards: cards }, pId)
  }
}

// Protect tabs whose session is mid-turn from automatic capacity trimming:
// trimming would call sessions.unsubscribe below and tear down a live SSE
// subscription, so the session's streaming output silently stops (its frames
// only reappear after a manual reopen/refresh). Manual closes remain
// unaffected — an explicit close intent still unsubscribes.
setOpenTabsTrimGuard(
  (tab) => tab.kind === 'session' && sessions.sessionTurns[tab.sessionId] === 'running',
)

const ready = ref(false)
const dialog = ref<{ kind: DialogKind } | null>(null)
const projectsManagementOpen = ref(false)
const projectSettingsOpen = ref(false)
const targetProjectSettingsId = ref<number | null>(null)

// The middle column (project tree, task list or settings menu) can be pinned (docked)
// or floating (unpinned/drawer), and can be collapsed from the dock controls or rail.
// Pinned status defaults to true; collapsed status defaults to false.
const SIDEBAR_STORAGE_KEY = 'dev-platform-sidebar-v1'
const SIDEBAR_PINNED_STORAGE_KEY = 'dev-platform-sidebar-pinned'
const SIDEBAR_WIDTH_STORAGE_KEY = 'dev-platform-sidebar-width-v1'
const DEFAULT_SIDEBAR_WIDTH = 272
const MIN_SIDEBAR_WIDTH = 200
const MAX_SIDEBAR_WIDTH = 480

const sidebarWidth = ref(DEFAULT_SIDEBAR_WIDTH)
try {
  const savedWidth = parseInt(localStorage.getItem(SIDEBAR_WIDTH_STORAGE_KEY) || '', 10)
  if (!isNaN(savedWidth)) {
    sidebarWidth.value = Math.min(MAX_SIDEBAR_WIDTH, Math.max(MIN_SIDEBAR_WIDTH, savedWidth))
  }
} catch {
  sidebarWidth.value = DEFAULT_SIDEBAR_WIDTH
}

const isSidebarResizing = ref(false)
let sidebarDragStartX = 0
let sidebarDragStartWidth = DEFAULT_SIDEBAR_WIDTH

function persistSidebarWidth(width: number) {
  try {
    localStorage.setItem(SIDEBAR_WIDTH_STORAGE_KEY, String(width))
  } catch {
    // Persistence is best-effort only.
  }
}

function onSidebarResizerMouseDown(e: MouseEvent) {
  if (e.button !== 0) return
  e.preventDefault()
  isSidebarResizing.value = true
  sidebarDragStartX = e.clientX
  sidebarDragStartWidth = sidebarWidth.value
  document.body.style.cursor = 'col-resize'
  document.body.style.userSelect = 'none'

  const onMouseMove = (ev: MouseEvent) => {
    if (!isSidebarResizing.value) return
    const delta = ev.clientX - sidebarDragStartX
    const rightUsed = projectActive.value ? rightDockWidth.value : 0
    const maxAllowed = Math.max(
      MIN_SIDEBAR_WIDTH,
      Math.min(MAX_SIDEBAR_WIDTH, window.innerWidth - 48 - rightUsed - 320),
    )
    sidebarWidth.value = Math.round(
      Math.min(maxAllowed, Math.max(MIN_SIDEBAR_WIDTH, sidebarDragStartWidth + delta)),
    )
  }

  const onMouseUp = () => {
    if (!isSidebarResizing.value) return
    isSidebarResizing.value = false
    document.body.style.cursor = ''
    document.body.style.userSelect = ''
    window.removeEventListener('mousemove', onMouseMove)
    window.removeEventListener('mouseup', onMouseUp)
    persistSidebarWidth(sidebarWidth.value)
  }

  window.addEventListener('mousemove', onMouseMove)
  window.addEventListener('mouseup', onMouseUp)
}

function resetSidebarWidth() {
  sidebarWidth.value = DEFAULT_SIDEBAR_WIDTH
  persistSidebarWidth(DEFAULT_SIDEBAR_WIDTH)
}

const rightDockWidth = computed(() => {
  if (!workspaceDock.previewCollapsed) return workspaceDock.previewWidth
  if (workspaceDock.fileTreeVisible) return workspaceDock.fileTreeWidth
  return 0
})

const rightDockStyle = computed(() =>
  rightDockWidth.value > 0
    ? { width: `${rightDockWidth.value}px`, flex: `0 0 ${rightDockWidth.value}px` }
    : undefined,
)

const sidebarCollapsed = ref(false)
try {
  sidebarCollapsed.value = localStorage.getItem(SIDEBAR_STORAGE_KEY) === 'collapsed'
} catch {
  sidebarCollapsed.value = false
}

const sidebarPinned = ref(true)
try {
  const savedPinned = localStorage.getItem(SIDEBAR_PINNED_STORAGE_KEY)
  if (savedPinned !== null) {
    sidebarPinned.value = savedPinned === 'pinned'
  }
} catch {
  sidebarPinned.value = true
}

const floatingOpen = ref(false)

function setSidebarPinned(pinned: boolean) {
  sidebarPinned.value = pinned
  try {
    localStorage.setItem(SIDEBAR_PINNED_STORAGE_KEY, pinned ? 'pinned' : 'unpinned')
  } catch {
    // Persistence is best-effort only.
  }
  if (pinned) {
    // Pinning docks the panel into the normal layout
    sidebarCollapsed.value = false
    floatingOpen.value = false
    try {
      localStorage.setItem(SIDEBAR_STORAGE_KEY, 'expanded')
    } catch {
      // Persistence is best-effort only.
    }
  } else {
    // Unpinning turns it into floating mode
    floatingOpen.value = true
  }
}

function toggleSidebarPinned() {
  if (isDocked.value) {
    setSidebarPinned(false)
  } else {
    setSidebarPinned(true)
  }
}

function setSidebarCollapsed(collapsed: boolean) {
  sidebarCollapsed.value = collapsed
  try {
    localStorage.setItem(SIDEBAR_STORAGE_KEY, collapsed ? 'collapsed' : 'expanded')
  } catch {
    // Persistence is best-effort only.
  }
  if (collapsed) {
    floatingOpen.value = false
  }
}

function collapseSidebar() {
  setSidebarCollapsed(true)
  floatingOpen.value = false
}

function toggleSidebar() {
  if (isSidebarVisible.value) {
    collapseSidebar()
  } else {
    if (sidebarPinned.value) {
      setSidebarCollapsed(false)
    } else {
      floatingOpen.value = true
    }
  }
}

let railNavigationTimestamp = 0

// When clicking first-column rail items: if clicking an already-active category
// while its sidebar is visible, collapse it; otherwise pop it out floating if
// collapsed or unpinned.
function onRailMenuClick(alreadyActive = false) {
  railNavigationTimestamp = Date.now()
  if (alreadyActive && isSidebarVisible.value) {
    collapseSidebar()
    return
  }
  if (!isDocked.value) {
    floatingOpen.value = true
  }
}

function closeFloatingSidebar() {
  floatingOpen.value = false
}

const isDocked = computed(() => {
  return sidebarPinned.value && !sidebarCollapsed.value
})

const isFloating = computed(() => {
  if (isDocked.value) return false
  if (floatingOpen.value) return true
  if (!sidebarPinned.value && !sidebarCollapsed.value) return true
  return false
})

const isSidebarVisible = computed(() => {
  return isDocked.value || isFloating.value
})

const projectId = computed<number | null>(() =>
  route.params.projectId === undefined ? null : Number(route.params.projectId),
)
const sessionId = computed<string | null>(() =>
  route.params.sessionId === undefined ? null : String(route.params.sessionId),
)
// Which tab the URL is showing. Sessions, the new-session
// form, task details and the platform settings each map onto their tab key the
// strip renders.
const projectsManagementRoute = computed(() => route.name === 'projects-management')
const projectSettingsRoute = computed(() => route.name === 'project-settings')
const platformSettingsRoute = computed(
  () => typeof route.name === 'string' && route.name.startsWith('settings-'),
)
const newSessionRoute = computed(
  () => route.name === 'session-new' || route.name === 'session-new-global',
)
const taskRoute = computed(() => route.name === 'task-detail')
// The settings center renders its category links in the middle column and its
// panels in the pane.
const settingsMode = computed(() => route.meta.settings === true)
// The models center manages model services and their models.
const modelsMode = computed(() => route.meta.models === true || route.path.startsWith('/models'))
// The MCP center manages gateway, agent sync, builtin tools and external MCP servers.
const mcpMode = computed(() => route.meta.mcp === true || route.path.startsWith('/mcp'))
// The Agent config center manages global agent settings and per-backend configs.
const agentsMode = computed(() => route.meta.agents === true || route.path.startsWith('/agents'))
// The engines center configures AI agent brains and react loops.
const enginesMode = computed(() => route.meta.engines === true || route.path.startsWith('/engines'))
// The tasks center manages tasks with their own list column and detail pane.
const tasksMode = computed(() => route.meta.tasks === true)
// The knowledge center manages Markdown knowledge bases and AI organization.
const knowledgeMode = computed(() => route.meta.knowledge === true || route.path.startsWith('/knowledge'))
// The organization center manages AI assistants, AI employees, and AI teams.
const orgMode = computed(() => route.meta.org === true || route.path.startsWith('/org') || route.path.startsWith('/groups'))
// The workspace area is the default when no other center is open.
const projectActive = computed(
  () =>
    !settingsMode.value &&
    !modelsMode.value &&
    !mcpMode.value &&
    !agentsMode.value &&
    !enginesMode.value &&
    !orgMode.value &&
    !tasksMode.value &&
    !knowledgeMode.value,
)

// Tabs belong strictly to the project workspace: sessions and
// new session creation. Task detail and platform settings are managed by their own
// respective centers and do not appear as workspace tabs.
const workspaceTabs = computed(() =>
  openTabs.tabs.filter(
    (entry) =>
      entry.kind === 'session' ||
      entry.kind === 'new-session',
  ),
)

const activeKey = computed<string | null>(() => {
  if (!projectActive.value) return null
  if (newSessionRoute.value) return 'new-session'
  return sessionId.value
})

const missingProject = computed(
  () => ready.value && projectId.value !== null && !projects.byId(projectId.value),
)
// A route whose panel fills the pane (the conversation) declares it, so the pane
// stops scrolling and the panel's own message log is the only scroller.
const fullHeightPane = computed(() => route.meta.fullHeight === true)
// The middle column carries one list at a time; its accessible name should say
// which, since screen-reader users navigate columns by name.
const columnLabel = computed(() =>
  settingsMode.value
    ? '功能导航'
    : modelsMode.value
      ? '模型服务列表'
      : mcpMode.value
        ? 'MCP 管理导航'
        : agentsMode.value
          ? 'Agent 配置导航'
          : orgMode.value
            ? '组织架构列表'
            : tasksMode.value
              ? '任务列表'
              : knowledgeMode.value
                ? '知识库列表'
                : '项目导航',
)
// The sidebar's top row (title + dock controls) is owned by the shell, so
// whichever column content mounts below the same head always starts aligned.
const columnTitle = computed(() =>
  settingsMode.value
    ? '设置'
    : modelsMode.value
      ? '模型'
      : mcpMode.value
        ? 'MCP 管理'
        : agentsMode.value
          ? 'Agent 配置'
          : enginesMode.value
            ? '引擎'
            : orgMode.value
              ? '组织'
              : tasksMode.value
                ? '任务'
                : knowledgeMode.value
                  ? '知识库'
                  : '项目',
)

const { previewCollapsed, setPreviewCollapsed } = useActivityPane()

function onAppShellKeydown(e: KeyboardEvent) {
  // Alt+1: Toggle left sidebar
  if (e.altKey && (e.key === '1' || e.code === 'Digit1')) {
    e.preventDefault()
    e.stopPropagation()
    toggleSidebar()
    return
  }

  // Alt+2: Toggle right workspace/preview pane
  if (e.altKey && (e.key === '2' || e.code === 'Digit2')) {
    e.preventDefault()
    e.stopPropagation()
    workspaceDock.setPreviewCollapsed(!workspaceDock.previewCollapsed)
    setPreviewCollapsed(!previewCollapsed.value)
    return
  }

  // Ctrl+\ / Cmd+\: Toggle independent file tree panel in workspace mode
  if (
    (e.ctrlKey || e.metaKey) &&
    !e.altKey &&
    !e.shiftKey &&
    (e.code === 'Backslash' || e.key === '\\')
  ) {
    if (!projectActive.value) return
    e.preventDefault()
    e.stopPropagation()
    workspaceDock.toggleFileTree()
    return
  }

  // Ctrl+N / Cmd+N: Open new session page in project workspace mode
  if (
    !e.isComposing &&
    !e.repeat &&
    (e.ctrlKey || e.metaKey) &&
    !e.altKey &&
    !e.shiftKey &&
    (e.code === 'KeyN' || e.key.toLowerCase() === 'n')
  ) {
    if (!projectActive.value) return
    e.preventDefault()
    e.stopPropagation()
    onNewTab()
    return
  }
}

let desktopActivityTimer: ReturnType<typeof setTimeout> | null = null
let removeDesktopNavigateListener: (() => void) | null = null

function computeDesktopActivity() {
  const runningSessions = sessions.runningSessionIds.length
  const pendingPermissions = Object.values(interactions.permissions).reduce(
    (sum, list) => sum + list.length,
    0,
  )
  const pendingForms = Object.values(interactions.forms).reduce(
    (sum, list) => sum + list.length,
    0,
  )
  return {
    runningSessions,
    pendingInteractions: pendingPermissions + pendingForms,
  }
}

function scheduleDesktopActivityReport() {
  if (!(isDesktopApp || (typeof window !== 'undefined' && Boolean(window.desktopAPI))) || isStandaloneWindow()) {
    return
  }
  if (desktopActivityTimer) {
    clearTimeout(desktopActivityTimer)
  }
  desktopActivityTimer = setTimeout(() => {
    desktopActivityTimer = null
    window.desktopAPI?.reportActivity?.(computeDesktopActivity())
  }, 300)
}

watch(
  computeDesktopActivity,
  () => {
    scheduleDesktopActivityReport()
  },
)

onMounted(async () => {
  window.addEventListener('keydown', onAppShellKeydown, true)
  if ((isDesktopApp || (typeof window !== 'undefined' && Boolean(window.desktopAPI))) && !isStandaloneWindow()) {
    window.desktopAPI?.reportActivity?.(computeDesktopActivity())
    if (window.desktopAPI?.onNavigate) {
      removeDesktopNavigateListener = window.desktopAPI.onNavigate((routePath) => {
        if (routePath) {
          void router.push(routePath)
        }
      })
    }
  }
  // The backend catalog facts (labels, order, service support) are read by
  // every session tag and session row, so they load with the shell, once.
  void agents.loadBackends()
  await projects.load()
  ready.value = true
  // The appearance is shared platform config: fetch it after auth and apply
  // it over the cached value painted before mount.
  void settings.loadAppearance()
  // The quick-assistant button is gated by a platform feature toggle.
  void settings.loadQuickAssistant()
  // The prompt-polish button is gated by whether a global polish assistant is selected.
  void settings.loadPromptPolish()
  syncTabWithRoute()

  // Warm up sessions for open tabs restored from cache so their initial state is known
  const openProjectIds = new Set(
    openTabs.tabs
      .filter((tab): tab is OpenTab & { kind: 'session' } => tab.kind === 'session')
      .map((tab) => tab.projectId),
  )
  for (const pId of openProjectIds) {
    if (!sessions.sessionsByProject[pId]) {
      void sessions.refreshSessions(pId)
    }
  }
})

onUnmounted(() => {
  window.removeEventListener('keydown', onAppShellKeydown, true)
  if (desktopActivityTimer) {
    clearTimeout(desktopActivityTimer)
    desktopActivityTimer = null
  }
  if (removeDesktopNavigateListener) {
    removeDesktopNavigateListener()
    removeDesktopNavigateListener = null
  }
})

function syncWorkspaceScope() {
  if (!projectActive.value) return
  if (sessionId.value && projectId.value !== null) {
    const known = sessions.sessionById(sessionId.value)
    workspaceDock.setSessionScope(projectId.value, known?.worktreeId ?? 0, sessionId.value)
  } else if (newSessionRoute.value) {
    // 只按路由说的项目切工作区作用域：空白新建会话入口（Tab 栏「+」/ Ctrl+N / 直达 URL）
    // 不再把右侧面板拖到「上次草稿的项目」上——那与表单本身不一致，正是选错项目的观感。
    // 新建会话 Tab 的恢复不依赖这里：它自己会拼出带 projectId 的路由。
    if (projectId.value !== null) {
      const scoped = drafts.getNewSessionDraft(projectId.value)
      workspaceDock.setSessionScope(projectId.value, scoped.worktreeId ?? 0)
    }
  }
}

// The tab bar mirrors the current route in the project workspace or chat area.
function syncTabWithRoute() {
  if (projectActive.value) {
    syncWorkspaceScope()
    if (newSessionRoute.value) {
      openTabs.openNewSession()
      return
    }
    if (projectsManagementRoute.value) {
      projectsManagementOpen.value = true
      void router.replace({ name: 'home' })
      return
    }
    if (projectSettingsRoute.value && projectId.value !== null) {
      openProjectSettings(projectId.value)
      void router.replace({ name: 'home' })
      return
    }
    if (projectId.value === null) return
    if (sessionId.value === null) return
    const known = sessions.sessionById(sessionId.value)
    openTabs.openTab(projectId.value, sessionId.value, known?.title ?? '', known?.backend ?? '')
    return
  }
}

watch([() => route.fullPath], syncTabWithRoute)

watch(
  activeKey,
  (key) => {
    if (key) {
      openTabs.setActiveKey(key)
    }
  },
  { immediate: true },
)

// Every close path (single, others, all, delete) ends with the session missing
// from the strip, so one watch releases the remembered file trees of the rest.
watch(
  () => openTabs.tabs.flatMap((tab) => (tab.kind === 'session' ? [tab.sessionId] : [])).join(','),
  (key) => fileTreeState.retainOnly(key === '' ? [] : key.split(',')),
  { immediate: true },
)

// Session titles arrive after the list loads; keep the matching tab label
// fresh without touching other tabs.
watch(
  () => sessions.sessions.map((entry) => `${entry.id}:${entry.title ?? ''}:${entry.backend}`).join(','),
  () => {
    for (const entry of sessions.sessions) {
      if (entry.title) openTabs.updateTitle(entry.id, entry.title)
      openTabs.setSessionBackend(entry.id, entry.backend)
    }
    syncTabWithRoute()
  },
)

const projectNames = computed<Record<number, string>>(() =>
  Object.fromEntries(projects.projects.map((project) => [project.id, project.name])),
)

// Ids of the open sessions whose turn is running across all open projects.
// The tab strip reads it to mark a running session with an animated icon before its label.
const runningSessionIds = computed<string[]>(() => sessions.runningSessionIds)
const collabSessionIds = computed<string[]>(() =>
  Object.values(sessions.sessionsByProject)
    .flat()
    .filter((entry) => entry.kind === 'collab')
    .map((entry) => entry.id),
)

function selectTab(tab: OpenTab) {
  openTabs.setActiveKey(tabKey(tab))
  if (tab.kind === 'new-session') {
    const pId = drafts.lastNewSessionProjectId
    if (pId !== null && pId !== undefined) {
      const draft = drafts.getNewSessionDraft(pId)
      workspaceDock.setSessionScope(pId, draft.worktreeId ?? 0)
      void router.push({ name: 'session-new', params: { projectId: String(pId) } })
    } else {
      void router.push({ name: 'session-new-global' })
    }
    return
  }
  if (tab.kind === 'session') {
    const sess = sessions.sessionById(tab.sessionId)
    workspaceDock.setSessionScope(tab.projectId, sess?.worktreeId ?? 0, tab.sessionId)
    void router.push({ name: 'session', params: { projectId: String(tab.projectId), sessionId: tab.sessionId } })
  }
}

// focusAfterClose picks a new tab when the one the URL pointed at is gone: the
// last remaining tab in the workspace, or the workbench home when nothing is left.
// Closing a tab that was not active leaves the view where it was.
function focusAfterClose(activeRemoved: boolean, _closed?: OpenTab) {
  if (!activeRemoved) return
  const remaining = workspaceTabs.value
  if (remaining.length > 0) {
    selectTab(remaining[remaining.length - 1])
  } else {
    void router.push({ name: 'home' })
  }
}

function releaseSessions(tabs: OpenTab[]) {
  // Releasing a closed session's streams keeps background sessions from
  // lingering; evicting inactive logs frees memory from the working set.
  for (const tab of tabs) {
    if (tab.kind === 'session') {
      sessions.unsubscribe(tab.sessionId)
      sessions.evictInactiveSession(tab.sessionId)
    }
  }
}

// Automatically unsubscribe from SSE streams when a session tab leaves the openTabs set
// (whether via manual close, close others, close all, or store capacity trimming).
watch(
  () =>
    openTabs.tabs
      .filter((t): t is Extract<OpenTab, { kind: 'session' }> => t.kind === 'session')
      .map((t) => t.sessionId),
  (currentIds, oldIds) => {
    if (!oldIds) return
    const currentSet = new Set(currentIds)
    for (const oldId of oldIds) {
      if (!currentSet.has(oldId)) {
        sessions.unsubscribe(oldId)
        sessions.evictInactiveSession(oldId)
      }
    }
  },
)

function closeTab(tab: OpenTab) {
  // Pinned tabs are the user's anchors: the strip hides their close control and
  // ignores a middle click, and this guard covers any other path.
  if (tab.pinned === true) return
  const wasActive = tabKey(tab) === activeKey.value
  releaseSessions([tab])
  openTabs.closeTabByKey(tabKey(tab))
  focusAfterClose(wasActive, tab)
}

// Closing the other tabs keeps the clicked one, and any pinned tabs, open.
function closeOtherTabs(tab: OpenTab) {
  const closed = openTabs.closeOtherTabsByKey(tabKey(tab))
  releaseSessions(closed)
  focusAfterClose(!workspaceTabs.value.some((entry) => tabKey(entry) === activeKey.value))
}

// Closing all tabs empties the strip except for its pinned tabs.
function closeAllTabs() {
  const closed = openTabs.closeAllTabs()
  releaseSessions(closed)
  focusAfterClose(!workspaceTabs.value.some((entry) => tabKey(entry) === activeKey.value))
}

function togglePinTab(tab: OpenTab) {
  openTabs.togglePin(tabKey(tab))
}

async function refreshSessionTab(tab: OpenTab) {
  if (tab.kind !== 'session') return
  const ok = await sessions.refreshSessionTab(tab.projectId, tab.sessionId)
  if (ok) {
    ElMessage.success('会话已刷新')
  } else {
    ElMessage.error(sessions.error || sessions.historyError[tab.sessionId] || '刷新会话失败')
  }
}

async function reloadSessionTab(tab: OpenTab) {
  if (tab.kind !== 'session') return
  const ok = await sessions.reloadSessionFromAgent(tab.projectId, tab.sessionId)
  if (ok) {
    ElMessage.success('已从 Agent 重新加载会话历史')
  } else {
    ElMessage.error(sessions.error || '从 Agent 重新加载失败')
  }
}

// The gear in a project row opens that project's settings dialog. Project
// configuration (rename, git worktrees) lives there; the projects management
// dialog keeps ordering, visibility and unregister.
function openProjectSettings(id: number) {
  targetProjectSettingsId.value = id
  projectSettingsOpen.value = true
}

function onOpenProjectsManagement() {
  projectsManagementOpen.value = true
}

function openSessionTab(id: number, sessionId: string) {
  const sess = sessions.sessionById(sessionId)
  workspaceDock.setSessionScope(id, sess?.worktreeId ?? 0, sessionId)
  void router.push({ name: 'session', params: { projectId: String(id), sessionId } })
}

function onDeleteSession(_id: number, sessionId: string) {
  const tab = openTabs.tabs.find((t) => t.kind === 'session' && t.sessionId === sessionId)
  if (tab) {
    closeTab(tab)
  }
}

// A created session replaces the "new" tab in place: the strip's position is
// kept, the focus follows the created session, and its tab title follows the
// session list as soon as the server-derived one arrives.
function onCreated(sessionId: string, targetProjectId?: number) {
  const pId = targetProjectId ?? projectId.value
  if (pId === null || pId === undefined) return
  const known = sessions.sessionById(sessionId)
  workspaceDock.setSessionScope(pId, known?.worktreeId ?? 0, sessionId)
  openTabs.promoteNewSession(pId, sessionId, known?.title ?? '', known?.backend ?? '')
  void router.push({ name: 'session', params: { projectId: String(pId), sessionId } })
}

function openNewSession(id: number) {
  const draft = drafts.getNewSessionDraft(id)
  drafts.setActiveNewSessionProject(id)
  workspaceDock.setSessionScope(id, draft.worktreeId ?? 0)
  void router.push({ name: 'session-new', params: { projectId: String(id) } })
}

function onNewTab() {
  // 若已存在尚未使用的新建会话 Tab，直接切回它而不重新关联项目
  const existing = openTabs.tabs.find((tab) => tab.kind === 'new-session')
  if (existing) {
    selectTab(existing)
    return
  }
  // 否则若当前处于项目会话中，自动填充当前会话所属项目；无激活项目时开空白表单
  if (projectId.value !== null) {
    openNewSession(projectId.value)
    return
  }
  drafts.setActiveNewSessionProject(null)
  void router.push({ name: 'session-new-global' })
}

function openManage(kind: DialogKind) {
  dialog.value = { kind }
}

// Creating or registering a project changes the list; no existing tab needs
// closing. Unregister stays on the projects management page.
async function onSubmitted(_kind: DialogKind) {
  await projects.load()
}

async function logout() {
  try {
    await auth.logout()
  } catch {
    // Logout failures are never fatal for the UI; state is reset either way.
  }
  await router.push({ name: 'login' })
}

const sidebarRef = ref<HTMLElement | null>(null)

// When route changes and sidebar is floating:
// If the navigation was initiated by the category rail, preserve the floating state.
// If the navigation was initiated from inside the sidebar (e.g. clicking a session/task),
// collapse the drawer so the main pane gets focus.
watch(
  () => route.fullPath,
  () => {
    if (Date.now() - railNavigationTimestamp < 300) {
      return
    }
    if (isFloating.value) {
      floatingOpen.value = false
    }
  },
)
</script>

<template>
  <div
    class="app-shell"
    :class="{
      'settings-mode': settingsMode,
      'tasks-mode': tasksMode,
      'org-mode': orgMode,
      'sidebar-collapsed': !isDocked,
      'is-sidebar-resizing': isSidebarResizing,
    }"
    :style="isDocked ? { gridTemplateColumns: `48px ${sidebarWidth}px minmax(0, 1fr)` } : undefined"
  >
    <!-- Floating sidebar backdrop for click-outside to collapse -->
    <div
      v-if="isFloating"
      class="sidebar-backdrop"
      data-test="sidebar-backdrop"
      @click="closeFloatingSidebar"
    />

    <CategoryRail
      @logout="logout"
      @expand-sidebar="onRailMenuClick"
    />

    <!-- 第一栏右侧边缘的折叠/展开把手：极简全圆角胶囊条，骑跨在第一栏右边界上。
         单箭头通过旋转 180° 复用同一条路径，收起时指向右、展开时指向左。 -->
    <button
      type="button"
      class="rail-edge-toggle"
      :class="{ collapsed: !isSidebarVisible }"
      data-test="rail-edge-toggle"
      :title="isSidebarVisible ? '收起侧边栏' : '展开侧边栏'"
      :aria-label="isSidebarVisible ? '收起侧边栏' : '展开侧边栏'"
      @click="toggleSidebar"
    >
      <svg class="rail-edge-icon" viewBox="0 0 24 24" aria-hidden="true" focusable="false">
        <path d="M15 19l-7-7 7-7" />
      </svg>
    </button>

    <!-- The column's accessible name follows the list it currently carries. -->
    <aside
      v-if="isSidebarVisible"
      ref="sidebarRef"
      class="sidebar"
      :class="{
        'sidebar-floating': isFloating,
        'sidebar-docked': isDocked,
        'is-resizing': isSidebarResizing,
      }"
      :style="isFloating ? { width: `${sidebarWidth}px` } : undefined"
      :aria-label="columnLabel"
    >
      <div class="sidebar-head">
        <h2>{{ columnTitle }}</h2>
        <div class="sidebar-dock-controls">
          <button
            type="button"
            class="dock-btn pin-btn"
            data-test="sidebar-pin-btn"
            :class="{ pinned: isDocked }"
            :title="isDocked ? '取消固定' : '固定侧边栏'"
            :aria-label="isDocked ? '取消固定' : '固定侧边栏'"
            :aria-pressed="isDocked ? 'true' : 'false'"
            @click="toggleSidebarPinned"
          >
            <svg class="dock-icon" viewBox="0 0 24 24" aria-hidden="true" focusable="false">
              <line x1="12" y1="17" x2="12" y2="22" />
              <path d="M5 17h14v-1.76a2 2 0 0 0-1.11-1.79l-1.78-.9A2 2 0 0 1 15 10.76V6h1a1 1 0 0 0 1-1V3a1 1 0 0 0-1-1H8a1 1 0 0 0-1 1v2a1 1 0 0 0 1 1h1v4.76a2 2 0 0 1-1.11 1.79l-1.78.9A2 2 0 0 0 5 15.24Z" />
            </svg>
          </button>
          <button
            type="button"
            class="dock-btn collapse-btn"
            data-test="sidebar-collapse-btn"
            title="收起侧边栏"
            aria-label="收起侧边栏"
            @click="collapseSidebar"
          >
            <svg class="dock-icon" viewBox="0 0 24 24" aria-hidden="true" focusable="false">
              <polyline points="11 17 6 12 11 7" />
              <polyline points="18 17 13 12 18 7" />
            </svg>
          </button>
        </div>
      </div>

      <!-- The middle column carries whichever list the open menu owns: the
           tasks' task list, the prompts' prompt list, the settings' categories, or the project tree. -->
      <OrgSidebar v-if="orgMode" />
      <TasksSidebar v-else-if="tasksMode" />
      <KnowledgeSidebar v-else-if="knowledgeMode" />
      <ModelsSidebar v-else-if="modelsMode" />
      <McpSidebar v-else-if="mcpMode" />
      <AgentsSidebar v-else-if="agentsMode" />
      <EnginesSidebar v-else-if="enginesMode" />
      <SettingsNav v-else-if="settingsMode" />
      <ProjectSidebar
        v-else
        :active-project-id="projectId"
        :active-session-id="sessionId"
        @manage="openManage($event)"
        @open-settings="openProjectSettings"
        @open-projects-management="onOpenProjectsManagement"
        @select-session="openSessionTab"
        @new-session="openNewSession"
        @delete-session="onDeleteSession"
      />

      <div
        class="sidebar-resizer"
        data-test="sidebar-resizer"
        title="拖拽调整菜单栏宽度（双击恢复默认）"
        @mousedown="onSidebarResizerMouseDown"
        @dblclick="resetSidebarWidth"
      >
        <span class="sidebar-resizer-line"></span>
      </div>
    </aside>

    <section class="pane" :class="{ 'pane-full': fullHeightPane }">
      <div v-if="projectActive" class="workbench-dual-pane">
        <div class="workbench-left-column">
          <SessionTabs
            v-if="workspaceTabs.length > 0"
            :tabs="workspaceTabs"
            :active-key="activeKey"
            :project-names="projectNames"
            :running-session-ids="runningSessionIds"
            :collab-session-ids="collabSessionIds"
            @select="selectTab"
            @close="closeTab"
            @toggle-pin="togglePinTab"
            @close-others="closeOtherTabs"
            @close-all="closeAllTabs"
            @new-tab="onNewTab"
            @refresh-tab="refreshSessionTab"
            @reload-tab="reloadSessionTab"
          />
          <div class="pane-body">
            <p v-if="projects.error" class="page-error" role="alert">{{ projects.error }}</p>
            <p v-else-if="projectId !== null && !ready" class="loading">加载中…</p>
            <div v-else-if="missingProject" class="missing">
              <p>项目不存在或已移除。</p>
              <RouterLink :to="{ name: 'home' }">返回</RouterLink>
            </div>
            <RouterView v-else v-slot="{ Component }">
              <KeepAlive :max="10">
                <component
                  :is="Component"
                  v-if="Component"
                  :key="route.fullPath"
                  :hide-side-rail="true"
                  @manage="openManage"
                  @created="onCreated"
                />
              </KeepAlive>
            </RouterView>
          </div>
        </div>

        <div
          v-if="!workspaceDock.previewCollapsed || workspaceDock.fileTreeVisible"
          class="workbench-right-dock"
          :style="rightDockStyle"
          data-test="workbench-right-dock"
        >
          <WorkspaceDockPanel
            @add-comment="onAddCodeCommentFromDock"
          />
          <WorkspaceFileTreePanel />
        </div>
      </div>

      <template v-else>
        <div class="pane-body">
          <RouterView v-slot="{ Component }">
            <KeepAlive :max="10">
              <component
                :is="Component"
                v-if="Component"
                :key="route.fullPath"
                @manage="openManage"
                @created="onCreated"
              />
            </KeepAlive>
          </RouterView>
        </div>
      </template>
    </section>

    <ProjectManageDialog
      v-if="dialog"
      :kind="dialog.kind"
      @close="dialog = null"
      @submitted="onSubmitted"
    />

    <ProjectsManagementDialog
      v-model:visible="projectsManagementOpen"
      @open-settings="openProjectSettings"
    />

    <ProjectSettingsDialog
      v-model:visible="projectSettingsOpen"
      :project-id="targetProjectSettingsId"
    />
  </div>
</template>

<style scoped>
.app-shell {
  display: grid;
  /* The layout is always the same three columns: the category rail, the menu's
     middle column and the tabbed pane. minmax(0,1fr) caps the single row so
     each column scrolls inside itself, and 1fr on the last column keeps it from
     growing past the viewport (no horizontal scrollbar). */
  grid-template-columns: 48px 272px minmax(0, 1fr);
  /* The single row must be pinned to the viewport: an implicit auto row sizes
     to its content, so a long session tree stretched the whole shell (and with it
     the conversation's 100%-height panel) past the fold, pushing the composer
     out of view with body overflow hidden. minmax(0,1fr) caps the row so each
     column scrolls inside itself. */
  grid-template-rows: minmax(0, 1fr);
  height: 100%;
  min-width: 0;
  background: var(--color-bg);
  color: var(--color-text);
  font-family: var(--font-family);
  font-size: 1rem;
}

/* Collapsing the middle column from the rail leaves only the rail and the
   content pane, so the conversation can use the full width. */
.app-shell.sidebar-collapsed {
  grid-template-columns: 48px minmax(0, 1fr);
}

/* Sidebar backdrop for floating/drawer mode */
.sidebar-backdrop {
  position: fixed;
  top: 0;
  left: 48px;
  right: 0;
  bottom: 0;
  background: rgba(0, 0, 0, 0.2);
  z-index: 35;
  animation: backdrop-fade-in 0.15s ease-out;
}

/* 第一栏右侧边缘的折叠/展开把手：极简全圆角胶囊条，骑跨在第一栏（48px）的右边界上。
   展开与收起共用同一锚点，切换时把手不横移，只把箭头旋转 180° 换向；hover 时略微加宽。 */
.rail-edge-toggle {
  position: fixed;
  left: 48px;
  top: 50%;
  transform: translateY(-50%) translateX(-50%);
  z-index: 70;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 18px;
  height: 36px;
  padding: 0;
  border: 1px solid var(--color-border);
  border-radius: 9999px;
  background: var(--color-surface);
  color: var(--color-text-muted);
  box-shadow: 0 2px 6px rgba(0, 0, 0, 0.06);
  cursor: pointer;
  transition: background-color 0.15s ease, border-color 0.15s ease,
    color 0.15s ease, box-shadow 0.15s ease, transform 0.15s ease;
  outline: none;
}

.rail-edge-toggle:hover {
  background: var(--color-surface);
  border-color: var(--color-border-strong);
  color: var(--color-primary);
  box-shadow: 0 4px 12px rgba(0, 0, 0, 0.12);
}

.rail-edge-icon {
  width: 12px;
  height: 12px;
  stroke: currentColor;
  stroke-width: 2.5;
  fill: none;
  stroke-linecap: round;
  stroke-linejoin: round;
  transition: transform 0.3s ease;
}

/* Collapsed: the same chevron flips to point right, inviting the column back out. */
.rail-edge-toggle.collapsed .rail-edge-icon {
  transform: rotate(180deg);
}

@keyframes backdrop-fade-in {
  from {
    opacity: 0;
  }
  to {
    opacity: 1;
  }
}

.sidebar {
  position: relative;
  background: var(--color-surface);
  border-right: 1px solid var(--color-border);
  display: flex;
  flex-direction: column;
  min-width: 0;
  height: 100%;
}

.sidebar.sidebar-floating {
  position: fixed;
  top: 0;
  bottom: 0;
  left: 48px;
  width: 272px;
  z-index: 40;
  box-shadow: 4px 0 20px rgba(0, 0, 0, 0.18);
  animation: sidebar-slide-in 0.18s cubic-bezier(0.16, 1, 0.3, 1);
}

.sidebar-resizer {
  position: absolute;
  right: 0;
  top: 0;
  bottom: 0;
  width: 5px;
  cursor: col-resize;
  z-index: 25;
  display: flex;
  align-items: center;
  justify-content: center;
  transition: background 0.15s ease-out;
}

.sidebar-resizer:hover,
.sidebar.is-resizing .sidebar-resizer {
  background: var(--color-primary-soft);
}

.sidebar-resizer-line {
  width: 2px;
  height: 24px;
  border-radius: 1px;
  background: var(--color-border-strong);
  opacity: 0;
  transition: opacity 0.15s ease-out;
}

.sidebar-resizer:hover .sidebar-resizer-line,
.sidebar.is-resizing .sidebar-resizer-line {
  opacity: 1;
}

@keyframes sidebar-slide-in {
  from {
    transform: translateX(-12px);
    opacity: 0.85;
  }
  to {
    transform: translateX(0);
    opacity: 1;
  }
}

.sidebar-dock-controls {
  display: flex;
  align-items: center;
  gap: calc(var(--space-unit) * 0.5);
  flex-shrink: 0;
}

.dock-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 24px;
  height: 24px;
  padding: 0;
  border: 1px solid var(--color-border);
  border-radius: var(--radius);
  background: var(--color-surface);
  color: var(--color-text);
  cursor: pointer;
  transition: all 0.15s ease;
}

.dock-btn:hover {
  background: var(--color-surface-muted);
  border-color: var(--color-border-strong);
  color: var(--color-primary);
}

.dock-btn.pin-btn.pinned {
  color: var(--color-primary);
  border-color: var(--color-primary-soft, rgba(59, 130, 246, 0.4));
  background: var(--color-primary-soft, rgba(59, 130, 246, 0.08));
}

.dock-btn.pin-btn.pinned .dock-icon {
  fill: currentColor;
}

.dock-btn.pin-btn:not(.pinned) .dock-icon {
  transform: rotate(45deg);
}

.dock-icon {
  width: 14px;
  height: 14px;
  stroke: currentColor;
  stroke-width: 2;
  fill: none;
  stroke-linecap: round;
  stroke-linejoin: round;
  transition: transform 0.15s ease;
}

/* The dock controls (pin/collapse) are aligned directly inside the head. Action buttons sit on their own dedicated row below. */
.sidebar-head {
  padding: 10px 12px 8px 14px;
  display: flex;
  justify-content: space-between;
  align-items: center;
  min-height: 32px;
}

.sidebar-head h2 {
  font-size: var(--text-size-13);
  font-weight: 600;
  letter-spacing: 0.2px;
  color: var(--color-text);
  margin: 0;
}

.sidebar-actions {
  display: flex;
  gap: 6px;
  padding: 0 12px 8px 12px;
}

.sidebar-actions .action-btn {
  flex: 1;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  height: 26px;
  border: 1px solid var(--color-border);
  background: var(--color-surface);
  color: var(--color-text);
  border-radius: var(--radius, 4px);
  padding: 0 8px;
  cursor: pointer;
  font-size: var(--text-size-12);
  font-weight: 500;
  transition: color 0.12s ease-out, border-color 0.12s ease-out, background-color 0.12s ease-out;
}

.sidebar-actions .action-btn:hover {
  background: var(--color-surface-muted);
  border-color: var(--color-border-strong);
  color: var(--color-text);
}

.search {
  margin: 0 12px 8px 12px;
  padding: 4px 10px;
  height: 28px;
  border: 1px solid var(--color-border);
  border-radius: var(--radius, 4px);
  background: var(--color-surface);
  color: var(--color-text);
  font: inherit;
  font-size: var(--text-size-12);
  box-sizing: border-box;
  outline: none;
  transition: border-color 0.12s ease-out;
}

.search:focus {
  border-color: var(--color-accent, #4a8ad6);
}

.search::placeholder {
  color: var(--color-text-muted);
}

.sidebar-filter-bar {
  display: flex;
  align-items: center;
  padding: 0 14px 6px 14px;
  margin-top: -2px;
}

.filter-task-checkbox {
  display: inline-flex;
  align-items: center;
  gap: calc(var(--space-unit) * 0.667);
  font-size: 0.8rem;
  color: var(--color-text-muted);
  cursor: pointer;
  user-select: none;
}

.filter-task-checkbox input[type="checkbox"] {
  cursor: pointer;
  accent-color: var(--color-primary);
}

.filter-task-checkbox:hover {
  color: var(--color-text);
}

.tree {
  box-sizing: border-box;
  overflow-y: auto;
  overflow-x: hidden;
  scrollbar-gutter: stable;
  padding: calc(var(--space-unit) * 0.500) calc(var(--space-unit) * 0.500) calc(var(--space-unit) * 2.000);
  flex: 1;
}

.pane {
  min-width: 0;
  min-height: 0;
  /* The pane never scrolls and carries no padding: the tab bar sits flush at the
     top and stretches the full width, while the body below is the scroller. */
  display: flex;
  flex-direction: column;
  overflow: hidden;
}

.workbench-dual-pane {
  display: flex;
  flex: 1;
  min-height: 0;
  min-width: 0;
  height: 100%;
  overflow: hidden;
}

.workbench-left-column {
  flex: 1;
  min-width: 320px;
  display: flex;
  flex-direction: column;
  min-height: 0;
  height: 100%;
  overflow: hidden;
}

.workbench-right-dock {
  display: flex;
  align-items: stretch;
  min-width: 0;
  min-height: 0;
  height: 100%;
  overflow: hidden;
}

/* Ordinary pages scroll inside the body; the tab bar stays pinned above. The body
   carries no inset, so page content sits flush against the pane's edges. */
.pane-body {
  flex: 1;
  min-height: 0;
  overflow: auto;
  padding: 0;
}

/* The conversation pane fills the viewport and never scrolls itself: its message
   area scrolls instead. The panel's height: 100% resolves against this definite box. */
.pane-full .pane-body {
  overflow: hidden;
}

/* The tasks center owns a full-bleed two-column layout of its own, so its pane
   body drops the inset: the task list column then sits flush against the rail
   exactly like the project sidebar does, instead of floating inside a padded box. */
.tasks-mode .pane-body {
  padding: 0;
}

.page-error {
  color: var(--color-danger);
}

.loading {
  color: var(--color-text-muted);
}

.missing {
  color: var(--color-text-muted);
  display: flex;
  flex-direction: column;
  gap: 0.5rem;
  align-items: flex-start;
}

@media (max-width: 768px) {
  .app-shell {
    grid-template-columns: 48px minmax(0, 1fr) !important;
  }

  .sidebar {
    position: fixed !important;
    top: 0;
    bottom: 0;
    left: 48px;
    width: min(280px, calc(100vw - 48px)) !important;
    z-index: 40;
    box-shadow: 4px 0 20px rgba(0, 0, 0, 0.25);
  }

  .sidebar-backdrop {
    background: rgba(0, 0, 0, 0.4);
  }
}
</style>
