// Application router: the login view outside the shell, and the three-pane
// shell for every authenticated view. The shell's child routes select the right
// pane (project settings, new session, or session conversation) and pass the ids from
// the URL, so a refreshed or shared session URL restores the same selection.
// The router owns the two navigation security behaviors:
//   - a navigation guard that redirects unauthenticated users to /login, and
//   - the global handler that returns the user to /login whenever an API
//     call reports an expired session (401).

import { createRouter, createWebHistory } from 'vue-router'
import { setOnUnauthorized } from './api/client'
import { useAuthStore } from './stores/auth'
import AppShell from './features/workspace/AppShell.vue'
import EmptyWorkspace from './features/workspace/EmptyWorkspace.vue'
import LoginView from './views/LoginView.vue'
import NewSessionPanel from './features/chat/composer/NewSessionPanel.vue'
import SessionChatPanel from './features/chat/SessionChatPanel.vue'
import SettingsView from './features/settings/SettingsView.vue'
import EnginesView from './features/engines/EnginesView.vue'
import AssistantEngineView from './features/engines/AssistantEngineView.vue'
import CoderEngineView from './features/engines/CoderEngineView.vue'
import OrchestratorEngineView from './features/engines/OrchestratorEngineView.vue'
import AgentSettingsView from './features/agents/AgentSettingsView.vue'
import AgentsView from './features/agents/AgentsView.vue'
import McpSettingsView from './features/mcp/McpSettingsView.vue'
import McpView from './features/mcp/McpView.vue'
import ModelsView from './features/models/ModelsView.vue'
import ModelServiceView from './features/models/ModelServiceView.vue'
import AppearanceSettings from './features/settings/AppearanceSettings.vue'
import OrgPromptsView from './features/organization/prompts/OrgPromptsView.vue'
import OrganizationView from './features/organization/OrganizationView.vue'
import AssistantListView from './features/organization/assistants/AssistantListView.vue'
import EmployeeListView from './features/organization/employees/EmployeeListView.vue'
import TeamListView from './features/organization/teams/TeamListView.vue'
import ChannelListView from './features/organization/channels/ChannelListView.vue'
import MemoryListView from './features/organization/memories/MemoryListView.vue'
import TasksView from './features/tasks/TasksView.vue'
import KnowledgeView from './features/knowledge/KnowledgeView.vue'
import ProxySettings from './features/settings/ProxySettings.vue'
import ConnectionSettings from './features/settings/ConnectionSettings.vue'
import TerminalSettingsView from './features/settings/TerminalSettingsView.vue'
import ShortcutSettings from './features/settings/ShortcutSettings.vue'
import StandaloneQuickAssistantView from './features/chat/quick/StandaloneQuickAssistantView.vue'
import StandaloneTerminalView from './features/terminal/StandaloneTerminalView.vue'

export function createAppRouter() {
  const router = createRouter({
    history: createWebHistory(),
    routes: [
      {
        path: '/',
        component: AppShell,
        meta: { requiresAuth: true },
        children: [
          { path: '', name: 'home', component: EmptyWorkspace },
          {
            // A workspace is not a page of its own any more: its settings open as
            // a workbench tab, and its name in the tree only expands its sessions.
            path: 'projects/:projectId',
            redirect: { name: 'home' },
          },
          {
            path: 'projects/management',
            name: 'projects-management',
            component: EmptyWorkspace,
          },
          {
            path: 'projects/:projectId/settings',
            name: 'project-settings',
            component: EmptyWorkspace,
          },
          {
            path: 'chat',
            redirect: { name: 'home' },
          },
          {
            path: 'chat/:chatId',
            redirect: { name: 'home' },
          },
          {
            path: 'org',
            component: OrganizationView,
            meta: { org: true, fullHeight: true },
            children: [
              { path: '', redirect: { name: 'org-prompts' } },
              { path: 'prompts', name: 'org-prompts', component: OrgPromptsView },
              { path: 'assistants', name: 'org-assistants', component: AssistantListView },
              {
                path: 'assistants/new',
                redirect: { name: 'org-assistants', query: { action: 'new' } },
              },
              {
                path: 'assistants/:assistantId',
                redirect: (route) => ({ name: 'org-assistants', query: { edit: route.params.assistantId } }),
              },
              { path: 'employees', name: 'org-employees', component: EmployeeListView },
              {
                path: 'employees/new',
                redirect: { name: 'org-employees', query: { action: 'new' } },
              },
              {
                path: 'employees/:employeeId',
                redirect: (route) => ({ name: 'org-employees', query: { edit: route.params.employeeId } }),
              },
              { path: 'teams', name: 'org-teams', component: TeamListView },
              {
                path: 'teams/new',
                redirect: { name: 'org-teams', query: { action: 'new' } },
              },
              {
                path: 'teams/:teamId',
                redirect: (route) => ({ name: 'org-teams', query: { edit: route.params.teamId } }),
              },
              { path: 'channels', name: 'org-channels', component: ChannelListView },
              {
                path: 'channels/new',
                redirect: { name: 'org-channels', query: { action: 'new' } },
              },
              {
                path: 'channels/:channelId',
                redirect: (route) => ({ name: 'org-channels', query: { edit: route.params.channelId } }),
              },
              { path: 'memories', name: 'org-memories', component: MemoryListView },
              {
                path: 'memories/new',
                redirect: { name: 'org-memories', query: { action: 'new' } },
              },
              {
                path: 'memories/:memoryId',
                redirect: (route) => ({ name: 'org-memories', query: { edit: route.params.memoryId } }),
              },
            ],
          },
          {
            path: 'models',
            component: ModelsView,
            meta: { models: true, fullHeight: true },
            children: [
              { path: '', name: 'models', component: ModelServiceView },
              { path: ':serviceId', name: 'models-service', component: ModelServiceView },
            ],
          },
          {
            path: 'mcp',
            component: McpView,
            meta: { mcp: true },
            children: [
              { path: '', name: 'mcp', redirect: { name: 'mcp-gateway' } },
              { path: 'gateway', name: 'mcp-gateway', component: McpSettingsView, props: { section: 'gateway' } },
              { path: 'agent-sync', name: 'mcp-agent-sync', component: McpSettingsView, props: { section: 'agent-sync' } },
              { path: 'builtin', name: 'mcp-builtin', component: McpSettingsView, props: { section: 'builtin' } },
              { path: 'external', name: 'mcp-external', component: McpSettingsView, props: { section: 'external' } },
            ],
          },
          {
            path: 'agents',
            component: AgentsView,
            meta: { agents: true },
            children: [
              { path: '', name: 'agents', redirect: { name: 'agents-section', params: { section: 'general' } } },
              { path: ':section', name: 'agents-section', component: AgentSettingsView },
            ],
          },
          {
            path: 'engines',
            component: EnginesView,
            meta: { engines: true },
            children: [
              { path: '', redirect: { name: 'engines-assistant' } },
              { path: 'assistant', name: 'engines-assistant', component: AssistantEngineView },
              { path: 'steward', redirect: { name: 'engines-assistant' } },
              { path: 'coder', name: 'engines-coder', component: CoderEngineView },
              { path: 'orchestrator', name: 'engines-orchestrator', component: OrchestratorEngineView },
              { path: 'bot', redirect: { name: 'org-channels' } },
              { path: 'agents', name: 'engines-agents', redirect: { name: 'agents' } },
              { path: 'mcp', name: 'engines-mcp', redirect: { name: 'mcp' } },
              { path: 'core', redirect: { name: 'engines-assistant' } },
            ],
          },
          {
            path: 'settings',
            component: SettingsView,
            meta: { settings: true },
            children: [
              { path: '', redirect: { name: 'settings-appearance' } },
              { path: 'appearance', name: 'settings-appearance', component: AppearanceSettings },
              { path: 'roles', redirect: { name: 'org-employees' } },
              { path: 'prompts', name: 'settings-prompts', redirect: { name: 'org-prompts' } },
              { path: 'models', name: 'settings-models', redirect: { name: 'models' } },
              { path: 'agents', redirect: { name: 'agents' } },
              { path: 'proxies', name: 'settings-proxies', component: ProxySettings },
              { path: 'connections', name: 'settings-connections', component: ConnectionSettings },
              { path: 'terminal', name: 'settings-terminal', component: TerminalSettingsView },
              { path: 'shortcuts', name: 'settings-shortcuts', component: ShortcutSettings },
            ],
          },
          {
            path: 'groups',
            redirect: { name: 'org-teams' },
          },
          {
            path: 'groups/new',
            redirect: { name: 'org-teams', query: { action: 'new' } },
          },
          {
            path: 'groups/:groupId',
            redirect: (route) => ({ name: 'org-teams', query: { edit: route.params.groupId } }),
          },
          {
            path: 'tasks',
            name: 'tasks',
            component: TasksView,
            meta: { tasks: true, fullHeight: true },
          },
          {
            path: 'tasks/new',
            name: 'task-new',
            component: TasksView,
            meta: { tasks: true, fullHeight: true },
          },
          {
            path: 'tasks/:taskId',
            name: 'task-detail',
            component: TasksView,
            meta: { tasks: true, fullHeight: true },
          },
          {
            path: 'knowledge',
            name: 'knowledge',
            component: KnowledgeView,
            meta: { knowledge: true, fullHeight: true },
          },
          {
            path: 'knowledge/:kbSlug',
            name: 'knowledge-base',
            component: KnowledgeView,
            meta: { knowledge: true, fullHeight: true },
          },
          {
            path: 'prompts',
            redirect: { name: 'org-prompts' },
          },
          {
            path: 'prompts/:promptId',
            redirect: { name: 'org-prompts' },
          },
          {
            path: 'terminal',
            redirect: { name: 'settings-terminal' },
          },
          {
            path: 'projects/:projectId/sessions/new',
            name: 'session-new',
            component: NewSessionPanel,
            props: (route) => ({ projectId: Number(route.params.projectId) }),
          },
          {
            path: 'sessions/new',
            name: 'session-new-global',
            component: NewSessionPanel,
          },
          {
            path: 'projects/:projectId/sessions/:sessionId',
            name: 'session',
            component: SessionChatPanel,
            // The conversation fills the pane and owns the only scroller (its
            // message log); the shell must not scroll it as well.
            meta: { fullHeight: true },
            props: (route) => ({
              projectId: Number(route.params.projectId),
              sessionId: String(route.params.sessionId),
            }),
          },
        ],
      },
      {
        path: '/standalone/assistant',
        name: 'standalone-assistant',
        component: StandaloneQuickAssistantView,
        meta: { requiresAuth: true, standalone: true },
      },
      {
        path: '/standalone/terminal',
        name: 'standalone-terminal',
        component: StandaloneTerminalView,
        meta: { requiresAuth: true, standalone: true },
      },
      {
        path: '/login',
        name: 'login',
        component: LoginView,
      },
      {
        path: '/:pathMatch(.*)*',
        redirect: { name: 'home' },
      },
    ],
  })

  // Session-expired API responses reset auth state and return to login.
  setOnUnauthorized(() => {
    useAuthStore().reset()
    void router.push({ name: 'login' })
  })

  router.beforeEach(async (to) => {
    if (to.meta.requiresAuth !== true) return
    const auth = useAuthStore()
    await auth.ensureSession()
    if (!auth.isAuthenticated) {
      return { name: 'login' }
    }
  })

  return router
}
