<script setup lang="ts">
// Renders one session's message log. A user turn is a right-aligned bubble,
// agent replies are full-width markdown text, and agent activity (reasoning +
// tool calls) is grouped into collapsible step cards like the opencode desktop
// client: consecutive thinking/tool entries between two messages form one step
// group whose summary names the tools involved. Each tool call and its result
// is still one collapsed block inside the group. Tool activity shows only when
// the session's capabilities declare tool-call events. User turns, reasoning
// and tool output stay literal text; agent replies render as sanitized markdown
// (see ../markdown), so backend content cannot inject live markup. An agent
// reply is cut around its ```plantuml fences first (see ../markdown-segments).
// Subagent tool calls offer a popup dialog with the full input/output.

// The log can render split across the chat panel's two columns: display="messages"
// shows only user/agent message and error entries for the left column, while
// display="activity" shows only the thinking/tool entries for the right activity
// pane. The activity pane renders a flat list — no step grouping — where
// thinking, edit, shell and question cards fold (and start expanded) while every
// other tool call is a single summary line, and a subagent call is a named row
// with a button that opens its detail. A card body that carries a tool's output
// (a shell log, an edit diff) shows its first 15 rows with a centered ▼ that
// expands the rest, so a long output never dominates the pane. display="all"
// (the default) keeps the legacy interleaved log.
import { computed, reactive, ref } from 'vue'
import { copyToClipboard } from '../../../shared/clipboard'
import { formatMessageTime } from '../../../shared/format'
import { renderMarkdown } from '../../../shared/markdown'
import { handleCodeCopyClick } from '../../../shared/markdown-code-copy'
import { splitDiagramBlocks } from '../../../shared/markdown-segments'
import { imageSource } from '../../../shared/imageSource'
import PlantumlBlock from '../../../shared/components/diagrams/PlantumlBlock.vue'
import MermaidBlock from '../../../shared/components/diagrams/MermaidBlock.vue'
import FoldableUserText from './FoldableUserText.vue'
import SessionActivityLog from './SessionActivityLog.vue'
import EditToolBlock from './EditToolBlock.vue'
import ToolOutput from './ToolOutput.vue'
import ImagePreviewModal from './ImagePreviewModal.vue'
import RunningIndicator from '../../../shared/components/RunningIndicator.vue'
import {
  parseUserMessageBlocks,
  promptBlockLabel,
  type ParsedUserMessage,
} from '../../../shared/utils/promptBlock'
import type { Capabilities, TurnProgress } from '../../../api/sessions'
import type { ImageAttachment } from '../../../api/messageTypes'
import type { ChatEntry } from '../state/entry'
import type { StreamStatus } from '../../../stores/sessions'
import * as log from './logModel'

const props = defineProps<{
  messages: ChatEntry[]
  capabilities?: Capabilities | null
  streamStatus?: StreamStatus
  display?: 'all' | 'messages' | 'activity' | 'chat'
  running?: boolean
  turnProgress?: TurnProgress | null
  // Pure-chat message actions. Agent session panels leave these off.
  canEditUserMessages?: boolean
  canRegenerateEntryId?: string | null
  logLabel?: string
}>()

const emit = defineEmits<{
  edit: [entry: ChatEntry]
  regenerate: [entry: ChatEntry]
  'open-file': [filePath: string]
  'open-activity': []
}>()

function handleFoldableOpenFile(filePath: string, line?: number) {
  const target = line ? `${filePath}#L${line}` : filePath
  emit('open-file', target)
}

function handleMarkdownContentClick(event: MouseEvent) {
  handleCodeCopyClick(event)

  const target = event.target as HTMLElement | null
  const link = target?.closest('a')
  if (!link) return

  const href = link.getAttribute('href')
  if (!href) return

  if (/^(?:https?:\/\/|mailto:|tel:)/i.test(href)) {
    if (!link.getAttribute('target')) {
      link.setAttribute('target', '_blank')
      link.setAttribute('rel', 'noopener noreferrer')
    }
    return
  }

  // Intercept local or workspace file links to open directly in the file panel
  event.preventDefault()
  event.stopPropagation()
  emit('open-file', href)
}

// The whole render model — call/result joins, step groups, subagent facts and
// question payloads are derived by ./logModel; this component only owns the
// display mode, the manually-opened state and the flat-activity fold state.
const model = computed(() => log.buildLogModel(props.messages))
const resultForCall = (entry: ChatEntry) => model.value.resultForCall(entry)
// A call with no result reads "running" only while its turn is alive; after the
// turn ended nothing can answer it, so it reads as unfinished instead of
// spinning forever.
const pendingToolLabel = () => log.pendingToolLabel(props.running === true)

// A user message may open with a Role/Flow prompt block. Parsing is done once
// per entry so the template can ask for the block without re-parsing the full
// message on every expression.
const parsedUserMessages = computed(() => {
  const map = new Map<string, ParsedUserMessage>()
  for (const entry of props.messages) {
    if (entry.kind !== 'message' || entry.role !== 'user') continue
    const parsed = parseUserMessageBlocks(entry.text)
    if (parsed.role || parsed.flow || parsed.sessions.length > 0 || parsed.knowledgeDocs.length > 0) {
      map.set(entry.id, parsed)
    }
  }
  return map
})
const parsedUserMessageFor = (entry: ChatEntry): ParsedUserMessage | null =>
  parsedUserMessages.value.get(entry.id) ?? null

// Template-facing helpers: same names the template already uses, each backed
// by the pure model. The lookup-carrying ones (subagent facts, step summary,
// edit diffs) get the model's result lookup.
const toolName = (entry: ChatEntry) => log.toolName(entry)
const toolArgument = (entry: ChatEntry) => log.toolArgument(entry)
const prettyInput = (entry: ChatEntry) => log.prettyInput(entry)
function toolEventsVisible(): boolean {
  return log.toolEventsVisible(props.capabilities)
}
const modelLabel = (m: NonNullable<ChatEntry['model']>) => log.modelLabel(m)
const stepSummary = (entries: ChatEntry[]) => log.stepSummary(entries, resultForCall, props.running === true)
const stepCategoryCounts = (entries: ChatEntry[]) => log.stepCategoryCounts(entries)
const formatThinkingLabel = (durationMs?: number) => log.formatThinkingLabel(durationMs)
const formatToolStepPrefix = (entry: ChatEntry) => log.formatToolStepPrefix(entry)
const formatToolStepTarget = (entry: ChatEntry) => log.formatToolStepTarget(entry)
const stepPendingSuffix = (entries: ChatEntry[]) => {
  const pending = entries.some((entry) => entry.kind === 'tool_call' && !resultForCall(entry))
  return pending ? (props.running === true ? ' · 运行中' : ' · 未完成') : ''
}
const isSingleThinkingBlock = (entries: ChatEntry[]) =>
  entries.length === 1 && entries[0].kind === 'thinking'
const isSubagentCall = (entry: ChatEntry) => log.isSubagentCall(entry, resultForCall)
const subagentSessionId = (entry: ChatEntry) => log.subagentSessionId(entry, resultForCall)
const subagentName = (entry: ChatEntry) => log.subagentName(entry)
const editPathFor = (entry: ChatEntry) => log.editPathFor(entry)
const editDiffFor = (entry: ChatEntry) => log.editDiffFor(entry, resultForCall)
const toolIcon = (entry: ChatEntry) => log.toolIcon(entry)
const toolSummaryText = (entry: ChatEntry) => log.toolSummaryText(entry, resultForCall)
const isEditCall = log.isEditCall
const isShellCall = log.isShellCall
const isQuestionCall = log.isQuestionCall
const questionItems = log.questionItems
const questionAnswersFor = (entry: ChatEntry) => {
  const items = log.questionItems(entry)
  return log.extractQuestionAnswers(items, resultForCall(entry))
}
const questionAnswersList = (entry: ChatEntry) => {
  const items = log.questionItems(entry)
  return log.formatQuestionAnswersList(items, resultForCall(entry))
}
const rawQuestionAnswerText = (entry: ChatEntry) => {
  const res = resultForCall(entry)
  if (!res || !res.text) return ''
  return res.text.replace(/^已回答[:：]\s*/, '').trim() || res.text
}

const parseQuestionErrorText = (raw?: string): string => {
  if (!raw) return ''
  const trimmed = raw.trim()
  if (!trimmed.startsWith('{')) return ''
  try {
    const parsed = JSON.parse(trimmed) as { error?: unknown }
    if (parsed && typeof parsed.error === 'string' && parsed.error.trim()) {
      return parsed.error.trim()
    }
  } catch {
    // Ignore non-JSON output
  }
  return ''
}

const isQuestionResultError = (entry: ChatEntry): boolean => {
  const res = resultForCall(entry)
  if (!res) return false
  if (res.isError) return true
  return parseQuestionErrorText(res.text) !== ''
}

const questionResultErrorText = (entry: ChatEntry): string => {
  const res = resultForCall(entry)
  if (!res) return ''
  return parseQuestionErrorText(res.text) || res.text.trim() || '提问未能展示给用户'
}

const displayMode = computed(() => props.display ?? 'all')
const runningAction = computed(() => log.deriveRunningAction(props.messages))
// Manually opened blocks stay open while the turn streams. A native <details>
// loses its `open` state whenever Vue re-creates the element, and a step group
// is re-created whenever an activity entry is appended to it, so the view owns
// the state instead: a step group and each inner thinking/tool block remember
// whether the user opened them, keyed by the group id / entry id. Without this,
// expanding a running step collapses it again on the next tool call.
const openSteps = reactive(new Set<string>())
const openItems = reactive(new Set<string>())

function onStepToggle(id: string, event: Event) {
  if ((event.target as HTMLDetailsElement).open) openSteps.add(id)
  else openSteps.delete(id)
}

function onItemToggle(id: string, event: Event) {
  if ((event.target as HTMLDetailsElement).open) openItems.add(id)
  else openItems.delete(id)
}

// Tool entries are gated on the capability, exactly like the live controls: a
// backend that does not report tool events must not show tool activity. A
// message or error entry always renders.
function toolEventsVisibleFor(entry: ChatEntry): boolean {
  if (entry.kind === 'message' || entry.kind === 'error') return true
  return toolEventsVisible()
}

function settled(entry: ChatEntry): boolean {
  return log.settled(entry, props.streamStatus)
}

const visibleEntries = computed(() => model.value.visibleEntries)
const renderBlocks = computed<log.RenderBlock[]>(() => log.groupEntryBlocks(visibleEntries.value))
const displayedBlocks = computed<log.RenderBlock[]>(() =>
  log.blocksForDisplay(renderBlocks.value, displayMode.value),
)

const previewImage = ref<ImageAttachment | null>(null)
const showPreviewModal = ref(false)

function openImagePreview(img: ImageAttachment) {
  previewImage.value = img
  showPreviewModal.value = true
}

function closeImagePreview() {
  showPreviewModal.value = false
  previewImage.value = null
}
// The subagent popup keeps the whole entry so the dialog can show the call and
// its result side by side.
const subagentModal = ref<ChatEntry | null>(null)

function openSubagent(entry: ChatEntry) {
  subagentModal.value = entry
}

function closeSubagent() {
  subagentModal.value = null
}

const copiedEntryId = ref<string | null>(null)
let copyTimer: ReturnType<typeof setTimeout> | null = null

async function editMessage(entry: ChatEntry) {
  emit('edit', entry)
}

function regenerateMessage(entry: ChatEntry) {
  emit('regenerate', entry)
}

async function copyMessage(entry: ChatEntry) {
  if (!entry.text) return
  const ok = await copyToClipboard(entry.text)
  if (!ok) return
  copiedEntryId.value = entry.id
  if (copyTimer) clearTimeout(copyTimer)
  copyTimer = setTimeout(() => {
    if (copiedEntryId.value === entry.id) {
      copiedEntryId.value = null
    }
  }, 1500)
}

</script>

<template>
  <div class="message-view">
    <SessionActivityLog
      v-if="displayMode === 'activity'"
      :messages="props.messages"
      :capabilities="props.capabilities"
      :running="props.running"
    />

    <template v-else>
      <p
        v-if="displayMode !== 'chat' && (props.streamStatus === 'reconnecting' || props.streamStatus === 'error')"
        class="stream-status"
        role="status"
        aria-live="polite"
      >
        <template v-if="props.streamStatus === 'reconnecting'">事件流已断开，如未自行恢复可重新连接。</template>
        <template v-else>事件流已断开，无法接收新消息。</template>
      </p>

      <ol
        class="entries"
        role="log"
        aria-live="polite"
        :aria-label="props.logLabel ?? '会话消息'"
      >
      <li v-for="block in displayedBlocks" :key="block.kind === 'entry' ? block.entry.id : block.id" class="chat-entry" :class="block.kind === 'step' ? 'kind-step' : `kind-${block.entry.kind}`">
        <template v-if="block.kind === 'entry'">
          <template v-if="block.entry.kind === 'message'">
            <div class="bubble" :class="block.entry.role === 'user' ? 'bubble-user' : 'bubble-agent'" data-test="bubble">
              <template v-if="block.entry.role === 'user'">
                <div v-if="block.entry.images && block.entry.images.length > 0" class="message-images-grid" data-test="message-images">
                  <div
                    v-for="img in block.entry.images"
                    :key="img.id"
                    class="message-image-item"
                    :title="img.name"
                    @click="openImagePreview(img)"
                  >
                    <img
                      v-if="imageSource(img)"
                      :src="imageSource(img)"
                      :alt="img.name"
                      loading="lazy"
                      decoding="async"
                    />
                  </div>
                </div>
                <template v-if="parsedUserMessageFor(block.entry)">
                  <div class="user-attachment-blocks" data-test="user-attachment-blocks">
                    <details
                      v-for="pBlock in [parsedUserMessageFor(block.entry)!.role, parsedUserMessageFor(block.entry)!.flow].filter(Boolean)"
                      :key="`${pBlock!.kind}:${pBlock!.name}`"
                      class="prompt-block"
                      data-test="prompt-block"
                    >
                      <summary
                        class="prompt-block-head"
                        data-test="prompt-block-head"
                        title="点击展开或收起提示词"
                      >
                        <span class="prompt-block-icon" aria-hidden="true">
                          <svg
                            v-if="pBlock!.kind === 'role'"
                            class="glyph-svg"
                            viewBox="0 0 16 16"
                            width="13"
                            height="13"
                            fill="none"
                            stroke="currentColor"
                            stroke-width="1.8"
                          >
                            <circle cx="8" cy="5" r="2.5" />
                            <path d="M3 13c0-2.2 2.2-4 5-4s5 1.8 5 4" />
                          </svg>
                          <svg
                            v-else
                            class="glyph-svg"
                            viewBox="0 0 16 16"
                            width="13"
                            height="13"
                            fill="none"
                            stroke="currentColor"
                            stroke-width="1.8"
                          >
                            <rect x="2.5" y="2.5" width="4" height="4" rx="1" />
                            <rect x="9.5" y="9.5" width="4" height="4" rx="1" />
                            <path d="M6.5 4.5h4a2 2 0 0 1 2 2v3" />
                          </svg>
                        </span>
                        <span class="prompt-block-label" data-test="prompt-block-label">
                          {{ promptBlockLabel(pBlock!) }}
                        </span>
                      </summary>
                      <pre class="prompt-block-body" data-test="prompt-block-body">{{ pBlock!.body }}</pre>
                    </details>
                    <template
                      v-for="sBlock in parsedUserMessageFor(block.entry)!.sessions"
                      :key="sBlock.id"
                    >
                      <details
                        v-if="sBlock.body || sBlock.unavailable"
                        class="prompt-block session-ref-block"
                        data-test="session-ref-block"
                      >
                        <summary
                          class="prompt-block-head"
                          data-test="session-ref-head"
                          title="点击展开或收起引用会话"
                        >
                          <span class="prompt-block-icon" aria-hidden="true">
                            <svg
                              class="glyph-svg"
                              viewBox="0 0 16 16"
                              width="13"
                              height="13"
                              fill="none"
                              stroke="currentColor"
                              stroke-width="1.8"
                            >
                              <path d="M2 4h12v7H5l-3 3V4z" />
                            </svg>
                          </span>
                          <span class="prompt-block-label" data-test="session-ref-label">
                            会话 | {{ sBlock.title }}
                          </span>
                        </summary>
                        <pre class="prompt-block-body" data-test="session-ref-body">{{ sBlock.body || '引用会话不可用' }}</pre>
                      </details>
                      <div
                        v-else
                        class="prompt-block session-ref-block"
                        data-test="session-ref-block"
                      >
                        <div class="prompt-block-head" data-test="session-ref-head">
                          <span class="prompt-block-icon" aria-hidden="true">
                            <svg
                              class="glyph-svg"
                              viewBox="0 0 16 16"
                              width="13"
                              height="13"
                              fill="none"
                              stroke="currentColor"
                              stroke-width="1.8"
                            >
                              <path d="M2 4h12v7H5l-3 3V4z" />
                            </svg>
                          </span>
                          <span class="prompt-block-label" data-test="session-ref-label">
                            会话 | {{ sBlock.title }}
                          </span>
                        </div>
                      </div>
                    </template>
                    <div
                      v-for="kBlock in parsedUserMessageFor(block.entry)!.knowledgeDocs"
                      :key="`${kBlock.kb}:${kBlock.path}`"
                      class="prompt-block session-ref-block"
                      data-test="knowledge-ref-block"
                    >
                      <div class="prompt-block-head" data-test="knowledge-ref-head">
                        <span class="prompt-block-icon" aria-hidden="true">
                          <svg
                            class="glyph-svg"
                            viewBox="0 0 16 16"
                            width="13"
                            height="13"
                            fill="none"
                            stroke="currentColor"
                            stroke-width="1.6"
                          >
                            <path d="M3 2.5h4.5a1.5 1.5 0 0 1 1.5 1.5v9.5a1.5 1.5 0 0 0-1.5-1.5H3V2.5z" />
                            <path d="M13 2.5H8.5A1.5 1.5 0 0 0 7 4v9.5a1.5 1.5 0 0 1 1.5-1.5H13V2.5z" />
                          </svg>
                        </span>
                        <span class="prompt-block-label" data-test="knowledge-ref-label">
                          知识库 | {{ kBlock.title }}
                        </span>
                      </div>
                    </div>
                  </div>
                  <FoldableUserText
                    v-if="parsedUserMessageFor(block.entry)!.rest"
                    :text="parsedUserMessageFor(block.entry)!.rest"
                    data-test="prompt-block-rest"
                    @open-file="handleFoldableOpenFile"
                  />
                </template>
                <FoldableUserText
                  v-else-if="block.entry.text"
                  :text="block.entry.text"
                  @open-file="handleFoldableOpenFile"
                />
              </template>
              <div v-else class="message-text markdown-body" @click="handleMarkdownContentClick">
                <template v-for="(segment, index) in splitDiagramBlocks(block.entry.text)" :key="`${block.entry.id}:${index}`">
                  <div
                    v-if="segment.kind === 'markdown'"
                    class="markdown-seg"
                    v-html="renderMarkdown(segment.text)"
                  ></div>
                  <PlantumlBlock
                    v-else-if="segment.kind === 'plantuml'"
                    :source="segment.text"
                    :ready="segment.closed"
                    :finished="settled(block.entry)"
                  />
                  <MermaidBlock
                    v-else-if="segment.kind === 'mermaid'"
                    :source="segment.text"
                    :ready="segment.closed"
                    :finished="settled(block.entry)"
                  />
                </template>
              </div>
              <span v-if="block.entry.streaming" class="streaming-cursor" data-test="streaming" aria-hidden="true">…</span>
              <div
                v-if="block.entry.role !== 'user'"
                class="message-meta"
                data-test="message-meta"
              >
                <span
                  v-if="block.entry.model"
                  class="message-model"
                  data-test="message-model"
                >{{ modelLabel(block.entry.model) }}</span>
                <span
                  v-if="block.entry.timestamp"
                  class="message-time"
                  data-test="message-time"
                >{{ formatMessageTime(block.entry.timestamp) }}</span>
                <button
                  v-if="props.canRegenerateEntryId && block.entry.id === props.canRegenerateEntryId && !block.entry.streaming"
                  type="button"
                  class="message-action-btn"
                  data-test="message-regenerate-btn"
                  title="重新生成这条回复"
                  @click="regenerateMessage(block.entry)"
                >
                  重新生成
                </button>
                <button
                  type="button"
                  class="message-copy-btn"
                  :class="{ 'is-copied': copiedEntryId === block.entry.id }"
                  data-test="message-copy-btn"
                  :title="copiedEntryId === block.entry.id ? '已复制' : '复制本条消息'"
                  :aria-label="copiedEntryId === block.entry.id ? '已复制' : '复制本条消息'"
                  @click="copyMessage(block.entry)"
                >
                  <svg
                    v-if="copiedEntryId === block.entry.id"
                    class="copy-icon"
                    viewBox="0 0 24 24"
                    fill="none"
                    stroke="currentColor"
                    stroke-width="2"
                    stroke-linecap="round"
                    stroke-linejoin="round"
                    aria-hidden="true"
                  >
                    <polyline points="20 6 9 17 4 12"></polyline>
                  </svg>
                  <svg
                    v-else
                    class="copy-icon"
                    viewBox="0 0 24 24"
                    fill="none"
                    stroke="currentColor"
                    stroke-width="2"
                    stroke-linecap="round"
                    stroke-linejoin="round"
                    aria-hidden="true"
                  >
                    <rect x="9" y="9" width="13" height="13" rx="2" ry="2"></rect>
                    <path d="M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1"></path>
                  </svg>
                </button>
              </div>
            </div>
            <div
              v-if="block.entry.role === 'user' && (block.entry.timestamp || block.entry.text)"
              class="user-message-meta"
              data-test="user-message-meta"
            >
              <span
                v-if="block.entry.timestamp"
                class="user-message-time"
                data-test="user-message-time"
              >{{ formatMessageTime(block.entry.timestamp) }}</span>
              <button
                v-if="props.canEditUserMessages && !block.entry.streaming"
                type="button"
                class="message-action-btn user-edit-btn"
                data-test="message-edit-btn"
                title="编辑这条消息并重新发送"
                @click="editMessage(block.entry)"
              >
                编辑
              </button>
              <button
                v-if="block.entry.text"
                type="button"
                class="message-copy-btn user-copy-btn"
                :class="{ 'is-copied': copiedEntryId === block.entry.id }"
                data-test="message-copy-btn"
                :title="copiedEntryId === block.entry.id ? '已复制' : '复制本条消息'"
                :aria-label="copiedEntryId === block.entry.id ? '已复制' : '复制本条消息'"
                @click="copyMessage(block.entry)"
              >
                <svg
                  v-if="copiedEntryId === block.entry.id"
                  class="copy-icon"
                  viewBox="0 0 24 24"
                  fill="none"
                  stroke="currentColor"
                  stroke-width="2"
                  stroke-linecap="round"
                  stroke-linejoin="round"
                  aria-hidden="true"
                >
                  <polyline points="20 6 9 17 4 12"></polyline>
                </svg>
                <svg
                  v-else
                  class="copy-icon"
                  viewBox="0 0 24 24"
                  fill="none"
                  stroke="currentColor"
                  stroke-width="2"
                  stroke-linecap="round"
                  stroke-linejoin="round"
                  aria-hidden="true"
                >
                  <rect x="9" y="9" width="13" height="13" rx="2" ry="2"></rect>
                  <path d="M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1"></path>
                </svg>
              </button>
            </div>
          </template>

          <template v-else-if="block.entry.kind === 'error'">
            <p class="agent-error" data-test="agent-error">{{ block.entry.text }}</p>
          </template>

          <template v-else-if="block.entry.kind === 'notice'">
            <div class="system-notice-row" data-test="system-notice">
              <span class="notice-line"></span>
              <span class="notice-pill">
                <span class="notice-icon" aria-hidden="true">
                  <svg class="glyph-svg" viewBox="0 0 16 16" width="12" height="12" fill="none" stroke="currentColor" stroke-width="1.8">
                    <polyline points="10 3 14 3 14 7" />
                    <line x1="14" y1="3" x2="8" y2="9" />
                    <path d="M2 13l4-4" />
                  </svg>
                </span>
                <span class="notice-text">{{ block.entry.text }}</span>
              </span>
              <span class="notice-line"></span>
            </div>
          </template>

          <!-- 交互问答工具卡片：在主对话界面直接展示提问内容、选项及用户回答（在所有问题输出完成后，在后面输出答案） -->
          <template v-else-if="block.entry.kind === 'tool_call' && isQuestionCall(block.entry)">
            <div class="question-dialog-card" data-test="question-dialog-card">
              <div class="question-dialog-head">
                <span class="question-icon" aria-hidden="true">
                  <svg class="glyph-svg" viewBox="0 0 16 16" width="13" height="13" fill="none" stroke="currentColor" stroke-width="1.8">
                    <circle cx="8" cy="8" r="6.5" />
                    <path d="M6 6a2 2 0 1 1 3 1.73c-.5.3-.8.7-.8 1.27v.5" />
                    <circle cx="8" cy="11.5" r="0.5" fill="currentColor" />
                  </svg>
                </span>
                <span class="question-dialog-title">
                  {{ questionItems(block.entry)[0]?.header || 'Agent 提问' }}
                </span>
                <span v-if="questionItems(block.entry).length > 1" class="question-count-badge">
                  共 {{ questionItems(block.entry).length }} 题
                </span>
              </div>
              <div class="question-dialog-body">
                <!-- 1. 题目及选项列表 -->
                <div
                  v-for="(item, idx) in questionItems(block.entry)"
                  :key="idx"
                  class="question-item-block"
                  data-test="question-item"
                >
                  <div class="question-item-title-row">
                    <span v-if="questionItems(block.entry).length > 1" class="question-index">{{ idx + 1 }}.</span>
                    <span v-if="item.header && item.header !== questionItems(block.entry)[0]?.header" class="question-item-header">[{{ item.header }}]</span>
                    <span class="question-main-text" data-test="question-text">{{ item.question || item.header || '请选择或回答' }}</span>
                    <span v-if="item.multiple" class="question-opt-multiple">可多选</span>
                  </div>

                  <ul v-if="item.options.length > 0" class="question-options-list">
                    <li v-for="(opt, optIdx) in item.options" :key="optIdx" class="question-opt-item">
                      <span class="opt-bullet">•</span>
                      <span class="opt-label">{{ opt.label }}</span>
                      <span v-if="opt.description" class="opt-desc">（{{ opt.description }}）</span>
                    </li>
                  </ul>
                </div>

                <!-- 2. 所有问题输出完成后，在后面输出答案区域（或错误/跳过提示） -->
                <div
                  v-if="resultForCall(block.entry) && isQuestionResultError(block.entry)"
                  class="question-answer-section is-error"
                  data-test="question-error-section"
                >
                  <div class="question-answer-header">
                    <span class="answer-badge is-error">
                      <svg class="glyph-svg inline-block mr-1" viewBox="0 0 16 16" width="11" height="11" fill="none" stroke="currentColor" stroke-width="2">
                        <line x1="4" y1="4" x2="12" y2="12" />
                        <line x1="12" y1="4" x2="4" y2="12" />
                      </svg>未回答：
                    </span>
                  </div>
                  <div class="question-answer-line fallback-answer" data-test="question-answer">
                    <span class="answer-text">{{ questionResultErrorText(block.entry) }}</span>
                  </div>
                </div>

                <div
                  v-else-if="resultForCall(block.entry)"
                  class="question-answer-section"
                  data-test="question-answer-section"
                >
                  <div class="question-answer-header">
                    <span class="answer-badge">
                      <svg class="glyph-svg inline-block mr-1" viewBox="0 0 16 16" width="11" height="11" fill="none" stroke="currentColor" stroke-width="2">
                        <polyline points="3 8 6 11 13 4" />
                      </svg>回答：
                    </span>
                  </div>

                  <!-- 结构化解析出来的答案：每行填写一个答案，多题时用 1 2 3 代表题目 -->
                  <div v-if="questionAnswersList(block.entry).length > 0" class="question-answer-list">
                    <div
                      v-for="ans in questionAnswersList(block.entry)"
                      :key="ans.index"
                      class="question-answer-line"
                      data-test="question-answer"
                    >
                      <span v-if="questionItems(block.entry).length > 1" class="answer-num">{{ ans.index + 1 }}.</span>
                      <span class="answer-text">{{ ans.text }}</span>
                    </div>
                  </div>

                  <!-- 兜底：若未能匹配结构化答案，则展示原始回答文本 -->
                  <div
                    v-else
                    class="question-answer-line fallback-answer"
                    data-test="question-answer"
                  >
                    <span class="answer-text">{{ rawQuestionAnswerText(block.entry) }}</span>
                  </div>
                </div>

                <!-- 未回答时显示统一等待行 -->
                <div
                  v-else
                  class="question-waiting-row"
                  data-test="question-waiting"
                >
                  <span class="waiting-icon">
                    <svg class="glyph-svg" viewBox="0 0 16 16" width="12" height="12" fill="none" stroke="currentColor" stroke-width="1.8">
                      <circle cx="8" cy="8" r="6.5" />
                      <polyline points="8 4 8 8 11 10" />
                    </svg>
                  </span>
                  <span class="waiting-text">等待回答…</span>
                </div>
              </div>
            </div>
          </template>

          <template v-else>
            <!-- Activity entries always render inside step groups; this fallback
                 only covers backends without tool events. -->
          </template>
        </template>

        <template v-else>
          <details
            v-if="displayMode !== 'chat' && isSingleThinkingBlock(block.entries)"
            class="thinking single-thinking"
            data-test="thinking"
            :open="openItems.has(block.entries[0].id)"
            @toggle="onItemToggle(block.entries[0].id, $event)"
          >
            <summary>
              <span class="thinking-title">{{ formatThinkingLabel(block.entries[0].durationMs) }}</span>
              <span v-if="block.entries[0].text" class="step-caret" aria-hidden="true">▾</span>
            </summary>
            <p class="thinking-text">{{ block.entries[0].text }}</p>
          </details>
          <details
            v-else
            class="step-group"
            data-test="step-group"
            :open="openSteps.has(block.id)"
            @toggle="onStepToggle(block.id, $event)"
          >
            <summary class="step-summary">
              <span v-if="displayMode === 'chat'" class="step-title">思考过程</span>
              <span v-else-if="stepCategoryCounts(block.entries).length > 0" class="step-title">
                使用了
                <template v-for="(item, idx) in stepCategoryCounts(block.entries)" :key="item.label">
                  <template v-if="idx > 0">、</template>{{ item.count }} 个 <strong class="step-category">{{ item.label }}</strong>
                </template>
                <span v-if="stepPendingSuffix(block.entries)" class="step-pending">{{ stepPendingSuffix(block.entries) }}</span>
              </span>
              <span v-else class="step-title">{{ stepSummary(block.entries) }}</span>
              <span class="step-caret" aria-hidden="true">▾</span>
            </summary>
            <div class="step-body">
              <template v-if="displayMode === 'chat'">
                <div
                  v-for="entry in block.entries.filter((item) => item.kind === 'thinking')"
                  :key="entry.id"
                  class="chat-thinking"
                  data-test="thinking"
                >
                  <p class="thinking-text">{{ entry.text }}</p>
                </div>
              </template>
              <template v-else v-for="entry in block.entries" :key="entry.id">
                <details
                  v-if="entry.kind === 'thinking'"
                  class="thinking"
                  data-test="thinking"
                  :open="openItems.has(entry.id)"
                  @toggle="onItemToggle(entry.id, $event)"
                >
                  <summary>
                    <span class="thinking-title">{{ formatThinkingLabel(entry.durationMs) }}</span>
                    <span v-if="entry.text" class="step-caret" aria-hidden="true">▾</span>
                  </summary>
                  <p class="thinking-text">{{ entry.text }}</p>
                </details>

                <details
                  v-else-if="entry.kind === 'tool_call' && toolEventsVisible()"
                  class="tool"
                  data-test="tool-call"
                  :open="openItems.has(entry.id)"
                  @toggle="onItemToggle(entry.id, $event)"
                >
                  <summary>
                    <span class="tool-name">{{ formatToolStepPrefix(entry) }}</span>
                    <span v-if="formatToolStepTarget(entry)" class="tool-arg">{{ formatToolStepTarget(entry) }}</span>
                    <span v-if="isSubagentCall(entry)" class="subagent-badge">子任务</span>
                  </summary>
                  <div class="tool-body">
                    <EditToolBlock
                      v-if="isEditCall(entry) && editDiffFor(entry)"
                      :file-path="editPathFor(entry)"
                      :additions="editDiffFor(entry)?.additions"
                      :deletions="editDiffFor(entry)?.deletions"
                      :patch="editDiffFor(entry)?.patch"
                      :output="resultForCall(entry)?.text"
                      :is-error="resultForCall(entry)?.isError"
                    />
                    <template v-else>
                      <pre v-if="toolArgument(entry)" class="tool-args">{{ toolArgument(entry) }}</pre>
                      <ToolOutput
                        v-if="resultForCall(entry)"
                        :text="resultForCall(entry)?.text ?? ''"
                        :is-error="resultForCall(entry)?.isError"
                      />
                      <p v-else class="tool-running" role="status">{{ pendingToolLabel() }}</p>
                    </template>
                    <button
                      v-if="isSubagentCall(entry)"
                      type="button"
                      class="subagent-open"
                      data-test="subagent-open"
                      @click="openSubagent(entry)"
                    >
                      查看子 Agent
                    </button>
                    <div class="tool-drawer-row">
                      <button
                        type="button"
                        class="tool-drawer-btn"
                        data-test="open-tool-drawer"
                        @click.stop="emit('open-activity')"
                      >
                        查看完整步骤详情
                      </button>
                    </div>
                  </div>
                </details>

                <details
                  v-else-if="entry.kind === 'tool_result' && toolEventsVisible()"
                  class="tool"
                  data-test="tool-result"
                  :open="openItems.has(entry.id)"
                  @toggle="onItemToggle(entry.id, $event)"
                >
                  <summary>
                    <span class="tool-name">工具结果</span>
                  </summary>
                  <div class="tool-body">
                    <ToolOutput :text="entry.text" :is-error="entry.isError" />
                  </div>
                </details>
              </template>
            </div>
          </details>
        </template>
      </li>

      <!-- Running indicator row when session turn is running -->
      <li v-if="props.running" class="chat-entry kind-running" data-test="running-entry">
        <div class="running-indicator-line" :class="`kind-${runningAction.kind}`">
          <RunningIndicator :label="props.turnProgress?.phaseLabel || runningAction.label" />
          <span
            class="running-text"
            data-test="running-label"
            :title="props.turnProgress?.phaseLabel || runningAction.label"
          >
            {{ props.turnProgress?.phaseLabel || runningAction.label }}
          </span>
          <code
            v-if="!props.turnProgress && runningAction.code"
            class="running-code"
            data-test="running-code"
            :title="runningAction.fullCode || runningAction.code"
          >{{ runningAction.code }}</code>
          <span
            v-if="props.turnProgress && props.turnProgress.totalSteps > 0"
            class="running-meta"
            data-test="running-step-count"
          >
            {{ props.turnProgress.completedSteps }}/{{ props.turnProgress.totalSteps }} 步
          </span>
        </div>
      </li>
    </ol>

    <p v-if="props.messages.length === 0" class="empty">尚无消息。</p>
    </template>

    <div
      v-if="subagentModal"
      class="subagent-backdrop"
      role="dialog"
      aria-modal="true"
      aria-label="子 Agent 详情"
      data-test="subagent-dialog"
      @click.self="closeSubagent"
    >
      <div class="subagent-panel">
        <div class="subagent-head">
          <p class="subagent-title">子 Agent · {{ toolName(subagentModal) }}</p>
          <button type="button" class="subagent-close" data-test="subagent-close" @click="closeSubagent">关闭</button>
        </div>
        <p v-if="subagentSessionId(subagentModal)" class="subagent-session">会话 {{ subagentSessionId(subagentModal) }}</p>
        <p v-if="toolArgument(subagentModal)" class="subagent-arg">{{ toolArgument(subagentModal) }}</p>
        <pre v-if="prettyInput(subagentModal)" class="subagent-input">{{ prettyInput(subagentModal) }}</pre>
        <pre
          v-if="resultForCall(subagentModal)"
          class="subagent-output"
          :class="{ 'is-error': resultForCall(subagentModal)?.isError }"
        >{{ resultForCall(subagentModal)?.text }}</pre>
        <p v-else class="tool-running">{{ pendingToolLabel() }}</p>
      </div>
    </div>

    <ImagePreviewModal
      :image="previewImage"
      :visible="showPreviewModal"
      @close="closeImagePreview"
    />
  </div>
</template>

<style scoped>
.entries {
  list-style: none;
  margin: 0;
  padding: 0;
  display: flex;
  flex-direction: column;
  gap: 0.4rem;
}

.message {
  display: flex;
  gap: 0.5rem;
}

.message-role {
  flex-shrink: 0;
  font-weight: 600;
  text-transform: uppercase;
  font-size: 0.75rem;
  color: var(--color-text-muted);
}

.message-text {
  word-break: break-word;
}

/* A user turn keeps its own line breaks; agent replies are rendered markdown,
   whose block elements carry their own spacing. */
.bubble-user .message-text {
  white-space: pre-wrap;
}

.user-attachment-blocks {
  display: flex;
  flex-direction: column;
  gap: 0.25rem;
  margin-bottom: 0.4rem;
}

/* A Role/Flow prompt block rides in front of the user's own text. Its body is
   folded by default so a long prompt never dominates the conversation. */
.prompt-block {
  margin: 0;
}

.prompt-block-head {
  display: flex;
  align-items: center;
  gap: 0.35rem;
  list-style: none;
  cursor: pointer;
  font-size: 0.78rem;
  font-weight: 600;
  line-height: 1.35;
}

.prompt-block-head::-webkit-details-marker {
  display: none;
}

.prompt-block-icon {
  display: inline-flex;
  align-items: center;
  flex-shrink: 0;
}

.prompt-block-label {
  min-width: 0;
  overflow-wrap: anywhere;
}

.prompt-block-head:hover .prompt-block-label {
  text-decoration: underline;
}

.prompt-block-body {
  margin: 0.4rem 0 0.1rem;
  padding: 0.5rem 0.65rem;
  max-height: 16rem;
  overflow: auto;
  border: 1px solid rgba(127, 127, 127, 0.25);
  border-radius: 6px;
  background: rgba(127, 127, 127, 0.14);
  font-family: var(--font-mono);
  font-size: 0.78rem;
  line-height: 1.5;
  white-space: pre-wrap;
  word-break: break-word;
}

.message-images-grid {
  display: flex;
  flex-wrap: wrap;
  gap: 0.35rem;
  margin-bottom: 0.35rem;
}

.message-image-item {
  width: 56px;
  height: 56px;
  border-radius: 6px;
  overflow: hidden;
  cursor: pointer;
  border: 1px solid rgba(255, 255, 255, 0.2);
  background: rgba(0, 0, 0, 0.2);
  display: flex;
  align-items: center;
  justify-content: center;
  transition: transform 0.15s ease, border-color 0.15s ease;
}

.message-image-item:hover {
  transform: scale(1.04);
  border-color: rgba(255, 255, 255, 0.6);
}

.message-image-item img {
  width: 100%;
  height: 100%;
  object-fit: cover;
}

.markdown-seg {
  display: flow-root;
  width: 100%;
}

/* Generic typography (headings, lists, quotes, links) comes from
   shared/markdown-body.css; only the bubble's dark code colors stay here. */
.markdown-body :deep(code) {
  background: var(--color-border);
  border-radius: 4px;
  padding: 0.05rem 0.3rem;
  font-family: var(--font-family);
  font-size: 0.85em;
}

.markdown-body :deep(pre) {
  margin: 0 0 0.5rem;
  padding: 0.6rem 0.75rem;
  border-radius: 8px;
  background: var(--color-surface-muted);
  border: 1px solid var(--color-border);
  color: var(--color-text);
  overflow-x: auto;
}

.markdown-body :deep(.code-block-wrapper) {
  margin: 0 0 0.5rem;
}

.markdown-body :deep(.code-block-wrapper pre) {
  margin: 0;
  padding: 0.75rem 1rem;
}

.markdown-body :deep(.code-copy-btn) {
  top: 0.45rem;
  right: 0.45rem;
  width: 26px;
  height: 26px;
  padding: 0;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  color: var(--color-text-muted);
  background: var(--color-surface);
  border: 1px solid var(--color-border);
}

.markdown-body :deep(.code-copy-btn:hover) {
  background: var(--color-surface-muted);
  border-color: var(--color-border-strong, var(--color-primary));
  color: var(--color-text);
}

.markdown-body :deep(.code-copy-btn.is-copied) {
  background: var(--color-success, #16a34a);
  border-color: var(--color-success, #16a34a);
  color: #ffffff;
}

.markdown-body :deep(pre code) {
  background: transparent;
  padding: 0;
  color: inherit;
  font-size: 0.9rem;
}

/* The per-message model tag: small, muted, and set apart from the reply text
   it belongs to. */
.message-meta {
  display: flex;
  align-items: center;
  gap: 0.5rem;
  margin-top: 0.25rem;
}

.message-model {
  display: inline-block;
  font-size: 0.75rem;
  color: var(--color-text-muted);
}

.message-time {
  display: inline-block;
  font-size: var(--text-size-meta);
  color: var(--color-text-muted);
}

.message-copy-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  padding: 0.15rem;
  border: 1px solid transparent;
  border-radius: 4px;
  background: transparent;
  color: var(--color-text-muted);
  cursor: pointer;
  line-height: 1;
  transition: color 0.15s ease, background-color 0.15s ease, border-color 0.15s ease;
}

.message-copy-btn:hover {
  color: var(--color-text);
  background: var(--color-surface-muted);
  border-color: var(--color-border);
}

.message-copy-btn.is-copied {
  color: var(--color-success);
}

.message-action-btn {
  border: 1px solid transparent;
  border-radius: 4px;
  background: transparent;
  color: var(--color-text-muted);
  font-size: var(--text-size-meta);
  padding: 0.1rem 0.3rem;
  cursor: pointer;
  line-height: 1.2;
}

.message-action-btn:hover {
  color: var(--color-text);
  background: var(--color-surface-muted);
  border-color: var(--color-border);
}

.message-copy-btn .copy-icon {
  width: 0.85rem;
  height: 0.85rem;
  flex-shrink: 0;
}

.user-message-meta {
  align-self: flex-end;
  display: flex;
  align-items: center;
  gap: 0.35rem;
  margin-top: 0.2rem;
  margin-right: 0.25rem;
  line-height: 1;
}

.user-message-time {
  font-size: var(--text-size-meta);
  color: var(--color-text-muted);
}

.markdown-body :deep(table) {
  border-collapse: collapse;
  margin: 0 0 0.5rem;
}

.markdown-body :deep(th),
.markdown-body :deep(td) {
  border: 1px solid var(--color-border-strong);
  padding: 0.2rem 0.5rem;
}

/* A conversation reads as two columns: the user's turns sit on the right, the
   agent's on the left, so a long exchange stays scannable. */
.entries > .kind-message {
  display: flex;
  flex-direction: column;
}

.kind-message {
  display: flex;
  flex-direction: column;
}

.bubble {
  max-width: min(46rem, 82%);
  padding: 0.5rem 0.75rem;
  border-radius: 10px;
  line-height: 1.5;
}

.bubble-user {
  margin-left: auto;
  background: var(--color-info-soft);
  color: var(--color-info);
}

/* Agent replies are full-width plain text: no bubble and no background, unlike
   the user's own turns. */
.bubble-agent {
  width: 100%;
  max-width: 100%;
  margin-right: 0;
  padding: 0 0 0 0.5rem;
  background: transparent;
  border-radius: 0;
  color: var(--color-text);
}

.step-group {
  width: 100%;
  box-sizing: border-box;
  border: none;
  border-radius: 0;
  background: transparent;
  padding: 0.25rem 0;
}

.step-summary {
  cursor: pointer;
  display: inline-flex;
  align-items: center;
  gap: 0.35rem;
  font-size: var(--text-size-13);
  color: var(--color-text-muted);
  list-style: none;
  user-select: none;
}

.step-summary::-webkit-details-marker {
  display: none;
}

.step-summary:hover .step-title {
  color: var(--color-text);
}

.step-caret {
  display: inline-flex;
  align-items: center;
  font-size: var(--text-size-12);
  color: var(--color-text-muted);
  transition: transform 0.15s ease;
  transform: rotate(-90deg);
}

details[open] > summary > .step-caret {
  transform: rotate(0deg);
}

.step-title {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  color: var(--color-text-muted);
  font-weight: 400;
}

.step-category {
  color: var(--color-text);
  font-weight: 600;
}

.step-pending {
  color: var(--color-text-muted);
  font-size: var(--text-size-12);
}

.step-body {
  display: flex;
  flex-direction: column;
  gap: 0.45rem;
  margin: 0.35rem 0 0.2rem 0.25rem;
  padding: 0.15rem 0 0.15rem 0.9rem;
  border-left: 1px solid var(--color-border);
}

.thinking,
.tool {
  width: 100%;
}

.single-thinking {
  padding: 0.25rem 0;
}

.thinking summary,
.tool summary {
  cursor: pointer;
  display: flex;
  align-items: baseline;
  gap: 0.45rem;
  font-size: var(--text-size-13);
  color: var(--color-text-muted);
  list-style: none;
}

.thinking summary::-webkit-details-marker,
.tool summary::-webkit-details-marker {
  display: none;
}

.thinking-title {
  color: var(--color-text-muted);
  font-weight: 400;
}

.thinking-text {
  margin: 0.35rem 0 0.15rem 0.2rem;
  padding: 0 0 0 0.85rem;
  border-left: 1px solid var(--color-border);
  background: transparent;
  white-space: pre-wrap;
  word-break: break-word;
  overflow-wrap: anywhere;
  font-size: var(--text-size-12);
  line-height: 1.55;
  color: var(--color-text-muted);
}

.tool-body {
  margin-top: 0.4rem;
  padding: 0.5rem 0.6rem;
  border-radius: 8px;
  background: var(--color-surface-muted);
}

.tool-drawer-row {
  margin-top: 0.4rem;
  display: flex;
  justify-content: flex-end;
}

.tool-drawer-btn {
  padding: 0.15rem 0.5rem;
  border: 1px solid var(--color-border);
  border-radius: var(--radius);
  background: var(--color-surface);
  color: var(--color-text-muted);
  font-size: var(--text-size-11);
  cursor: pointer;
}

.tool-drawer-btn:hover {
  color: var(--color-text);
  border-color: var(--color-border-strong);
}

.chat-thinking {
  color: var(--color-text-muted);
  font-size: var(--text-size-13);
  line-height: 1.5;
  margin-bottom: 0.35rem;
}

.chat-thinking .thinking-text {
  margin: 0;
  padding: 0;
  border-left: none;
  white-space: pre-wrap;
}

.tool-name {
  flex-shrink: 0;
  color: var(--color-text);
  font-weight: 600;
}

.tool-arg {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  color: var(--color-text-muted);
  font-family: var(--font-mono);
  font-size: var(--text-size-12);
}

.subagent-badge {
  flex-shrink: 0;
  font-size: var(--text-size-meta);
  color: var(--color-primary-hover);
  background: var(--color-info-soft);
  border-radius: 999px;
  padding: 0.05rem 0.45rem;
}

/* Tool args and running note are literal text: they wrap anywhere so a long
   unbroken token (a path, a hash) cannot widen the card and grow a horizontal
   scrollbar in the narrow activity pane. */
.tool-args,
.tool-running {
  margin: 0;
  white-space: pre-wrap;
  word-break: break-word;
  overflow-wrap: anywhere;
  font-family: var(--font-family);
  font-size: 0.8rem;
  color: var(--color-text);
}

.tool-args + .tool-output-wrap {
  margin-top: 0.4rem;
}

.tool-running {
  color: var(--color-text-muted);
}

.subagent-open {
  margin-top: 0.4rem;
  padding: 0.25rem 0.6rem;
  border: 1px solid var(--color-border-strong);
  border-radius: 6px;
  background: var(--color-surface);
  cursor: pointer;
  font: inherit;
  font-size: 0.8rem;
}

.subagent-backdrop {
  position: fixed;
  inset: 0;
  background: rgba(15, 23, 42, 0.35);
  display: flex;
  align-items: center;
  justify-content: center;
  z-index: 30;
  padding: 1rem;
}

.subagent-panel {
  width: min(40rem, 92vw);
  max-height: 84vh;
  overflow: auto;
  background: var(--color-surface);
  border-radius: 12px;
  padding: 1rem 1.1rem;
  box-shadow: 0 10px 30px rgba(15, 23, 42, 0.25);
  display: flex;
  flex-direction: column;
  gap: 0.5rem;
}

.subagent-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 0.5rem;
}

.subagent-title {
  margin: 0;
  font-weight: 700;
}

.subagent-close {
  padding: 0.25rem 0.6rem;
  border: 1px solid var(--color-border-strong);
  border-radius: 6px;
  background: var(--color-surface);
  cursor: pointer;
  font: inherit;
}

.subagent-session,
.subagent-arg {
  margin: 0;
  color: var(--color-text-muted);
  font-size: 0.85rem;
  word-break: break-word;
}

.subagent-input,
.subagent-output {
  margin: 0;
  padding: 0.6rem 0.7rem;
  border-radius: 8px;
  background: var(--color-surface-muted);
  white-space: pre-wrap;
  word-break: break-word;
  font-family: var(--font-family);
  font-size: 0.8rem;
  max-height: 40vh;
  overflow: auto;
}

.subagent-output.is-error {
  color: var(--color-danger);
}

.stream-status {
  color: var(--color-warning);
  margin: 0 0 0.5rem;
}

.empty {
  color: var(--color-text-muted);
}

/* System notice row (model switch, etc.) */
.system-notice-row {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 0.75rem;
  width: 100%;
  margin: 0.75rem 0;
  user-select: none;
}

.notice-line {
  flex: 1;
  height: 1px;
  background: var(--color-border);
  opacity: 0.6;
}

.notice-pill {
  display: inline-flex;
  align-items: center;
  gap: 0.35rem;
  padding: 0.2rem 0.65rem;
  background: var(--color-surface-muted, #f1f5f9);
  border: 1px solid var(--color-border);
  border-radius: 999px;
  font-size: 0.75rem;
  color: var(--color-text-muted);
}

.notice-icon {
  font-size: 0.8rem;
}

.notice-text {
  font-weight: 500;
}

/* Running indicator at the end of the log */
.kind-running {
  display: flex;
  align-items: center;
  width: 100%;
  min-width: 0;
  max-width: 100%;
  margin: 0.45rem 0;
  overflow: hidden;
}

.running-indicator-line {
  display: flex;
  align-items: center;
  gap: 0.45rem;
  width: 100%;
  min-width: 0;
  max-width: 100%;
  padding: 0.15rem 0;
  background: transparent;
  border: none;
  border-radius: 0;
  box-shadow: none;
  font-size: var(--text-size-12);
  color: var(--color-text-muted);
  user-select: none;
}

.running-text {
  min-width: 0;
  flex: 0 1 auto;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: var(--text-size-12);
  color: var(--color-text-muted);
  font-weight: 400;
}

.running-meta {
  flex-shrink: 0;
  white-space: nowrap;
  font-family: var(--font-mono);
  font-size: var(--text-size-11);
  color: var(--color-text-muted);
  font-variant-numeric: tabular-nums;
}

.running-code {
  min-width: 0;
  flex: 0 1 auto;
  font-family: var(--font-mono);
  font-size: var(--text-size-12);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  color: var(--color-text-muted);
  line-height: 1.4;
}

/* 主对话界面交互问答卡片样式 */
.question-dialog-card {
  margin: 0.75rem 0;
  padding: 0.85rem 1rem;
  background: var(--color-surface, #ffffff);
  border: 1px solid var(--color-border-strong, #cbd5e1);
  border-left: 4px solid var(--color-primary, #3b82f6);
  border-radius: 8px;
  box-shadow: 0 1px 3px rgba(0, 0, 0, 0.05);
}

.question-dialog-head {
  display: flex;
  align-items: center;
  gap: 0.45rem;
  margin-bottom: 0.65rem;
  padding-bottom: 0.35rem;
  border-bottom: 1px solid var(--color-border);
}

.question-dialog-title {
  font-size: 0.88rem;
  font-weight: 600;
  color: var(--color-text);
}

.question-count-badge {
  font-size: var(--text-size-meta);
  font-weight: 500;
  color: var(--color-text-muted);
  background: var(--color-surface-muted, #f1f5f9);
  padding: 0.05rem 0.4rem;
  border-radius: 999px;
  border: 1px solid var(--color-border);
}

.question-dialog-body {
  display: flex;
  flex-direction: column;
  gap: 0.75rem;
}

.question-item-block {
  display: flex;
  flex-direction: column;
  gap: 0.3rem;
  padding-bottom: 0.6rem;
  border-bottom: 1px dashed var(--color-border);
}

.question-item-block:last-child {
  border-bottom: none;
  padding-bottom: 0;
}

.question-item-title-row {
  display: flex;
  align-items: baseline;
  flex-wrap: wrap;
  gap: 0.35rem;
  line-height: 1.5;
}

.question-index {
  font-weight: 700;
  color: var(--color-primary, #3b82f6);
  font-size: 0.9rem;
}

.question-item-header {
  font-size: 0.8rem;
  font-weight: 600;
  color: var(--color-text-muted);
}

.question-main-text {
  font-size: 0.9rem;
  color: var(--color-text);
  font-weight: 500;
}

.question-options-list {
  margin: 0.25rem 0 0.4rem 0.6rem;
  padding-left: 0.5rem;
  list-style: none;
  display: flex;
  flex-direction: column;
  gap: 0.3rem;
}

.question-opt-item {
  display: flex;
  align-items: baseline;
  gap: 0.4rem;
  font-size: 0.84rem;
  color: var(--color-text);
}

.opt-bullet {
  color: var(--color-primary, #3b82f6);
  font-weight: bold;
}

.opt-label {
  font-weight: 500;
}

.opt-desc {
  color: var(--color-text-muted);
  font-size: 0.78rem;
}

.question-opt-multiple {
  display: inline-block;
  font-size: var(--text-size-meta);
  color: var(--color-text-muted);
  background: var(--color-surface-muted, #f1f5f9);
  padding: 0.05rem 0.35rem;
  border-radius: 4px;
}

/* 所有问题输出完成后，统一在下方输出答案区域 */
.question-answer-section {
  display: flex;
  flex-direction: column;
  gap: 0.35rem;
  margin-top: 0.5rem;
  padding: 0.5rem 0.75rem;
  background: rgba(16, 185, 129, 0.08);
  border: 1px solid rgba(16, 185, 129, 0.25);
  border-radius: 6px;
  font-size: 0.85rem;
}

.question-answer-section.is-error {
  background: rgba(239, 68, 68, 0.08);
  border-color: rgba(239, 68, 68, 0.25);
}

.question-answer-header {
  display: flex;
  align-items: center;
}

.answer-badge {
  flex-shrink: 0;
  white-space: nowrap;
  font-weight: 600;
  color: var(--color-success, #10b981);
}

.answer-badge.is-error {
  color: var(--color-danger, #ef4444);
}

.question-answer-list {
  display: flex;
  flex-direction: column;
  gap: 0.25rem;
  padding-left: 0.25rem;
}

.question-answer-line {
  display: flex;
  align-items: baseline;
  gap: 0.35rem;
  line-height: 1.45;
}

.question-answer-line.fallback-answer {
  padding-left: 0.25rem;
}

.answer-num {
  flex-shrink: 0;
  font-weight: 600;
  color: var(--color-success, #10b981);
}

.answer-text {
  color: var(--color-text);
  word-break: break-word;
  line-height: 1.45;
}

.question-waiting-row {
  display: flex;
  align-items: center;
  gap: 0.35rem;
  margin-top: 0.5rem;
  font-size: 0.82rem;
  color: var(--color-warning, #f59e0b);
}

.waiting-icon {
  font-size: 0.85rem;
}

.waiting-text {
  font-weight: 500;
}
</style>
