import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import PromptPolishButton from '../features/chat/composer/PromptPolishButton.vue'
import {
  buildPolishConversationContext,
  collapseLongCodeBlocks,
  trimAssistantReply,
} from '../features/chat/composer/polishContext'
import type { ChatEntry } from '../features/chat/state/entry'
import { useSettingsStore } from '../stores/settings'
import * as chatsApi from '../api/chats'

describe('PromptPolishButton', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
  })

  afterEach(() => {
    vi.restoreAllMocks()
  })

  it('hides the button when prompt polish is not configured', () => {
    const settings = useSettingsStore()
    settings.promptPolish = { enabled: false, modelId: 0 }

    const wrapper = mount(PromptPolishButton, {
      props: { draftText: '帮我写一个脚本' },
    })

    expect(wrapper.find('[data-test="prompt-polish-btn"]').exists()).toBe(false)
  })

  it('disables the button when draftText is empty', () => {
    const settings = useSettingsStore()
    settings.promptPolish = { enabled: true, modelId: 5 }

    const wrapper = mount(PromptPolishButton, {
      props: { draftText: '   ' },
    })

    const btn = wrapper.find('[data-test="prompt-polish-btn"]')
    expect(btn.exists()).toBe(true)
    expect(btn.text().trim()).toBe('')
    expect((btn.element as HTMLButtonElement).disabled).toBe(true)
  })

  it('streams initial polish result and emits confirm with final assistant reply', async () => {
    const settings = useSettingsStore()
    settings.promptPolish = { enabled: true, modelId: 5 }

    const streamSpy = vi
      .spyOn(chatsApi, 'streamEphemeralChat')
      .mockImplementation(async (_groupId, _messages, handlers) => {
        handlers.onDelta('任务目标：')
        handlers.onDelta('编写一个自动化备份脚本。')
      })

    const wrapper = mount(PromptPolishButton, {
      props: { draftText: '帮我写个备份脚本' },
      global: {
        stubs: {
          teleport: true,
        },
      },
    })

    await wrapper.find('[data-test="prompt-polish-btn"]').trigger('click')
    await flushPromises()

    expect(streamSpy).toHaveBeenCalledTimes(1)
    expect(streamSpy).toHaveBeenCalledWith(
      0,
      [{ role: 'user', text: '帮我写个备份脚本' }],
      expect.any(Object),
    )

    const confirmBtn = wrapper.find('[data-test="prompt-polish-confirm"]')
    expect(confirmBtn.exists()).toBe(true)
    expect((confirmBtn.element as HTMLButtonElement).disabled).toBe(false)

    await confirmBtn.trigger('click')
    await flushPromises()

    expect(wrapper.emitted('confirm')).toEqual([['任务目标：编写一个自动化备份脚本。']])
  })

  it('cancels without emitting confirm', async () => {
    const settings = useSettingsStore()
    settings.promptPolish = { enabled: true, modelId: 5 }

    vi.spyOn(chatsApi, 'streamEphemeralChat').mockImplementation(
      async (_groupId, _messages, handlers) => {
        handlers.onDelta('优化结果')
      },
    )

    const wrapper = mount(PromptPolishButton, {
      props: { draftText: '原始输入' },
      global: {
        stubs: {
          teleport: true,
        },
      },
    })

    await wrapper.find('[data-test="prompt-polish-btn"]').trigger('click')
    await flushPromises()

    await wrapper.find('[data-test="prompt-polish-cancel"]').trigger('click')
    await flushPromises()

    expect(wrapper.emitted('confirm')).toBeUndefined()
  })

  it('shows split dropdown only when conversationContext is present and passes context when chosen', async () => {
    const settings = useSettingsStore()
    settings.promptPolish = { enabled: true, modelId: 5 }

    const streamSpy = vi
      .spyOn(chatsApi, 'streamEphemeralChat')
      .mockImplementation(async (_groupId, _messages, handlers) => {
        handlers.onDelta('结合上下文后的指令')
      })

    const wrapper = mount(PromptPolishButton, {
      props: {
        draftText: '把上面那个加上重试',
        conversationContext: '会话名称：异步重构\n\n首轮用户输入：改成并发请求',
      },
      global: {
        stubs: {
          teleport: true,
        },
      },
    })

    expect(wrapper.find('[data-test="prompt-polish-split-group"]').exists()).toBe(true)

    // Main button triggers direct polish without context.
    await wrapper.find('[data-test="prompt-polish-btn"]').trigger('click')
    await flushPromises()
    expect(streamSpy).toHaveBeenLastCalledWith(
      0,
      [{ role: 'user', text: '把上面那个加上重试' }],
      expect.objectContaining({ context: undefined }),
    )
    expect(wrapper.find('[data-test="prompt-polish-context-badge"]').exists()).toBe(false)

    await wrapper.find('[data-test="prompt-polish-cancel"]').trigger('click')
    await flushPromises()

    // Dropdown menu item triggers polish with conversation context.
    await wrapper.find('[data-test="prompt-polish-menu-toggle"]').trigger('click')
    await wrapper.find('[data-test="prompt-polish-with-context"]').trigger('click')
    await flushPromises()

    expect(streamSpy).toHaveBeenLastCalledWith(
      0,
      [{ role: 'user', text: '把上面那个加上重试' }],
      expect.objectContaining({
        context: '会话名称：异步重构\n\n首轮用户输入：改成并发请求',
      }),
    )
    expect(wrapper.find('[data-test="prompt-polish-context-badge"]').exists()).toBe(true)
  })
})

describe('polishContext', () => {
  it('deduplicates first and latest user turn when only one turn exists', () => {
    const entries: ChatEntry[] = [
      { id: '1', kind: 'message', role: 'user', text: '第一轮问题', streaming: false },
      { id: '2', kind: 'message', role: 'assistant', text: '助手简短回答', streaming: false },
    ]
    const ctx = buildPolishConversationContext('测试会话', entries)
    expect(ctx).toContain('会话名称：测试会话')
    expect(ctx).toContain('首轮用户输入：第一轮问题')
    expect(ctx).not.toContain('最后一轮用户输入')
    expect(ctx).toContain('最后一轮助手回复：助手简短回答')
  })

  it('includes both first and latest user turns when multiple turns exist', () => {
    const entries: ChatEntry[] = [
      { id: '1', kind: 'message', role: 'user', text: '第一轮问题', streaming: false },
      { id: '2', kind: 'message', role: 'assistant', text: '第一轮回答', streaming: false },
      { id: '3', kind: 'message', role: 'user', text: '第二轮问题', streaming: false },
      { id: '4', kind: 'message', role: 'assistant', text: '第二轮回答', streaming: false },
    ]
    const ctx = buildPolishConversationContext('多轮会话', entries)
    expect(ctx).toContain('首轮用户输入：第一轮问题')
    expect(ctx).toContain('最后一轮用户输入：第二轮问题')
    expect(ctx).toContain('最后一轮助手回复：第二轮回答')
  })

  it('collapses long code blocks and keeps head and tail of oversized replies', () => {
    const longCode = Array.from({ length: 12 }, (_, i) => `const line${i} = ${i}`).join('\n')
    const withCode = `开头说明\n\`\`\`ts\n${longCode}\n\`\`\`\n结尾总结`
    expect(collapseLongCodeBlocks(withCode)).toBe('开头说明\n[已省略代码块]\n结尾总结')

    const headPart = '头'.repeat(450)
    const tailPart = '尾'.repeat(450)
    const trimmed = trimAssistantReply(`${headPart}中间无关内容${tailPart}`)
    expect(trimmed).toContain('...(已省略中间内容)...')
    expect(trimmed.startsWith('头'.repeat(400))).toBe(true)
    expect(trimmed.endsWith('尾'.repeat(400))).toBe(true)
  })
})
