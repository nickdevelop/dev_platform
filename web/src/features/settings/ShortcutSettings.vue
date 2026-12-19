<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { ElMessage } from 'element-plus'
import { isDesktopApp, type ShortcutConfig } from '../../shared/desktop'

const props = withDefaults(
  defineProps<{
    hideHeader?: boolean
  }>(),
  {
    hideHeader: false,
  },
)

const isDesktop = computed(() => isDesktopApp || Boolean(window.desktopAPI?.getShortcuts))
const loading = ref(false)
const saving = ref(false)
const recordingField = ref<keyof ShortcutConfig | null>(null)

const form = reactive<ShortcutConfig>({
  quickAssistant: 'Alt+E',
  terminal: 'Alt+T',
})

const fieldErrors = reactive<Partial<Record<keyof ShortcutConfig, string>>>({})

function formatAccelerator(event: KeyboardEvent): string | null {
  const key = event.key
  if (!key) return null

  // Ignore standalone modifier presses
  if (['Control', 'Alt', 'Shift', 'Meta', 'OS'].includes(key)) {
    return null
  }

  const parts: string[] = []
  if (event.ctrlKey) parts.push('CommandOrControl')
  if (event.metaKey && !event.ctrlKey) parts.push('Super')
  if (event.altKey) parts.push('Alt')
  if (event.shiftKey) parts.push('Shift')

  // Require at least one modifier for global shortcuts
  if (parts.length === 0) {
    return null
  }

  let mainKey = key
  if (key === ' ') mainKey = 'Space'
  else if (key.length === 1) mainKey = key.toUpperCase()
  else if (key === 'ArrowUp') mainKey = 'Up'
  else if (key === 'ArrowDown') mainKey = 'Down'
  else if (key === 'ArrowLeft') mainKey = 'Left'
  else if (key === 'ArrowRight') mainKey = 'Right'

  parts.push(mainKey)
  return parts.join('+')
}

function onShortcutKeydown(field: keyof ShortcutConfig, event: Event | KeyboardEvent) {
  if (!('key' in event)) return
  event.preventDefault()
  event.stopPropagation()

  if (event.key === 'Escape') {
    recordingField.value = null
    return
  }

  if (event.key === 'Backspace' || event.key === 'Delete') {
    form[field] = ''
    fieldErrors[field] = ''
    recordingField.value = null
    return
  }

  const acc = formatAccelerator(event)
  if (!acc) {
    fieldErrors[field] = '请配合修饰键（Ctrl / Alt / Shift）按下目标按键'
    return
  }

  form[field] = acc
  fieldErrors[field] = ''
  recordingField.value = null
}

async function loadShortcuts() {
  if (!window.desktopAPI?.getShortcuts) return
  loading.value = true
  try {
    const cfg = await window.desktopAPI.getShortcuts()
    form.quickAssistant = cfg.quickAssistant
    form.terminal = cfg.terminal
  } catch (err: any) {
    ElMessage.error(err?.message || '读取快捷键配置失败')
  } finally {
    loading.value = false
  }
}

async function saveShortcuts() {
  if (!window.desktopAPI?.saveShortcuts) return
  fieldErrors.quickAssistant = ''
  fieldErrors.terminal = ''
  saving.value = true
  try {
    const result = await window.desktopAPI.saveShortcuts({
      quickAssistant: form.quickAssistant.trim(),
      terminal: form.terminal.trim(),
    })
    if (!result.ok) {
      if (result.errors?.quickAssistant) fieldErrors.quickAssistant = result.errors.quickAssistant
      if (result.errors?.terminal) fieldErrors.terminal = result.errors.terminal
      ElMessage.error('部分快捷键注册失败，请检查是否被占用或冲突')
      return
    }
    form.quickAssistant = result.config.quickAssistant
    form.terminal = result.config.terminal
    ElMessage.success('全局快捷键已保存并生效')
  } catch (err: any) {
    ElMessage.error(err?.message || '保存快捷键配置失败')
  } finally {
    saving.value = false
  }
}

async function resetDefaults() {
  if (!window.desktopAPI?.resetShortcuts) return
  fieldErrors.quickAssistant = ''
  fieldErrors.terminal = ''
  saving.value = true
  try {
    const result = await window.desktopAPI.resetShortcuts()
    form.quickAssistant = result.config.quickAssistant
    form.terminal = result.config.terminal
    if (result.ok) {
      ElMessage.success('已恢复默认全局快捷键')
    } else {
      if (result.errors?.quickAssistant) fieldErrors.quickAssistant = result.errors.quickAssistant
      if (result.errors?.terminal) fieldErrors.terminal = result.errors.terminal
      ElMessage.warning('已重置为默认值，但部分快捷键注册失败')
    }
  } catch (err: any) {
    ElMessage.error(err?.message || '恢复默认快捷键失败')
  } finally {
    saving.value = false
  }
}

onMounted(() => {
  void loadShortcuts()
})
</script>

<template>
  <div class="settings-page" data-test="shortcut-settings-page">
    <header v-if="!props.hideHeader" class="page-header">
      <div class="page-header-text">
        <h1 class="page-title">全局快捷键</h1>
        <p class="page-subtitle">配置桌面端全局呼出快捷助手与独立终端窗口的组合键</p>
      </div>
    </header>

    <div class="page-scroll-body">
      <section v-if="!isDesktop" class="surface-card">
        <el-empty description="全局快捷键仅在桌面端（Electron）应用中可用" />
      </section>

      <section v-else class="surface-card" aria-labelledby="shortcut-global-title">
        <header class="surface-card-head">
          <h2 id="shortcut-global-title" class="surface-card-title">桌面端全局快捷键</h2>
          <p class="surface-card-desc">
            点击输入框后直接按下组合键即可录制（如 Alt+E、Alt+T）；按 Backspace 清空，按 Esc 取消录制
          </p>
        </header>

        <div class="form-measure" v-loading="loading">
          <el-form label-position="top" @submit.prevent="saveShortcuts">
            <el-form-item
              label="呼出 / 隐藏快捷助手"
              :error="fieldErrors.quickAssistant"
            >
              <div class="flex items-center gap-2 w-full">
                <el-input
                  :model-value="recordingField === 'quickAssistant' ? '请按下组合键...' : form.quickAssistant"
                  readonly
                  placeholder="例如 Alt+E"
                  data-test="shortcut-input-quick-assistant"
                  @focus="recordingField = 'quickAssistant'"
                  @blur="recordingField = null"
                  @keydown="onShortcutKeydown('quickAssistant', $event)"
                />
                <el-button
                  v-if="form.quickAssistant"
                  @click="form.quickAssistant = ''; fieldErrors.quickAssistant = ''"
                >
                  清空
                </el-button>
              </div>
              <p class="text-xs text-platform-text-muted mt-1">
                Switch 切换：未打开或被遮挡时前置聚焦，已聚焦时隐藏并保留现场。
              </p>
            </el-form-item>

            <el-form-item
              label="呼出独立终端窗口"
              :error="fieldErrors.terminal"
            >
              <div class="flex items-center gap-2 w-full">
                <el-input
                  :model-value="recordingField === 'terminal' ? '请按下组合键...' : form.terminal"
                  readonly
                  placeholder="例如 Alt+T"
                  data-test="shortcut-input-terminal"
                  @focus="recordingField = 'terminal'"
                  @blur="recordingField = null"
                  @keydown="onShortcutKeydown('terminal', $event)"
                />
                <el-button
                  v-if="form.terminal"
                  @click="form.terminal = ''; fieldErrors.terminal = ''"
                >
                  清空
                </el-button>
              </div>
              <p class="text-xs text-platform-text-muted mt-1">
                只弹出不做隐藏：未打开或被遮挡时前置聚焦，已聚焦时保持当前状态。
              </p>
            </el-form-item>

            <div class="flex items-center gap-2 pt-2">
              <el-button
                type="primary"
                :loading="saving"
                data-test="shortcut-save-btn"
                @click="saveShortcuts"
              >
                保存并应用
              </el-button>
              <el-button
                :disabled="saving"
                data-test="shortcut-reset-btn"
                @click="resetDefaults"
              >
                恢复默认
              </el-button>
            </div>
          </el-form>
        </div>
      </section>
    </div>
  </div>
</template>
