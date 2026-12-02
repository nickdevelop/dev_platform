// 组织中心的五个模型下拉（助手默认运行大模型 / 员工运行模型 / 团队调度大脑模型 /
// 渠道模型覆盖 / 渠道抽屉的跟随模型）现在共用 shared/utils/modelOptions.ts 的一份
// 目录，这里盯住这份目录对外承诺的几件事：
//  - 主标题只放模型名（无名退回模型 id），服务名落在次级说明；
//  - 次级说明参与「输入即过滤」并高亮；
//  - 不支持文本的模型不进目录；
//  - 各处落库的取值口径没有走偏：助手 / 渠道存模型记录主键，员工 / 团队存模型 id 字符串。
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { flushPromises, mount } from '@vue/test-utils'
import type { Component } from 'vue'
import AssistantEditDialog from '../features/organization/assistants/AssistantEditDialog.vue'
import EmployeeEditDialog from '../features/organization/employees/EmployeeEditDialog.vue'
import TeamEditDialog from '../features/organization/teams/TeamEditDialog.vue'
import { useModelsStore } from '../stores/models'
import { usePromptsStore } from '../stores/prompts'
import { useRolesStore } from '../stores/roles'
import { useAgentsStore } from '../stores/agents'
import { embeddingModelOptionsById, embeddingModelOptionsByModelId } from '../shared/utils/modelOptions'
import { installTestCSRF } from './csrf-fixture'
import { optionHtml, optionLabels, pickOption, selectedValue, typeQuery } from './helpers/elSelect'

const SERVICES = [
  {
    id: 10,
    name: 'OpenAI 兼容站',
    baseUrl: 'https://api.one.example/v1',
    hasKey: true,
    secretRef: 'sec-10',
    enabled: true,
    models: [
      { id: 1, serviceId: 10, modelId: 'gpt-4o', name: 'GPT-4o', modelType: 'llm', supportsText: true, supportsImage: true, supportsTools: true, contextTokens: 128000, outputTokens: 8192, dimensions: 0, enabled: true, usable: true },
      // 没有展示名：主标题该退回模型 id
      { id: 2, serviceId: 10, modelId: 'gpt-4o-mini', name: '', modelType: 'llm', supportsText: true, supportsImage: false, supportsTools: true, contextTokens: 128000, outputTokens: 8192, dimensions: 0, enabled: true, usable: true },
      // Embedding 模型：即使 supportsText 误标为 true 也不该出现在 LLM 下拉里
      { id: 3, serviceId: 10, modelId: 'text-embedding-3', name: 'Embedding', modelType: 'embedding', supportsText: true, supportsImage: false, supportsTools: false, contextTokens: 8192, outputTokens: 0, dimensions: 1536, enabled: true, usable: true },
    ],
  },
  {
    id: 11,
    name: 'DeepSeek 官方',
    baseUrl: 'https://api.two.example/v1',
    hasKey: true,
    secretRef: 'sec-11',
    enabled: true,
    models: [
      { id: 4, serviceId: 11, modelId: 'deepseek-chat', name: 'DeepSeek Chat', modelType: 'llm', supportsText: true, supportsImage: false, supportsTools: true, contextTokens: 64000, outputTokens: 8192, dimensions: 0, enabled: true, usable: true },
    ],
  },
]

async function open(component: Component) {
  const wrapper = mount(component, { props: { visible: true } as never })
  await flushPromises()
  return wrapper
}

describe('组织中心的模型下拉共用一份目录', () => {
  beforeEach(() => {
    document.body.innerHTML = ''
    setActivePinia(createPinia())
    installTestCSRF('csrf-token')

    const modelsStore = useModelsStore()
    modelsStore.services = SERVICES as never
    modelsStore.load = vi.fn().mockResolvedValue(undefined)

    const promptsStore = usePromptsStore()
    promptsStore.prompts = []
    promptsStore.loadPrompts = vi.fn().mockResolvedValue(undefined)

    const rolesStore = useRolesStore()
    rolesStore.roles = []
    rolesStore.loadRoles = vi.fn().mockResolvedValue(undefined)

    const agentsStore = useAgentsStore()
    agentsStore.backends = []
    agentsStore.loadBackends = vi.fn().mockResolvedValue(undefined)
  })

  it('主标题只放模型名，服务名落在次级说明', async () => {
    const wrapper = await open(AssistantEditDialog)

    // 无名模型（gpt-4o-mini）的主标题退回模型 id；不支持文本的 Embedding 不在目录里
    expect(await optionLabels(wrapper, 'select-assistant-model')).toEqual([
      'GPT-4o',
      'gpt-4o-mini',
      'DeepSeek Chat',
    ])
    expect(optionHtml(wrapper, 'select-assistant-model', 0)).toContain('OpenAI 兼容站')
  })

  it('服务名落进次级说明后仍然参与匹配并高亮', async () => {
    const wrapper = await open(AssistantEditDialog)
    await typeQuery(wrapper, 'select-assistant-model', 'DeepSeek 官方')

    expect(await optionLabels(wrapper, 'select-assistant-model')).toEqual(['DeepSeek Chat'])
    expect(optionHtml(wrapper, 'select-assistant-model')).toContain('entity-option-hit')
  })

  it('助手未指定时回显「未指定」，选完落回模型记录主键', async () => {
    const wrapper = await open(AssistantEditDialog)
    // 空值项在 el-select 里只渲染 placeholder，所以那句文案必须与选项一字不差
    expect(selectedValue(wrapper, 'select-assistant-model')).toBe('')

    await pickOption(wrapper, 'select-assistant-model', 4)
    expect(selectedValue(wrapper, 'select-assistant-model')).toBe(4)
  })

  it('员工运行模型不预填「第一条」，落库的是模型 id 字符串', async () => {
    const wrapper = await open(EmployeeEditDialog)
    // 新建员工不替用户挑模型：空值，由 placeholder 提示、由必填校验拦截
    expect(selectedValue(wrapper, 'select-employee-model')).toBe('')

    await pickOption(wrapper, 'select-employee-model', 'deepseek-chat')
    expect(selectedValue(wrapper, 'select-employee-model')).toBe('deepseek-chat')
    expect(await optionLabels(wrapper, 'select-employee-model')).toContain('GPT-4o')
    expect(optionHtml(wrapper, 'select-employee-model', 0)).toContain('OpenAI 兼容站')
  })

  it('团队调度大脑模型与助手同构，同样不预填「第一条」', async () => {
    const wrapper = await open(TeamEditDialog)
    expect(selectedValue(wrapper, 'select-orchestrator-model')).toBe('')

    await pickOption(wrapper, 'select-orchestrator-model', 'deepseek-chat')
    expect(selectedValue(wrapper, 'select-orchestrator-model')).toBe('deepseek-chat')
    expect(await optionLabels(wrapper, 'select-orchestrator-model')).toContain('DeepSeek Chat')
  })

  it('Embedding 目录只返回 embedding 模型，不混入 LLM', () => {
    expect(embeddingModelOptionsById(SERVICES as never)).toEqual([
      { value: 3, label: 'Embedding', sublabel: 'OpenAI 兼容站' },
    ])
    expect(embeddingModelOptionsByModelId(SERVICES as never)).toEqual([
      { value: 'text-embedding-3', label: 'Embedding', sublabel: 'OpenAI 兼容站' },
    ])
  })
})
