<script setup lang="ts">
// New session form for the right pane of the shell, laid out like the opencode
// new-session view: the project and the agent backend each occupy their own row
// (the backend as a segmented switch), a centered composer holds the first
// message, and its toolbar carries the model picker and the create action. A
// session names only an agent backend: the server reuses
// or starts the project's instance for that backend. The title is never
// entered here — the server derives it from the first message — so an
// optional message rides along with the create request and the waiting is
// visible on this form instead of a frozen composer. On success the shell
// navigates to the new session.
import { computed, nextTick, onActivated, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { RouterLink, useRoute, useRouter } from 'vue-router'
import { useAgentsStore } from '../../../stores/agents'
import { useProjectsStore } from '../../../stores/projects'
import { useSessionsStore } from '../../../stores/sessions'
import { useWorktreesStore } from '../../../stores/worktrees'
import { usePromptsStore } from '../../../stores/prompts'
import { useDraftsStore } from '../../../stores/drafts'
import { useGroupsStore } from '../../../stores/groups'
import {
  assembleComposerMessage,
  buildKnowledgeDocTags,
  isSlashCommandInput,
} from '../../../shared/utils/promptBlock'
import ComposerAttachmentTags, {
  type AttachedKnowledgeDocTag,
  type AttachedPromptTag,
  type AttachedSessionTag,
} from './ComposerAttachmentTags.vue'
import type { ModelInfo } from '../../../api/agents'
import {
  discardPrewarmSession,
  getSessionHistory,
  prewarmSession,
  type BackendId,
  type ExecutionMode,
  type ImageAttachment,
  type PlatformCommand,
} from '../../../api/sessions'
import type { SelectOption } from '../../../shared/composables/useSearchableOptions'
import SearchableSelect from '../../../shared/components/SearchableSelect.vue'
import ModelSelect from './ModelSelect.vue'
import ExecutionModeSwitch from './ExecutionModeSwitch.vue'
import AgentSwitch from './AgentSwitch.vue'
import ComposerDropdown from './dropdown/ComposerDropdown.vue'
import { useComposerDropdown } from './dropdown/useComposerDropdown'
import { ProviderSlashSource } from './dropdown/sources/ProviderSlashSource'
import { WorkspaceFileSource } from './dropdown/sources/WorkspaceFileSource'
import { PromptMentionSource } from './dropdown/sources/PromptMentionSource'
import { SessionMentionSource } from './dropdown/sources/SessionMentionSource'
import { KnowledgeMentionSource, type KnowledgeDocRef } from './dropdown/sources/KnowledgeMentionSource'
import { buildReferencedSessionTags, resolveSessionMentions } from './sessionMentionResolver'
import ComposerImageTray from './ComposerImageTray.vue'
import ChatComposerFrame from './ChatComposerFrame.vue'
import ComposerCommentCards from './ComposerCommentCards.vue'
import PromptPolishButton from './PromptPolishButton.vue'
import { useActivityPane } from '../pane/useActivityPane'
import { useWorkspaceDockStore } from '../../../stores/workspaceDock'
import { buildCodeCommentsMessage } from '../../../shared/utils/codeCommentBlock'
import type { CodeCommentCard } from '../../files/types'
import ImagePreviewModal from '../rendering/ImagePreviewModal.vue'
import { useAttachmentUploader } from './useAttachmentUploader'
import { useComposerKeyboard } from './useComposerKeyboard'

const props = withDefaults(
  defineProps<{
    projectId?: number
    hideSideRail?: boolean
  }>(),
  {
    hideSideRail: false,
  },
)

const emit = defineEmits<{
  created: [sessionId: string, projectId?: number]
  manage: [kind: 'register' | 'create', project: null]
}>()

const agents = useAgentsStore()
const projectsStore = useProjectsStore()
const sessions = useSessionsStore()
const worktreesStore = useWorktreesStore()
const promptsStore = usePromptsStore()
const draftsStore = useDraftsStore()
const groupsStore = useGroupsStore()
const workspaceDock = useWorkspaceDockStore()
const router = useRouter()
const route = useRoute()

const resolveRouteProjectId = (): number | null => {
  if (props.projectId !== undefined && props.projectId !== null) {
    return Number(props.projectId)
  }
  const param = route?.params?.projectId
  if (param !== undefined && param !== null && param !== '') {
    const num = Number(param)
    return isNaN(num) ? null : num
  }
  return null
}

// 关联项目只认显式入口：路由（项目行的「新建会话」、或恢复的新建会话 Tab）带来哪个项目
// 就填哪个，其余入口一律留空由用户自己选。这里过去会回退到「上次编辑过草稿的项目」，
// 结果是用户没选过任何项目也会把会话建到另一个项目里。
const initialProjectId = resolveRouteProjectId()

const initialDraft = draftsStore.getNewSessionDraft(initialProjectId)

let isRestoringDraft = false

const sessionMode = ref<'agent' | 'collab'>('agent')
const selectedExecutionMode = ref<ExecutionMode>('build')
const selectedGroupId = ref<number | null>(null)

const groupOptions = computed<SelectOption<number>[]>(() => {
  return (groupsStore.groups ?? []).map((g) => ({
    value: g.id,
    label: `${g.name} (${g.orchestratorModel || 'Default'})`,
    sublabel: g.description || undefined,
  }))
})

const selectedGroup = computed(() => {
  if (!selectedGroupId.value) return null
  return groupsStore.groupById(selectedGroupId.value) ?? null
})

const attachedRolePrompt = ref<AttachedPromptTag | null>(initialDraft.attachedRolePrompt ?? null)
const attachedFlowPrompt = ref<AttachedPromptTag | null>(initialDraft.attachedFlowPrompt ?? null)
const attachedSessions = ref<AttachedSessionTag[]>(
  Array.isArray(initialDraft.attachedSessions) ? [...initialDraft.attachedSessions] : [],
)
const attachedKnowledgeDocs = ref<AttachedKnowledgeDocTag[]>(
  Array.isArray(initialDraft.attachedKnowledgeDocs) ? [...initialDraft.attachedKnowledgeDocs] : [],
)
const isSlashMode = computed(() => isSlashCommandInput(messageText.value))

function attachPromptTag(prompt: { id: number; name: string; type: 'role' | 'flow'; content: string }) {
  const tag: AttachedPromptTag = {
    id: prompt.id,
    name: prompt.name,
    type: prompt.type,
    content: prompt.content,
  }
  if (prompt.type === 'role') {
    attachedRolePrompt.value = tag
  } else {
    attachedFlowPrompt.value = tag
  }
}

function removeRoleTag() {
  attachedRolePrompt.value = null
}

function removeFlowTag() {
  attachedFlowPrompt.value = null
}

function attachSessionTag(session: { id: string; title: string }) {
  if (attachedSessions.value.some((s) => s.id === session.id)) return
  attachedSessions.value = [...attachedSessions.value, { id: session.id, title: session.title }]
}

function removeSessionTag(id: string) {
  attachedSessions.value = attachedSessions.value.filter((s) => s.id !== id)
}

function attachKnowledgeDocTag(doc: KnowledgeDocRef) {
  if (attachedKnowledgeDocs.value.some((d) => d.kbSlug === doc.kbSlug && d.path === doc.path)) return
  attachedKnowledgeDocs.value = [...attachedKnowledgeDocs.value, { ...doc }]
}

function removeKnowledgeDocTag(kbSlug: string, path: string) {
  attachedKnowledgeDocs.value = attachedKnowledgeDocs.value.filter(
    (d) => !(d.kbSlug === kbSlug && d.path === path),
  )
}

const {
  sendShortcut,
  sendMenuOpen,
  sendShortcutHint,
  setShortcut: chooseSendShortcut,
} = useComposerKeyboard(() => void createSession())

function onSendMenuOpenChange(open: boolean) {
  sendMenuOpen.value = open
}

const composerHint = computed(
  () => `输入 / 使用命令，@ 引用文件或会话 · ${sendShortcutHint.value}`,
)

const textareaPlaceholder = computed(() => {
  if (sessionMode.value === 'collab') {
    return `输入协同任务目标与需求描述，将自动交由中控调度大脑分解并分派各专家协同推进… (${sendShortcutHint.value})`
  }
  if (attachedRolePrompt.value !== null || attachedFlowPrompt.value !== null) {
    return `输入的内容将追加在所选提示词之后发送给 Agent… (可选；${composerHint.value})`
  }
  return `描述会话，例如：帮我检查构建失败的原因… (${composerHint.value})`
})

const selectedProjectId = ref<number | null>(initialProjectId)
const selectedWorktreeId = ref<number>(initialDraft.worktreeId ?? 0)

watch(
  [selectedProjectId, selectedWorktreeId],
  ([pId, wtId]) => {
    if (pId !== null) {
      draftsStore.setActiveNewSessionProject(Number(pId))
      workspaceDock.setSessionScope(Number(pId), wtId ?? 0)
    }
  },
  { immediate: true },
)

onActivated(() => {
  if (selectedProjectId.value !== null) {
    draftsStore.setActiveNewSessionProject(Number(selectedProjectId.value))
    workspaceDock.setSessionScope(Number(selectedProjectId.value), selectedWorktreeId.value ?? 0)
  }
})

const selectedProject = computed(() =>
  selectedProjectId.value === null ? undefined : projectsStore.byId(Number(selectedProjectId.value)),
)

const projectIsGit = computed(() => selectedProject.value?.isGit === true)

// Code Comment Cards in composer
const commentCards = ref<CodeCommentCard[]>(
  initialDraft.commentCards ? [...initialDraft.commentCards] : [],
)

watch(
  commentCards,
  (cards) => {
    if (isRestoringDraft) return
    draftsStore.setNewSessionDraft({ commentCards: cards }, selectedProjectId.value)
  },
  { deep: true },
)

watch(
  () => draftsStore.getNewSessionDraft(selectedProjectId.value).commentCards,
  (cards) => {
    const next = Array.isArray(cards) ? cards : []
    const changed =
      next.length !== commentCards.value.length ||
      next.some((c, idx) => c.id !== commentCards.value[idx]?.id)
    if (changed) {
      commentCards.value = [...next]
    }
  },
  { deep: true },
)

function onRemoveCodeComment(id: string) {
  commentCards.value = commentCards.value.filter((c) => c.id !== id)
}

const { previewCollapsed, setPreviewCollapsed } = useActivityPane()

function onLocateCodeComment(card: CodeCommentCard) {
  if (selectedProjectId.value === null) return
  workspaceDock.openFile({
    projectId: Number(selectedProjectId.value),
    worktreeId: selectedWorktreeId.value,
    path: card.filePath.replace(/\\/g, '/').replace(/^\/+/, ''),
    mode: 'view',
    initialLine: card.startLine,
  })
  if (previewCollapsed.value) {
    setPreviewCollapsed(false)
  }
}

const projectWorktrees = computed(() =>
  selectedProjectId.value === null ? [] : worktreesStore.forProject(Number(selectedProjectId.value)),
)

const worktreeOptions = computed<SelectOption<number>[]>(() => {
  const project = selectedProject.value
  const options: SelectOption<number>[] = [
    {
      value: 0,
      label: '主工作区',
      sublabel: project?.path,
    },
  ]
  for (const worktree of projectWorktrees.value) {
    options.push({
      value: worktree.id,
      label: worktree.branch,
      sublabel: worktree.available ? worktree.path : `${worktree.path}（路径缺失）`,
      disabled: !worktree.available,
    })
  }
  return options
})

// A restored draft may name a worktree that was removed or belongs to a
// non-git project: fall back to the main checkout rather than sending an id
// the server must reject.
function clampWorktreeSelection() {
  if (!projectIsGit.value || selectedWorktreeId.value === 0) {
    selectedWorktreeId.value = 0
    return
  }
  const exists = projectWorktrees.value.some(
    (entry) => entry.id === selectedWorktreeId.value && entry.available,
  )
  if (!exists) selectedWorktreeId.value = 0
}

watch(selectedProjectId, (id) => {
  if (id === null) {
    selectedWorktreeId.value = 0
    return
  }
  if (projectsStore.byId(Number(id))?.isGit) {
    void worktreesStore.load(Number(id)).then(clampWorktreeSelection)
  } else {
    selectedWorktreeId.value = 0
  }
})

watch(projectWorktrees, clampWorktreeSelection)

watch(projectIsGit, (isGit) => {
  if (!isGit) {
    selectedWorktreeId.value = 0
    return
  }
  if (selectedProjectId.value !== null) {
    void worktreesStore.load(Number(selectedProjectId.value)).then(clampWorktreeSelection)
  }
})

const projectOptions = computed<SelectOption<number>[]>(() => {
  return (projectsStore.projects ?? []).map((p) => ({
    value: p.id,
    label: p.name,
    sublabel: p.path,
  }))
})

// 三个下拉的「输入即过滤 + 命中高亮 + 两行选项 + 触发器次级说明」整套契约由
// shared/components/SearchableSelect.vue 负责（关键词一份一射，状态在组件内部），
// 这里只准备各自的 SelectOption 列表。

// A kept-alive panel keeps its watchers while another page is shown; it must
// not follow route changes made for that page.
const isNewSessionRouteActive = () =>
  route?.name === 'session-new' || route?.name === 'session-new-global'

watch(
  () => [props.projectId, route?.params?.projectId],
  ([propId, routeId], oldVal) => {
    if (!isNewSessionRouteActive()) return
    const candidate = propId ?? routeId
    if (candidate === undefined || candidate === null || candidate === '') {
      // 路由不再指向任何项目（空白新建会话入口）→ 表单也必须空着。以前这里对空值
      // 直接 return，KeepAlive 里残留的项目会留在表单上而 URL 已不含项目。
      if (oldVal) selectedProjectId.value = null
      return
    }
    const num = Number(candidate)
    if (!isNaN(num)) selectedProjectId.value = num
  },
  { immediate: true },
)

const selectedBackend = ref<BackendId | ''>(initialDraft.backend ?? '')
const messageText = ref(initialDraft.messageText ?? '')
const selectedModel = ref(initialDraft.model ?? '')
const modelOk = ref(false)
const modelFailed = ref(false)
const modelIntersectionEmpty = ref(false)
const creating = ref(false)
const textareaRef = ref<HTMLTextAreaElement | null>(null)
const toolNotice = ref('')

// Prewarmed draft session state (Option B: pre-open on capable backends like ACP).
const prewarmDraftId = ref('')
const prewarmProjectId = ref<number | null>(null)
const prewarmModels = ref<ModelInfo[] | undefined>(undefined)
const prewarmCommands = ref<PlatformCommand[] | undefined>(undefined)
const prewarmLoading = ref(false)
let prewarmToken = 0

async function discardActivePrewarm() {
  const draftId = prewarmDraftId.value
  const projId = prewarmProjectId.value ?? selectedProjectId.value
  prewarmDraftId.value = ''
  prewarmProjectId.value = null
  if (draftId && projId) {
    try {
      await discardPrewarmSession(Number(projId), draftId)
    } catch {
      // Best-effort cleanup
    }
  }
}

async function runPrewarmIfSupported() {
  const token = ++prewarmToken
  const projId = selectedProjectId.value
  const backend = selectedBackend.value
  const wtId = projectIsGit.value && selectedWorktreeId.value > 0 ? selectedWorktreeId.value : 0
  const caps = selectedCapabilities.value

  if (
    sessionMode.value !== 'agent' ||
    projId === null ||
    backend === '' ||
    !selectedEnabled.value ||
    !caps?.sessionPrewarm
  ) {
    prewarmModels.value = undefined
    prewarmCommands.value = undefined
    prewarmLoading.value = false
    modelIntersectionEmpty.value = false
    await discardActivePrewarm()
    return
  }

  const prevDraft = prewarmDraftId.value
  prewarmDraftId.value = ''
  prewarmProjectId.value = null
  prewarmLoading.value = true
  try {
    const res = await prewarmSession(Number(projId), {
      backend,
      worktreeId: wtId,
      ...(prevDraft ? { previousDraftId: prevDraft } : {}),
    })
    if (token !== prewarmToken) {
      if (res.draftId) {
        void discardPrewarmSession(Number(projId), res.draftId).catch(() => {})
      }
      return
    }
    if (res.supported && res.draftId) {
      prewarmDraftId.value = res.draftId
      prewarmProjectId.value = Number(projId)
      prewarmModels.value = res.models ?? []
      prewarmCommands.value = res.commands ?? []
      if (selectedModel.value === '' && res.defaultModel) {
        selectedModel.value = res.defaultModel
      }
    } else {
      prewarmModels.value = undefined
      prewarmCommands.value = undefined
    }
  } catch {
    if (token !== prewarmToken) return
    prewarmModels.value = undefined
    prewarmCommands.value = undefined
  } finally {
    if (token === prewarmToken) {
      prewarmLoading.value = false
    }
  }
}

watch(selectedProjectId, (newId, oldId) => {
  if (oldId && oldId !== newId) {
    draftsStore.setNewSessionDraft(
      {
        projectId: oldId,
        backend: selectedBackend.value,
        model: selectedModel.value,
        messageText: messageText.value,
        attachedImages: attachedImages.value,
        worktreeId: selectedWorktreeId.value,
        commentCards: commentCards.value,
        attachedRolePrompt: attachedRolePrompt.value,
        attachedFlowPrompt: attachedFlowPrompt.value,
        attachedSessions: attachedSessions.value,
        attachedKnowledgeDocs: attachedKnowledgeDocs.value,
      },
      oldId,
    )
  }

  // 项目被清空（空白新建会话入口）时同样有一份 global 草稿：回显它的内容，
  // 而不是把上一个项目的输入留在框里。
  isRestoringDraft = true
  draftsStore.setActiveNewSessionProject(newId === null ? null : Number(newId))
  const targetDraft = draftsStore.getNewSessionDraft(newId)
  messageText.value = targetDraft.messageText || ''
  commentCards.value = Array.isArray(targetDraft.commentCards) ? [...targetDraft.commentCards] : []
  // Drafts carry the backend explicitly; the project entity itself is
  // backend-agnostic, so fall straight to the first selectable backend.
  const preferredBackend = targetDraft.backend || firstSelectableBackend()
  selectedBackend.value = selectableBackends.value.some(
    (entry) => entry.backend === preferredBackend,
  )
    ? preferredBackend
    : firstSelectableBackend()
  selectedModel.value = targetDraft.model || ''
  attachedRolePrompt.value = targetDraft.attachedRolePrompt ?? null
  attachedFlowPrompt.value = targetDraft.attachedFlowPrompt ?? null
  attachedSessions.value = Array.isArray(targetDraft.attachedSessions)
    ? [...targetDraft.attachedSessions]
    : []
  attachedKnowledgeDocs.value = Array.isArray(targetDraft.attachedKnowledgeDocs)
    ? [...targetDraft.attachedKnowledgeDocs]
    : []
  selectedWorktreeId.value = targetDraft.worktreeId ?? 0
  if (newId && projectsStore.byId(Number(newId))?.isGit) {
    void worktreesStore.load(Number(newId)).then(clampWorktreeSelection)
  } else {
    selectedWorktreeId.value = 0
  }
  attachedImages.value = Array.isArray(targetDraft.attachedImages) ? [...targetDraft.attachedImages] : []
  void nextTick(() => {
    isRestoringDraft = false
  })

  if (newId && Number(newId) !== Number(props.projectId) && isNewSessionRouteActive()) {
    if (router && typeof router.replace === 'function') {
      void router.replace({
        name: 'session-new',
        params: { projectId: String(newId) },
      })
    }
  }
})

watch(messageText, (val) => {
  if (isRestoringDraft) return
  draftsStore.setNewSessionDraft({ messageText: val }, selectedProjectId.value)
})

watch(selectedBackend, (val) => {
  if (isRestoringDraft) return
  draftsStore.setNewSessionDraft({ backend: val }, selectedProjectId.value)
})

watch(selectedModel, (val) => {
  if (isRestoringDraft) return
  draftsStore.setNewSessionDraft({ model: val }, selectedProjectId.value)
})

watch(
  [attachedRolePrompt, attachedFlowPrompt, attachedSessions, attachedKnowledgeDocs],
  ([role, flow, refs, knowledgeDocs]) => {
    if (isRestoringDraft) return
    draftsStore.setNewSessionDraft(
      {
        attachedRolePrompt: role,
        attachedFlowPrompt: flow,
        attachedSessions: refs,
        attachedKnowledgeDocs: knowledgeDocs,
      },
      selectedProjectId.value,
    )
  },
  { deep: true },
)

watch(selectedWorktreeId, (val) => {
  if (isRestoringDraft) return
  draftsStore.setNewSessionDraft({ worktreeId: val }, selectedProjectId.value)
})

const selectedCapabilities = computed(() =>
  selectedBackend.value === '' ? null : agents.capabilitiesFor(selectedBackend.value),
)

const selectedEnabled = computed(
  () => selectedBackend.value !== '' && agents.backendEnabledFor(selectedBackend.value),
)

watch(
  () => [
    sessionMode.value,
    selectedProjectId.value,
    selectedWorktreeId.value,
    selectedBackend.value,
    selectedCapabilities.value?.sessionPrewarm,
    selectedEnabled.value,
  ],
  () => {
    void runPrewarmIfSupported()
  },
  { immediate: true },
)

onBeforeUnmount(() => {
  ++prewarmToken
  void discardActivePrewarm()
})

// Dropdown autocomplete for slash commands, workspace files (@) and session mentions (@)
const dropdown = useComposerDropdown({
  sources: [
    new ProviderSlashSource(
      () => selectedProjectId.value ?? 0,
      () => '',
      () => selectedBackend.value || '',
      () => selectedWorktreeId.value,
      () => prewarmCommands.value,
    ),
    new WorkspaceFileSource(
      () => selectedProjectId.value ?? 0,
      () => selectedWorktreeId.value,
    ),
    new PromptMentionSource(
      () => promptsStore.prompts ?? [],
      () => true,
      attachPromptTag,
    ),
    // Session references query the project's live backend session list and are
    // gated by the selected backend's sessionReference capability.
    new SessionMentionSource(
      () => selectedProjectId.value ?? 0,
      () => '',
      attachSessionTag,
      () => sessionMode.value !== 'collab' && selectedCapabilities.value?.sessionReference === true,
    ),
    new KnowledgeMentionSource(attachKnowledgeDocTag),
  ],
  text: messageText,
  onApplyText: (newText, newCursor) => {
    messageText.value = newText
    void nextTick(() => {
      if (textareaRef.value) {
        textareaRef.value.focus()
        textareaRef.value.setSelectionRange(newCursor, newCursor)
      }
    })
  },
})

function onTextareaInput() {
  if (textareaRef.value) {
    void dropdown.onInput(textareaRef.value)
  }
}

function onCompositionEnd() {
  if (textareaRef.value) {
    dropdown.onCompositionEnd(textareaRef.value)
  }
}

function interceptComposerKeydown(event: KeyboardEvent) {
  // 交给 frame 的 interceptKeydown：补全浮层优先取用方向键 / Enter / Esc。
  return dropdown.onKeydown(event)
}

function onComposerReady(element: HTMLTextAreaElement) {
  textareaRef.value = element
}

// Image and file attachment support
const {
  attachedImages,
  previewModalImage,
  fileInputRef,
  removeImage,
  openImagePreview,
  triggerFileInput,
  handleUploadedFiles,
  onFileInput: handleFileInput,
  onPaste,
  onDragOver,
  onDrop: handleDrop,
} = useAttachmentUploader({
  initialImages: initialDraft.attachedImages,
  onNotice: (msg) => {
    toolNotice.value = msg
  },
})

watch(
  attachedImages,
  (val) => {
    if (isRestoringDraft) return
    draftsStore.setNewSessionDraft({ attachedImages: val }, selectedProjectId.value)
  },
  { deep: true },
)

function onFileInput(event: Event) {
  handleFileInput(event, (snippet) => {
    const prefix = messageText.value.trim() ? '\n\n' : ''
    messageText.value += `${prefix}${snippet}`
  })
}

function onDrop(event: DragEvent) {
  handleDrop(event, (snippet) => {
    const prefix = messageText.value.trim() ? '\n\n' : ''
    messageText.value += `${prefix}${snippet}`
  })
}

const hasContent = computed(
  () =>
    messageText.value.trim() !== '' ||
    attachedImages.value.length > 0 ||
    commentCards.value.length > 0 ||
    (!isSlashMode.value &&
      (attachedRolePrompt.value !== null ||
        attachedFlowPrompt.value !== null ||
        attachedSessions.value.length > 0 ||
        attachedKnowledgeDocs.value.length > 0)),
)

// A first message that needs a model (the backend supports choosing one) waits
// for the model list, which is always available: a backend's catalog is scoped to
// the project, not to a running instance, so creating the very first session of a
// project can still name a model. Until the list arrives the create is held back
// rather than silently sending on the backend's default model.
const firstMessageReady = computed(() => {
  if (!hasContent.value) return true
  if (!selectedCapabilities.value?.modelSelection) return true
  if (modelOk.value && selectedModel.value !== '') return true
  if (modelFailed.value) return true
  return false
})

// Only platform-enabled backends may be chosen for a new session. The server also
// enforces this, and disabled backends are not offered in the switch at all.
const selectableBackends = computed(() => agents.backends.filter((entry) => entry.enabled !== false))

const sortedBackends = computed(() =>
  [...selectableBackends.value].sort((a, b) => a.order - b.order),
)

function firstSelectableBackend(): BackendId | '' {
  return selectableBackends.value[0]?.backend ?? ''
}

// A restored draft may name a backend the operator has since disabled: fall
// back to the first selectable one rather than showing an unpressable choice.
watch(selectableBackends, (list) => {
  if (selectedBackend.value === '') return
  if (!list.some((entry) => entry.backend === selectedBackend.value)) {
    selectedBackend.value = list[0]?.backend ?? ''
    selectedModel.value = ''
    modelOk.value = false
  }
})

const canCreate = computed(() => {
  if (selectedProjectId.value === null || creating.value) return false
  if (sessionMode.value === 'collab') {
    return selectedGroupId.value !== null && hasContent.value
  }
  return (
    selectedBackend.value !== '' &&
    selectedEnabled.value &&
    firstMessageReady.value
  )
})

const createLabel = computed(() => {
  if (creating.value) return sessionMode.value === 'collab' ? '启动中…' : '创建中…'
  if (sessionMode.value === 'collab') return '创建并启动协同'
  return hasContent.value ? '创建并开始对话' : '新建会话'
})

// 关联项目与协同团队现在都可能空着，发送按钮的 title 要说清缺的是哪一项，
// 否则按钮只是按不下去，用户以为坏了。
const createBlockReason = computed(() => {
  if (creating.value) return ''
  if (selectedProjectId.value === null) return '请先选择关联的项目'
  if (sessionMode.value === 'collab') {
    if (selectedGroupId.value === null) return '请先选择协同团队'
    if (!hasContent.value) return '请输入协同任务目标'
    return ''
  }
  if (selectedBackend.value === '' || !selectedEnabled.value) return '请先选择可用的 Agent'
  if (!firstMessageReady.value) return '请输入首条消息（或等模型列表就绪）'
  return ''
})

const sendTitle = computed(() =>
  createBlockReason.value || (sendShortcut.value === 'enter' ? '发送 (Enter)' : '发送 (Ctrl+Enter)'),
)

onMounted(async () => {
  void promptsStore.loadPrompts()
  // 协同团队同样不替用户挑：自动选中第一个团队会让协同会话静默建到没选过的团队上。
  void groupsStore.loadGroups().catch(() => {})
  await agents.loadBackends()
  if (Array.isArray(projectsStore.projects) && projectsStore.projects.length === 0) {
    await projectsStore.load()
  }
  if (
    selectedBackend.value === '' ||
    !selectableBackends.value.some((entry) => entry.backend === selectedBackend.value)
  ) {
    selectedBackend.value = firstSelectableBackend()
  }
  textareaRef.value?.focus()
})

function selectBackend(backend: BackendId) {
  if (!agents.backendEnabledFor(backend)) return
  if (selectedBackend.value === backend) return
  selectedBackend.value = backend
  selectedModel.value = ''
  modelOk.value = false
}

// The panel can stay mounted after a session is created (kept alive), so the
// composer's own state is cleared too, not only the stored draft.
function resetComposer() {
  isRestoringDraft = true
  messageText.value = ''
  attachedImages.value = []
  commentCards.value = []
  attachedRolePrompt.value = null
  attachedFlowPrompt.value = null
  attachedSessions.value = []
  attachedKnowledgeDocs.value = []
  selectedExecutionMode.value = 'build'
  void nextTick(() => {
    isRestoringDraft = false
  })
}

async function createSession() {
  const targetProjectId = selectedProjectId.value
  if (!targetProjectId) {
    toolNotice.value = '请先选择关联的项目'
    return
  }

  if (sessionMode.value === 'collab') {
    if (!selectedGroupId.value) {
      toolNotice.value = '请先选择协同团队'
      return
    }
    const rawText = messageText.value.trim()
    if (!rawText) {
      toolNotice.value = '请输入协同任务目标'
      return
    }
    creating.value = true
    toolNotice.value = ''
    try {
      let finalPrompt: string
      if (isSlashCommandInput(rawText)) {
        finalPrompt = messageText.value
      } else {
        const textToSend = await resolveSessionMentions(targetProjectId, rawText, (targetId, options) =>
          getSessionHistory(targetProjectId, targetId, options),
        )
        const textWithCards = buildCodeCommentsMessage(commentCards.value, textToSend)
        const sessionContexts: string[] = []
        const knowledgeContexts =
          attachedKnowledgeDocs.value.length > 0
            ? buildKnowledgeDocTags(attachedKnowledgeDocs.value)
            : []
        finalPrompt = assembleComposerMessage({
          role: attachedRolePrompt.value,
          flow: attachedFlowPrompt.value,
          userText: textWithCards,
          sessionContexts,
          knowledgeContexts,
        })
      }

      const res = await groupsStore.createCollabSession(selectedGroupId.value, {
        projectId: targetProjectId,
        worktreeId: projectIsGit.value && selectedWorktreeId.value > 0 ? selectedWorktreeId.value : 0,
        prompt: finalPrompt,
      })
      creating.value = false
      if (res && res.session) {
        const sessionId = res.session.id || (res.session as any).ID
        draftsStore.clearNewSessionDraft(targetProjectId)
        resetComposer()
        emit('created', sessionId, targetProjectId)
      }
    } catch (err: any) {
      creating.value = false
      toolNotice.value = err?.message || '创建协同会话失败'
    }
    return
  }

  if (selectedBackend.value === '' || creating.value || !selectedEnabled.value) return
  if (!firstMessageReady.value) return
  creating.value = true
  toolNotice.value = ''
  const rawText = messageText.value.trim()
  let textToSend = ''
  let finalMessage = ''
  if (isSlashCommandInput(rawText)) {
    textToSend = messageText.value
    finalMessage = messageText.value
  } else {
    textToSend =
      rawText !== ''
        ? await resolveSessionMentions(targetProjectId, rawText, (targetId, options) =>
            getSessionHistory(targetProjectId, targetId, options),
          )
        : ''
    const textWithCards = buildCodeCommentsMessage(commentCards.value, textToSend)
    const sessionContexts =
      attachedSessions.value.length > 0 && selectedCapabilities.value?.sessionReference === true
        ? buildReferencedSessionTags(attachedSessions.value)
        : []
    const knowledgeContexts =
      attachedKnowledgeDocs.value.length > 0
        ? buildKnowledgeDocTags(attachedKnowledgeDocs.value)
        : []
    finalMessage = assembleComposerMessage({
      role: attachedRolePrompt.value,
      flow: attachedFlowPrompt.value,
      userText: textWithCards,
      sessionContexts,
      knowledgeContexts,
    })
  }
  // The model is part of the session's identity, not only of its first turn, so
  // it rides the create request even when no message is sent: the session is
  // created on the model the user saw, and the conversation opens on it.
  const withModel =
    selectedCapabilities.value?.modelSelection === true &&
    modelOk.value &&
    selectedModel.value !== ''
  const withPlanMode =
    selectedCapabilities.value?.planMode === true && selectedExecutionMode.value === 'plan'
  const draftToPromote = prewarmDraftId.value
  const promotedCommands = prewarmCommands.value ? [...prewarmCommands.value] : undefined
  const created = await sessions.createSession(
    targetProjectId,
    {
      backend: selectedBackend.value,
      ...(projectIsGit.value && selectedWorktreeId.value > 0
        ? { worktreeId: selectedWorktreeId.value }
        : {}),
      ...(finalMessage !== '' ? { message: finalMessage } : {}),
      ...(withModel ? { model: selectedModel.value } : {}),
      ...(withPlanMode ? { executionMode: selectedExecutionMode.value } : {}),
      ...(attachedImages.value.length > 0 ? { images: attachedImages.value } : {}),
      ...(draftToPromote ? { draftId: draftToPromote } : {}),
    },
    // A failed first message re-opens the composer with the user's own text
    // only, never the prompt block that rides in front of it.
    { userMessage: textToSend },
  )
  creating.value = false
  if (created) {
    if (draftToPromote && prewarmDraftId.value === draftToPromote) {
      prewarmDraftId.value = ''
      prewarmProjectId.value = null
      prewarmCommands.value = undefined
    }
    if (draftToPromote && promotedCommands && promotedCommands.length > 0) {
      sessions.setSessionCommandsCache(created.id, promotedCommands)
    }
    draftsStore.clearNewSessionDraft(targetProjectId)
    resetComposer()
    emit('created', created.id, targetProjectId)
  }
}
</script>

<template>
  <div class="new-session-layout" data-test="new-session-layout">
    <div class="new-session-main">
      <section class="new-session" aria-label="新建会话">
    <div class="new-session-inner">
      <div class="new-session-header flex items-center justify-between mb-4">
        <div>
          <h1>新建会话</h1>
          <p class="subtitle">选择会话模式与后端，描述你要做的事</p>
        </div>
        <div class="session-mode-switch-group">
          <div class="inline-flex p-0.5 rounded-lg bg-[var(--color-surface-muted)] border border-[var(--color-border)] select-none">
            <button
              type="button"
              class="px-3 py-1 text-xs font-medium rounded transition-colors"
              :class="sessionMode === 'agent' ? 'bg-[var(--color-surface)] text-[var(--color-text)] shadow-sm' : 'text-[var(--color-text-muted)] hover:text-[var(--color-text)]'"
              data-test="mode-agent"
              @click="sessionMode = 'agent'"
            >
              单 Agent
            </button>
            <button
              type="button"
              class="px-3 py-1 text-xs font-medium rounded transition-colors flex items-center gap-1.5"
              :class="sessionMode === 'collab' ? 'bg-[var(--color-surface)] text-[var(--color-text)] shadow-sm' : 'text-[var(--color-text-muted)] hover:text-[var(--color-text)]'"
              data-test="mode-collab"
              @click="sessionMode = 'collab'"
            >
              <svg viewBox="0 0 16 16" width="12" height="12" fill="none" stroke="currentColor" stroke-width="1.8">
                <circle cx="8" cy="8" r="3" />
                <path d="M8 1v2M8 13v2M1 8h2M13 8h2" />
              </svg>
              <span>团队协同</span>
            </button>
          </div>
        </div>
      </div>

      <form class="create-session" @submit.prevent="createSession">
        <div class="project-selector-group">
          <label for="project-select" class="project-label">关联项目</label>
          <SearchableSelect
            id="project-select"
            v-model="selectedProjectId"
            class="project-select"
            data-test="project-select"
            placeholder="请选择项目…"
            no-data-text="暂无可选项目"
            mono-sub
            :options="projectOptions"
          />
          <div
            v-if="Array.isArray(projectsStore.projects) && projectsStore.projects.length === 0"
            class="no-projects-hint"
            data-test="no-projects-hint"
          >
            <span>暂无可用项目：</span>
            <button
              type="button"
              class="btn-proj-link"
              data-test="btn-create-project"
              @click="emit('manage', 'create', null)"
            >
              新建项目
            </button>
          </div>
        </div>

        <div v-if="projectIsGit" class="worktree-selector-group" data-test="worktree-selector">
          <div class="worktree-selector-head">
            <label for="worktree-select" class="worktree-label">工作树</label>
            <RouterLink
              v-if="projectWorktrees.length === 0 && !worktreesStore.isLoading(Number(selectedProjectId))"
              class="worktree-settings-link"
              :to="{ name: 'project-settings', params: { projectId: String(selectedProjectId) } }"
            >
              前往项目设置创建工作树
            </RouterLink>
          </div>
          <SearchableSelect
            id="worktree-select"
            v-model="selectedWorktreeId"
            class="worktree-select"
            data-test="worktree-select"
            placeholder="主工作区"
            no-data-text="没有匹配的工作树"
            mono-sub
            :options="worktreeOptions"
          />
        </div>

        <div class="agent-selector-group">
          <template v-if="sessionMode === 'agent'">
            <span class="agent-label">Agent</span>
            <AgentSwitch v-model="selectedBackend" :backends="sortedBackends" :loaded="agents.backendsLoaded" />
          </template>
          <template v-else>
            <span class="agent-label">协同团队</span>
            <div class="flex-1">
              <SearchableSelect
                id="group-select"
                v-model="selectedGroupId"
                class="group-select"
                data-test="group-select"
                placeholder="请选择协同团队…"
                no-data-text="没有匹配的协同团队"
                :options="groupOptions"
              />
              <div v-if="(groupsStore.groups ?? []).length === 0 && !groupsStore.loading" class="text-xs text-[var(--color-text-muted)] mt-1">
                暂无协同团队，可前往 <RouterLink class="text-accent underline" to="/groups">团队中心</RouterLink> 创建。
              </div>
              <div v-else-if="selectedGroup" class="mt-2 p-2.5 rounded bg-[var(--color-surface-muted)] border border-[var(--color-border)] text-xs flex items-center justify-between">
                <div class="flex items-center gap-2">
                  <span class="w-1.5 h-1.5 rounded-full bg-accent" />
                  <span class="font-medium text-[var(--color-text)]">{{ selectedGroup.name }}</span>
                  <span class="text-[var(--color-text-muted)] text-2xs font-mono">中枢大脑: {{ selectedGroup.orchestratorModel }}</span>
                </div>
                <div class="text-[var(--color-text-muted)] text-2xs font-mono tabular-nums">
                  {{ selectedGroup.memberCount }} 位协同专家 · 自动执行
                </div>
              </div>
            </div>
          </template>
        </div>

        <ChatComposerFrame
          v-model="messageText"
          input-id="first-message"
          label="会话描述"
          :placeholder="textareaPlaceholder"
          :min-lines="5"
          :max-lines="10"
          :can-send="canCreate"
          :send-label="creating ? '创建中…' : '发送'"
          :send-title="sendTitle"
          :send-shortcut="sendShortcut"
          :send-menu-open="sendMenuOpen"
          :intercept-keydown="interceptComposerKeydown"
          @update:send-menu-open="onSendMenuOpenChange"
          @set-shortcut="chooseSendShortcut"
          @submit="createSession"
          @input="onTextareaInput"
          @compositionstart="dropdown.onCompositionStart"
          @compositionend="onCompositionEnd"
          @paste="onPaste"
          @dragover="onDragOver"
          @drop="onDrop"
          @ready="onComposerReady"
        >
          <template #overlay>
            <ComposerDropdown
              v-if="dropdown.isOpen.value"
              :items="dropdown.items.value"
              :selected-index="dropdown.selectedIndex.value"
              :loading="dropdown.loading.value"
              :sub-mode="dropdown.mentionSubMode.value"
              @select="dropdown.selectItem"
              @exit-sub-mode="dropdown.exitSubMode"
            />
          </template>

          <template #tags>
            <ComposerAttachmentTags
              :role-prompt="attachedRolePrompt"
              :flow-prompt="attachedFlowPrompt"
              :sessions="attachedSessions"
              :knowledge-docs="attachedKnowledgeDocs"
              :disabled-by-slash="isSlashMode"
              @remove-role="removeRoleTag"
              @remove-flow="removeFlowTag"
              @remove-session="removeSessionTag"
              @remove-knowledge="removeKnowledgeDocTag"
            />
            <ComposerCommentCards
              :cards="commentCards"
              @remove="onRemoveCodeComment"
              @locate="onLocateCodeComment"
            />
          </template>

          <template #attachments>
            <ComposerImageTray
              :images="attachedImages"
              @remove="removeImage"
              @preview="openImagePreview"
            />
          </template>

          <template #bar-left>
            <button
              type="button"
              class="composer-tool-btn composer-plus-btn"
              title="添加图片或文件"
              aria-label="添加图片或文件"
              data-test="attach-image-btn"
              @click="triggerFileInput"
            >
              +
            </button>
            <input
              ref="fileInputRef"
              type="file"
              multiple
              style="display: none;"
              data-test="file-input"
              @change="onFileInput"
            />
            <ModelSelect
              v-if="sessionMode === 'agent' && selectedCapabilities?.modelSelection && selectedBackend !== ''"
              v-model="selectedModel"
              :key="selectedBackend"
              :backend="selectedBackend"
              :model-selection="true"
              :live-models="prewarmModels"
              :prewarm-loading="prewarmLoading"
              @status="modelOk = $event"
              @failed="modelFailed = $event"
              @intersection-empty="modelIntersectionEmpty = $event"
            />
            <ExecutionModeSwitch
              v-if="sessionMode === 'agent' && selectedCapabilities?.planMode"
              v-model="selectedExecutionMode"
            />
          </template>

          <template #bar-right>
            <PromptPolishButton
              :draft-text="messageText"
              @confirm="(text) => { messageText = text; textareaRef?.focus() }"
            />
          </template>
        </ChatComposerFrame>
        <p v-if="toolNotice" class="notice-bar" role="status">{{ toolNotice }}</p>
        <p v-if="hasContent && !firstMessageReady" class="hint" data-test="model-required-hint">
          模型列表尚未就绪，暂时无法发送首条消息。
        </p>
        <p v-if="modelIntersectionEmpty" class="hint" data-test="model-intersection-empty-hint">
          平台已启用模型与后端当前可用模型无交集，请前往
          <RouterLink :to="{ name: 'agents' }" data-test="model-refresh-link">Agent 设置</RouterLink>
          刷新或启用模型。
        </p>

        <!-- A refused session usually means the machine-wide service is not running.
             The platform will not start it for you, so the refusal says where to. -->
        <p v-if="sessions.error" class="page-error" role="alert" data-test="new-session-error">
          {{ sessions.error }}
          <RouterLink
            v-if="sessions.errorCode === 'service_not_running'"
            :to="{ name: 'agents' }"
            data-test="new-session-service-link"
            >前往 Agent 配置</RouterLink
          >
        </p>
      </form>
    </div>

    <ImagePreviewModal
      v-if="previewModalImage"
      :image="previewModalImage"
      :visible="true"
      @close="previewModalImage = null"
    />
      </section>
    </div>
  </div>
</template>

<style scoped>
.new-session-layout {
  display: flex;
  flex-direction: row;
  height: 100%;
  width: 100%;
  overflow: hidden;
  position: relative;
}

.new-session-main {
  flex: 1 1 0%;
  min-width: 0;
  height: 100%;
  overflow-y: auto;
  display: flex;
  flex-direction: column;
}

.new-session {
  display: flex;
  justify-content: center;
  padding: 3rem 1rem;
  min-height: 100%;
  box-sizing: border-box;
}

.new-session-inner {
  width: min(48rem, 100%);
  display: flex;
  flex-direction: column;
  gap: 0.5rem;
}

.new-session h1 {
  font-size: 1.25rem;
  font-weight: 600;
  letter-spacing: -0.02em;
  margin: 0;
  text-align: left;
}

.subtitle {
  margin: 0.25rem 0 0.75rem;
  text-align: left;
  color: var(--color-text-muted);
  font-size: 0.75rem;
}

.project-selector-group {
  display: flex;
  align-items: center;
  gap: 0.75rem;
  margin-bottom: 0.5rem;
  padding: 0.5rem 0.75rem;
  background: var(--color-surface);
  border: 1px solid var(--color-border);
  border-radius: 6px;
}

.project-label {
  font-size: 0.75rem;
  font-weight: 500;
  color: var(--color-text-muted);
  white-space: nowrap;
}

.project-select {
  /* 只接手布局：控件本体（高度 / 描边 / 背景）归 Element Plus 与 token 层。 */
  flex: 1;
  min-width: 0;
}

.worktree-selector-group {
  display: flex;
  flex-direction: column;
  gap: 0.35rem;
  margin-bottom: 0.5rem;
  padding: 0.5rem 0.75rem;
  background: var(--color-surface);
  border: 1px solid var(--color-border);
  border-radius: 6px;
}

.worktree-selector-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 0.75rem;
}

.worktree-label {
  font-size: 0.75rem;
  font-weight: 500;
  color: var(--color-text-muted);
  white-space: nowrap;
}

.worktree-settings-link {
  font-size: 0.75rem;
  color: var(--color-primary);
  text-decoration: none;
  white-space: nowrap;
}

.worktree-settings-link:hover {
  text-decoration: underline;
}

.worktree-select {
  flex: 1;
  min-width: 0;
}

.no-projects-hint {
  display: flex;
  align-items: center;
  gap: 0.4rem;
  font-size: 0.82rem;
  color: var(--color-text-muted);
  white-space: nowrap;
}

.btn-proj-link {
  background: none;
  border: none;
  color: var(--color-primary);
  cursor: pointer;
  padding: 0;
  font: inherit;
  font-size: 0.82rem;
  text-decoration: underline;
}

.btn-proj-link:hover {
  color: var(--color-primary-hover);
}

.create-session {
  display: flex;
  flex-direction: column;
  gap: 0.6rem;
}

.agent-selector-group {
  display: flex;
  flex-direction: column;
  gap: 0.35rem;
  padding: 0.5rem 0.75rem;
  background: var(--color-surface);
  border: 1px solid var(--color-border);
  border-radius: 6px;
}

.agent-label {
  font-size: 0.75rem;
  font-weight: 500;
  color: var(--color-text-muted);
}

.composer-tool-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  height: 28px;
  width: 28px;
  padding: 0;
  border: 1px solid var(--color-border-strong);
  border-radius: var(--radius);
  background: var(--color-surface-muted);
  color: var(--color-text);
  font-size: 0.88rem;
  cursor: pointer;
  transition: all 0.15s ease;
}

.composer-tool-btn:hover:not(:disabled) {
  border-color: var(--color-primary);
  background: var(--color-surface);
}

.composer-plus-btn {
  font-size: 1.15rem;
  font-weight: 500;
  line-height: 1;
}

.hint {
  margin: 0;
  font-size: 0.8rem;
  color: var(--color-text-muted);
}

.notice-bar {
  margin: 0;
  padding: 0.35rem 0.75rem;
  border-radius: 6px;
  background: var(--color-warning-soft, rgba(234, 179, 8, 0.15));
  color: var(--color-warning, #ca8a04);
  font-size: 0.82rem;
}

.page-error {
  margin: 0;
  padding: 0.6rem 0.8rem;
  border-radius: 8px;
  background: var(--color-danger-soft, #fee2e2);
  color: var(--color-danger, #b91c1c);
  font-size: 0.85rem;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 0.5rem;
}

.page-error a {
  color: inherit;
  font-weight: 600;
  text-decoration: underline;
}
</style>
