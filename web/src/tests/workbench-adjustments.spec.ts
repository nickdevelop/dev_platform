// Coverage for the six workbench adjustments: tab bar, step groups + subagent
// popup, and the stepwise question queue.
import { describe, expect, it } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import MessageView from '../features/chat/rendering/MessageView.vue'
import QuestionQueue from '../features/chat/interactions/QuestionQueue.vue'
import SessionTabs from '../features/workspace/SessionTabs.vue'
import WorkbenchTabStrip from '../shared/components/WorkbenchTabStrip.vue'
import { tabKey, useOpenTabsStore } from '../stores/openTabs'
import type { Capabilities } from '../api/sessions'
import type { ChatEntry } from '../stores/sessions'

function capabilities(): Capabilities {
  return {
    streaming: true,
    sessionDiscovery: false,
    sessionContinue: false,
    stop: true,
    interrupt: false,
    modelSelection: false,
    toolCallEvents: true,
    toolConfirmation: false,
    sessionHistory: false,
    rawEvents: false,
  }
}

describe('step groups and subagent popup', () => {
  it('groups consecutive thinking and tool entries into one step card', () => {
    const entries: ChatEntry[] = [
      { id: 'u1', kind: 'message', role: 'user', text: 'hi', streaming: false },
      { id: 't1', kind: 'thinking', role: 'assistant', text: 'plan', streaming: false },
      {
        id: 'c1', kind: 'tool_call', role: 'assistant', text: 'read', name: 'read',
        callId: 'call-1', input: { path: '/a.md' }, streaming: false,
      },
      { id: 'r1', kind: 'tool_result', role: 'tool', text: 'ok', callId: 'call-1', streaming: false },
      { id: 'a1', kind: 'message', role: 'assistant', text: 'done', streaming: false },
    ]
    const wrapper = mount(MessageView, { props: { messages: entries, capabilities: capabilities() } })
    expect(wrapper.find('[data-test="step-group"]').exists()).toBe(true)
    // The tool block still renders inside the group.
    expect(wrapper.find('[data-test="tool-call"]').exists()).toBe(true)
    expect(wrapper.find('.step-title').text()).toContain('使用了 1 个 文件读取')
    // The group starts folded: activity stays out of the way until the user
    // opens it by hand.
    expect(wrapper.find('[data-test="step-group"]').attributes('open')).toBeUndefined()
  })

  it('opens a dialog for subagent tool calls', async () => {
    const entries: ChatEntry[] = [
      {
        id: 'c1', kind: 'tool_call', role: 'assistant', text: 'task', name: 'task',
        callId: 'call-9', input: { description: 'sub job', prompt: 'do it' }, streaming: false,
      },
      {
        id: 'r1', kind: 'tool_result', role: 'tool',
        text: '<subagent sessionID="ses_child" state="completed">\n# report', callId: 'call-9', streaming: false,
      },
    ]
    const wrapper = mount(MessageView, { props: { messages: entries, capabilities: capabilities() } })
    expect(wrapper.find('[data-test="subagent-open"]').exists()).toBe(true)
    await wrapper.find('[data-test="subagent-open"]').trigger('click')
    const dialog = wrapper.find('[data-test="subagent-dialog"]')
    expect(dialog.exists()).toBe(true)
    expect(dialog.text()).toContain('ses_child')
    await dialog.find('[data-test="subagent-close"]').trigger('click')
    expect(wrapper.find('[data-test="subagent-dialog"]').exists()).toBe(false)
  })
})

describe('question queue', () => {
  it('answers one field at a time and submits once', async () => {
    const wrapper = mount(QuestionQueue, {
      props: {
        forms: [
          {
            id: 'frm_1', sessionId: 's1', title: 'pick',
            fields: [
              { key: 'a', type: 'string', title: 'first', required: true },
              { key: 'b', type: 'string', title: 'second', required: true },
            ],
          },
        ],
      },
    })
    // Only the first question shows with a next button, no submit yet.
    expect(wrapper.text()).toContain('first')
    expect(wrapper.text()).not.toContain('second')
    expect(wrapper.find('[data-test="submit-answer"]').exists()).toBe(false)
    await wrapper.find('.text-input').setValue('one')
    await wrapper.find('[data-test="question-next"]').trigger('click')
    expect(wrapper.text()).toContain('second')
    await wrapper.find('.text-input').setValue('two')
    await wrapper.find('[data-test="submit-answer"]').trigger('click')
    expect(wrapper.emitted('submit')).toEqual([[ 'frm_1', { a: 'one', b: 'two' } ]])
  })

  it('queues multiple forms one at a time', async () => {
    const wrapper = mount(QuestionQueue, {
      props: {
        forms: [
          { id: 'f1', sessionId: 's1', title: 'one', fields: [{ key: 'a', type: 'string', title: 'A' }] },
          { id: 'f2', sessionId: 's1', title: 'two', fields: [{ key: 'b', type: 'string', title: 'B' }] },
        ],
      },
    })
    expect(wrapper.find('[data-form-id="f1"]').exists()).toBe(true)
    expect(wrapper.text()).toContain('表单 1/2')
    await wrapper.findAll('.queue-tab')[1].trigger('click')
    await flushPromises()
    expect(wrapper.find('[data-form-id="f2"]').exists()).toBe(true)
  })

  it('collapses and expands the answer area without losing input', async () => {
    const wrapper = mount(QuestionQueue, {
      props: {
        forms: [
          { id: 'f1', sessionId: 's1', title: '折叠检查', fields: [{ key: 'a', type: 'string', title: 'A' }] },
        ],
      },
    })

    const toggle = wrapper.find('[data-test="question-collapse-toggle"]')
    const body = wrapper.find('[data-test="question-body"]')
    expect(wrapper.find('[data-test="question-form"]').attributes('data-collapsed')).toBe('false')
    expect(toggle.attributes('aria-expanded')).toBe('true')
    expect((body.element as HTMLElement).style.display).toBe('')

    await wrapper.find('.text-input').setValue('keep me')
    await toggle.trigger('click')

    expect(toggle.attributes('aria-expanded')).toBe('false')
    expect(wrapper.find('[data-test="question-form"]').attributes('data-collapsed')).toBe('true')
    expect((body.element as HTMLElement).style.display).toBe('none')

    await toggle.trigger('click')
    expect((body.element as HTMLElement).style.display).toBe('')
    expect((wrapper.find('.text-input').element as HTMLInputElement).value).toBe('keep me')
  })
})

describe('session tabs and open-tabs store', () => {
  it('opens, labels and closes tabs', () => {
    localStorage.clear()
    setActivePinia(createPinia())
    const store = useOpenTabsStore()
    store.closeAllTabs()
    store.openTab(1, 's1', 'Session One')
    store.openTab(1, 's2', 'Session Two')
    expect(store.tabs).toHaveLength(2)
    store.updateTitle('s1', 'Renamed')
    expect(store.tabs[0]).toMatchObject({ kind: 'session', sessionId: 's1', title: 'Renamed' })
    store.closeTab('s1')
    expect(store.tabs.map(tabKey)).toEqual(['s2'])
  })

  it('renders tabs with active state and emits select/close', async () => {
    const wrapper = mount(SessionTabs, {
      props: {
        tabs: [
          { kind: 'session', projectId: 1, sessionId: 's1', title: 'One' },
          { kind: 'session', projectId: 1, sessionId: 's2', title: 'Two' },
        ],
        activeKey: 's2',
      },
    })
    const tabs = wrapper.findAll('[data-test="open-tab"]')
    expect(tabs).toHaveLength(2)
    expect(tabs[1].classes()).toContain('active')
    await tabs[0].find('.tab-select').trigger('click')
    expect(wrapper.emitted('select')?.[0]?.[0]).toMatchObject({ sessionId: 's1' })
    await tabs[0].find('[data-test="close-tab"]').trigger('click')
    expect(wrapper.emitted('close')?.[0]?.[0]).toMatchObject({ sessionId: 's1' })
  })

  it('marks a running session tab with an animated icon before its label', () => {
    const wrapper = mount(SessionTabs, {
      props: {
        tabs: [
          { kind: 'session', projectId: 1, sessionId: 's1', title: 'One' },
          { kind: 'session', projectId: 1, sessionId: 's2', title: 'Two' },
        ],
        activeKey: 's1',
        runningSessionIds: ['s1'],
      },
    })
    const tabs = wrapper.findAll('[data-test="open-tab"]')
    expect(tabs[0].find('[data-test="running-indicator"]').exists()).toBe(true)
    expect(tabs[0].find('.tab-dot').exists()).toBe(false)
    // The running marker carries the state as its accessible name rather than
    // as visible text.
    expect(tabs[0].text()).toContain('One')
    expect(tabs[0].text()).not.toContain('运行中')
    expect(tabs[1].find('[data-test="running-indicator"]').exists()).toBe(false)
    expect(tabs[1].find('.tab-dot').exists()).toBe(true)
  })

  it('closes a tab on a middle click and offers the context menu', async () => {
    const wrapper = mount(SessionTabs, {
      props: {
        tabs: [
          { kind: 'session', projectId: 1, sessionId: 's1', title: 'One' },
          { kind: 'session', projectId: 1, sessionId: 's2', title: 'Two' },
        ],
        activeKey: 's1',
      },
    })
    const first = wrapper.findAll('[data-test="open-tab"]')[0]
    await first.trigger('auxclick', { button: 1 })
    expect(wrapper.emitted('close')?.[0]?.[0]).toMatchObject({ sessionId: 's1' })

    // The menu opens on the tab and closes after a choice.
    await first.trigger('contextmenu', { clientX: 10, clientY: 20 })
    expect(wrapper.find('[data-test="tab-menu"]').exists()).toBe(true)
    await wrapper.find('[data-test="menu-close-others"]').trigger('click')
    expect(wrapper.emitted('closeOthers')?.[0]?.[0]).toMatchObject({ sessionId: 's1' })
    expect(wrapper.find('[data-test="tab-menu"]').exists()).toBe(false)

    await first.trigger('contextmenu', { clientX: 10, clientY: 20 })
    await wrapper.find('[data-test="menu-close-all"]').trigger('click')
    expect(wrapper.emitted('closeAll')).toHaveLength(1)
  })

  it('marks a pinned tab, hides its close control and refuses a middle click', async () => {
    const wrapper = mount(SessionTabs, {
      props: {
        tabs: [
          { kind: 'session', projectId: 1, sessionId: 's1', title: 'One', pinned: true },
          { kind: 'session', projectId: 1, sessionId: 's2', title: 'Two' },
        ],
        activeKey: 's1',
      },
    })
    const tabs = wrapper.findAll('[data-test="open-tab"]')
    expect(tabs[0].attributes('data-pinned')).toBe('true')
    expect(tabs[0].find('[data-test="close-tab"]').exists()).toBe(false)

    await tabs[0].trigger('auxclick', { button: 1 })
    expect(wrapper.emitted('close')).toBeUndefined()

    // The menu offers to unpin the tab and disables a plain close.
    await tabs[0].trigger('contextmenu', { clientX: 10, clientY: 20 })
    expect(wrapper.find('[data-test="menu-toggle-pin"]').text()).toContain('取消固定')
    expect(wrapper.find('[data-test="menu-close"]').attributes('disabled')).toBeDefined()
    await wrapper.find('[data-test="menu-toggle-pin"]').trigger('click')
    expect(wrapper.emitted('togglePin')?.[0]?.[0]).toMatchObject({ sessionId: 's1' })
  })

  it('converts vertical mouse wheel into horizontal scroll and shows floating scrollbar only on overflow', async () => {
    const wrapper = mount(WorkbenchTabStrip, {
      slots: {
        default: '<div class="wb-tab">Tab 1</div><div class="wb-tab">Tab 2</div>',
      },
    })

    const scroller = wrapper.find('.wb-tab-scroller').element as HTMLElement
    // Initially no overflow -> floating scrollbar not rendered
    Object.defineProperty(scroller, 'clientWidth', { value: 200, configurable: true })
    Object.defineProperty(scroller, 'scrollWidth', { value: 200, configurable: true })
    ;(wrapper.vm as any).syncScrollbar()
    await flushPromises()
    expect(wrapper.find('[data-test="tab-floating-scrollbar"]').exists()).toBe(false)

    // Overflowing tabs -> floating scrollbar appears with thumb
    Object.defineProperty(scroller, 'scrollWidth', { value: 600, configurable: true })
    ;(wrapper.vm as any).syncScrollbar()
    await flushPromises()
    expect(wrapper.find('[data-test="tab-floating-scrollbar"]').exists()).toBe(true)

    // Wheel deltaY scrolls horizontally
    const wheelEvent = new WheelEvent('wheel', { deltaY: 80, cancelable: true })
    scroller.dispatchEvent(wheelEvent)
    await flushPromises()
    expect(scroller.scrollLeft).toBe(80)
    expect(wheelEvent.defaultPrevented).toBe(true)
  })
})
