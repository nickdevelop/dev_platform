<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref } from 'vue'
import { storeToRefs } from 'pinia'
import { MagicStick, Promotion } from '@element-plus/icons-vue'
import { streamEphemeralChat, type EphemeralChatMessage } from '../../../api/chats'
import { describeApiError } from '../../../api/client'
import { useSettingsStore } from '../../../stores/settings'

const props = defineProps<{
  draftText: string
}>()

const emit = defineEmits<{
  confirm: [text: string]
}>()

const settings = useSettingsStore()
const { promptPolish } = storeToRefs(settings)

const groupId = computed(() => promptPolish.value.groupId || 0)
const enabled = computed(() => groupId.value > 0)
const canOpen = computed(() => enabled.value && props.draftText.trim().length > 0)

const open = ref(false)
const streaming = ref(false)
const errorText = ref('')
const followUpText = ref('')
const messages = ref<EphemeralChatMessage[]>([])
const scrollEl = ref<HTMLElement | null>(null)

let abortController: AbortController | null = null

const lastAssistantText = computed(() => {
  for (let i = messages.value.length - 1; i >= 0; i--) {
    if (messages.value[i].role === 'assistant') {
      return messages.value[i].text
    }
  }
  return ''
})

const canConfirm = computed(() => !streaming.value && lastAssistantText.value.trim().length > 0)

function scrollToBottom() {
  void nextTick(() => {
    if (scrollEl.value) {
      scrollEl.value.scrollTop = scrollEl.value.scrollHeight
    }
  })
}

function stopStream() {
  if (abortController) {
    abortController.abort()
    abortController = null
  }
  streaming.value = false
}

async function runStream(requestMessages: EphemeralChatMessage[]) {
  stopStream()
  errorText.value = ''
  streaming.value = true
  abortController = new AbortController()

  messages.value.push({ role: 'assistant', text: '' })
  const assistantIndex = messages.value.length - 1
  scrollToBottom()

  try {
    await streamEphemeralChat(groupId.value, requestMessages, {
      signal: abortController.signal,
      onDelta: (delta) => {
        messages.value[assistantIndex].text += delta
        scrollToBottom()
      },
    })
  } catch (err) {
    if ((err as { name?: string })?.name === 'AbortError') {
      return
    }
    const msg = err instanceof Error ? err.message : ''
    errorText.value = msg ? describeApiError(err, msg) : '润色请求失败，请检查润色助手配置'
    if (messages.value[assistantIndex]?.text === '') {
      messages.value.pop()
    }
  } finally {
    streaming.value = false
    abortController = null
  }
}

function onOpen() {
  if (!canOpen.value) return
  if (open.value) {
    onCancel()
    return
  }
  const initialText = props.draftText.trim()
  messages.value = [{ role: 'user', text: initialText }]
  followUpText.value = ''
  errorText.value = ''
  open.value = true
  void runStream([{ role: 'user', text: initialText }])
}

function onSendFollowUp() {
  const text = followUpText.value.trim()
  if (!text || streaming.value) return
  followUpText.value = ''
  const history = messages.value.filter((m) => m.text.trim().length > 0)
  const requestMessages: EphemeralChatMessage[] = [...history, { role: 'user', text }]
  messages.value.push({ role: 'user', text })
  void runStream(requestMessages)
}

function onRetry() {
  if (streaming.value) return
  const history = messages.value.filter((m) => m.text.trim().length > 0)
  if (history.length === 0) return
  void runStream(history)
}

function onCancel() {
  stopStream()
  open.value = false
  messages.value = []
  followUpText.value = ''
  errorText.value = ''
}

function onConfirm() {
  if (!canConfirm.value) return
  const result = lastAssistantText.value.trim()
  stopStream()
  open.value = false
  messages.value = []
  followUpText.value = ''
  errorText.value = ''
  emit('confirm', result)
}

function onPopoverKeydown(e: KeyboardEvent) {
  if (e.key === 'Escape') {
    e.preventDefault()
    e.stopPropagation()
    onCancel()
  }
}

onBeforeUnmount(() => {
  stopStream()
})
</script>

<template>
  <el-popover
    v-if="enabled"
    :visible="open"
    placement="top-end"
    :width="440"
    :show-arrow="false"
    :teleported="true"
  >
    <template #reference>
      <el-button
        size="small"
        class="polish-trigger-btn"
        :disabled="!canOpen"
        aria-label="润色提示词"
        :title="canOpen ? '润色当前输入的提示词' : '请先在输入框中输入内容'"
        data-test="prompt-polish-btn"
        @click="onOpen"
      >
        <el-icon><MagicStick /></el-icon>
      </el-button>
    </template>

    <div
      class="polish-popover"
      data-test="prompt-polish-popover"
      @keydown="onPopoverKeydown"
    >
      <div class="polish-head">
        <span class="polish-head-title">提示词润色</span>
        <span v-if="streaming" class="polish-head-status">生成中…</span>
      </div>

      <div ref="scrollEl" class="polish-messages">
        <div
          v-for="(msg, idx) in messages"
          :key="idx"
          class="polish-msg"
          :class="msg.role === 'user' ? 'is-user' : 'is-assistant'"
        >
          <div class="polish-msg-body">{{ msg.text || (streaming && msg.role === 'assistant' ? '正在润色…' : '') }}</div>
        </div>

        <div v-if="errorText" class="polish-error" data-test="prompt-polish-error">
          <span>{{ errorText }}</span>
          <el-button link type="primary" size="small" @click="onRetry">重试</el-button>
        </div>
      </div>

      <div class="polish-followup">
        <el-input
          v-model="followUpText"
          size="small"
          placeholder="不满意？输入修改意见继续微调（Enter 发送）"
          :disabled="streaming"
          data-test="prompt-polish-followup"
          @keydown.enter.prevent="onSendFollowUp"
        />
        <el-button
          size="small"
          :disabled="streaming || !followUpText.trim()"
          aria-label="发送微调意见"
          data-test="prompt-polish-followup-send"
          @click="onSendFollowUp"
        >
          <el-icon><Promotion /></el-icon>
        </el-button>
      </div>

      <div class="polish-footer">
        <el-button size="small" data-test="prompt-polish-cancel" @click="onCancel">
          取消
        </el-button>
        <el-button
          size="small"
          type="primary"
          :disabled="!canConfirm"
          data-test="prompt-polish-confirm"
          @click="onConfirm"
        >
          确定
        </el-button>
      </div>
    </div>
  </el-popover>
</template>

<style scoped>
.polish-trigger-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  padding: 0 6px;
}

.polish-popover {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.polish-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding-bottom: 6px;
  border-bottom: 1px solid var(--color-border);
}

.polish-head-title {
  font-size: var(--text-size-12);
  font-weight: 600;
  color: var(--color-text);
}

.polish-head-status {
  font-size: var(--text-size-11);
  color: var(--color-accent);
}

.polish-messages {
  display: flex;
  flex-direction: column;
  gap: 8px;
  max-height: 240px;
  overflow-y: auto;
  padding: 2px 0;
}

.polish-msg {
  display: flex;
}

.polish-msg.is-user {
  justify-content: flex-end;
}

.polish-msg.is-assistant {
  justify-content: flex-start;
}

.polish-msg-body {
  max-width: 92%;
  white-space: pre-wrap;
  word-break: break-word;
  font-size: var(--text-size-12);
  line-height: 1.5;
  color: var(--color-text);
}

.polish-msg.is-user .polish-msg-body {
  padding: 6px 10px;
  border-radius: var(--radius);
  background: var(--color-surface-muted);
  border: 1px solid var(--color-border);
  color: var(--color-text-muted);
}

.polish-msg.is-assistant .polish-msg-body {
  padding: 2px 0;
}

.polish-error {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  padding: 6px 8px;
  border-radius: var(--radius);
  background: var(--color-danger-soft);
  color: var(--color-danger);
  font-size: var(--text-size-11);
}

.polish-followup {
  display: flex;
  align-items: center;
  gap: 4px;
  padding-top: 6px;
  border-top: 1px solid var(--color-border);
}

.polish-footer {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  gap: 8px;
}
</style>
