<script setup lang="ts">
import { reactive, ref } from 'vue'
import type { FormInstance, FormRules } from 'element-plus'
import EntityFormDialog from '../../shared/components/EntityFormDialog.vue'
import type { CoderPlugin, CoderPluginHookAction, CoderPluginPayload } from '../../api/engines'

const props = defineProps<{
  plugin: CoderPlugin | null
  saving?: boolean
}>()

const emit = defineEmits<{
  save: [payload: CoderPluginPayload]
  cancel: []
}>()

const formRef = ref<FormInstance>()

function parseToolNames(action?: CoderPluginHookAction | null): string {
  return action?.toolNames?.join(', ') || ''
}

const form = reactive({
  name: props.plugin?.name || '',
  description: props.plugin?.description || '',
  enabled: props.plugin ? props.plugin.enabled : true,
  beforeUserMessagePrompt: props.plugin?.beforeUserMessage?.prompt || '',
  beforeToolCallPrompt: props.plugin?.beforeToolCall?.prompt || '',
  beforeToolCallTools: parseToolNames(props.plugin?.beforeToolCall),
  afterToolCallPrompt: props.plugin?.afterToolCall?.prompt || '',
  afterToolCallTools: parseToolNames(props.plugin?.afterToolCall),
  beforeTurnEndPrompt: props.plugin?.beforeTurnEnd?.prompt || '',
  beforeCompactPrompt: props.plugin?.beforeCompact?.prompt || '',
})

const rules: FormRules<typeof form> = {
  name: [{ required: true, message: '请输入 Plugin 名称', trigger: 'blur' }],
}

function buildAction(promptText: string, toolFilter?: string): CoderPluginHookAction | null {
  const prompt = promptText.trim()
  if (!prompt) return null
  const toolNames = (toolFilter || '')
    .split(/[,，\s]+/)
    .map((s) => s.trim())
    .filter(Boolean)
  return {
    mode: 'prompt',
    prompt,
    ...(toolNames.length > 0 ? { toolNames } : {}),
  }
}

async function handleSave() {
  if (!formRef.value) return
  const valid = await formRef.value.validate().catch(() => false)
  if (!valid) return

  emit('save', {
    name: form.name.trim(),
    description: form.description.trim() || undefined,
    enabled: form.enabled,
    beforeUserMessage: buildAction(form.beforeUserMessagePrompt),
    beforeToolCall: buildAction(form.beforeToolCallPrompt, form.beforeToolCallTools),
    afterToolCall: buildAction(form.afterToolCallPrompt, form.afterToolCallTools),
    beforeTurnEnd: buildAction(form.beforeTurnEndPrompt),
    beforeCompact: buildAction(form.beforeCompactPrompt),
  })
}
</script>

<template>
  <EntityFormDialog
    :title="plugin ? '编辑 Plugin' : '新建 Plugin'"
    subtitle="在内置编码 Agent 生命周期节点注入提示词（预览版 · 预留脚本扩展位，留空表示不启用该 Hook）"
    :identifier="plugin?.id || null"
    :saving="saving"
    :width="640"
    save-test="save-coder-plugin"
    @save="handleSave"
    @cancel="emit('cancel')"
  >
    <el-form ref="formRef" :model="form" :rules="rules" label-position="top">
      <div class="entity-section">
        <div class="entity-section-head">
          <h3 class="entity-section-title">基础信息</h3>
        </div>
        <div class="entity-grid-2">
          <el-form-item label="Plugin 名称" prop="name">
            <el-input v-model="form.name" placeholder="例如：防假完成自检 / 脏现场提醒" />
          </el-form-item>
          <el-form-item label="启用状态">
            <div class="inset-switch-row">
              <span>启用后立即对全局内置会话生效</span>
              <el-switch v-model="form.enabled" />
            </div>
          </el-form-item>
        </div>
        <el-form-item label="说明（可选）">
          <el-input v-model="form.description" placeholder="简述该 Plugin 用于验证哪类行为或约束" />
        </el-form-item>
      </div>

      <div class="entity-section">
        <div class="entity-section-head">
          <h3 class="entity-section-title">Hook 提示词注入</h3>
          <span class="field-hint">当前动作模式：提示词注入（Prompt）</span>
        </div>

        <el-form-item label="1. 用户消息发送时（BeforeUserMessage）">
          <el-input
            v-model="form.beforeUserMessagePrompt"
            type="textarea"
            :rows="2"
            placeholder="每轮用户发消息、开始推理前追加到当轮上下文（例如：先检查工作区未提交改动再动手）"
          />
        </el-form-item>

        <el-form-item label="2. 工具执行前（BeforeToolCall）">
          <el-input
            v-model="form.beforeToolCallPrompt"
            type="textarea"
            :rows="2"
            placeholder="工具执行前注入前置提示（安全附加至该工具结果，不破坏协议顺序）"
          />
          <el-input
            v-model="form.beforeToolCallTools"
            class="mt-1.5"
            placeholder="可选工具名过滤（逗号分隔，如 edit_file, write_file；留空对全部工具生效）"
          />
        </el-form-item>

        <el-form-item label="3. 工具执行后（AfterToolCall）">
          <el-input
            v-model="form.afterToolCallPrompt"
            type="textarea"
            :rows="2"
            placeholder="工具返回结果后追加引导提示（例如：修改代码后请确认关联引用与测试）"
          />
          <el-input
            v-model="form.afterToolCallTools"
            class="mt-1.5"
            placeholder="可选工具名过滤（逗号分隔，如 edit_file, write_file；留空对全部工具生效）"
          />
        </el-form-item>

        <el-form-item label="4. 回合结束前（BeforeTurnEnd）">
          <el-input
            v-model="form.beforeTurnEndPrompt"
            type="textarea"
            :rows="2"
            placeholder="模型准备交卷前触发（单轮最多拦截 1 次防死循环，且不向前端展示为用户气泡；如：确认是否真实运行测试或保存记忆）"
          />
        </el-form-item>

        <el-form-item label="5. 上下文压缩前（BeforeCompact）">
          <el-input
            v-model="form.beforeCompactPrompt"
            type="textarea"
            :rows="2"
            placeholder="长会话触发摘要压缩时附加给摘要模型的额外要求（例如：务必保留关键文件路径与未解决报错）"
          />
        </el-form-item>
      </div>
    </el-form>
  </EntityFormDialog>
</template>
