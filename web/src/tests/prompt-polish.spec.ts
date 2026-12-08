import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import PromptPolishButton from '../features/chat/composer/PromptPolishButton.vue'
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
    settings.promptPolish = { groupId: 0 }

    const wrapper = mount(PromptPolishButton, {
      props: { draftText: '帮我写一个脚本' },
    })

    expect(wrapper.find('[data-test="prompt-polish-btn"]').exists()).toBe(false)
  })

  it('disables the button when draftText is empty', () => {
    const settings = useSettingsStore()
    settings.promptPolish = { groupId: 5 }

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
    settings.promptPolish = { groupId: 5 }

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
      5,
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
    settings.promptPolish = { groupId: 5 }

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
})
