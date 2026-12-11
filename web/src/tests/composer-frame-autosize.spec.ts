import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { mount } from '@vue/test-utils'
import { nextTick } from 'vue'
import ChatComposerFrame from '../features/chat/composer/ChatComposerFrame.vue'

// 弹性高度状态机的契约测试。
//
// jsdom 没有排版引擎：取不到计算行高时状态机回落到 21px（--text-size-14 × 1.5），
// 所以 3 行 = 63px、10 行 = 210px 是确定值；scrollHeight / clientHeight 靠打桩给出。
// 断言看的是「JS 写什么、CSS 夹什么」这两件事的分工，而不是某个具体像素表。

const LINE = 21

// 行高是「N 行」的换算基准，这里把它钉在设计档（--text-size-14 × 1.5 = 21px）上：
// 组件必须在元素就绪后实测行高，所以 mock 的 getComputedStyle 就是它的真值来源。
beforeEach(() => {
  vi.spyOn(window, 'getComputedStyle').mockReturnValue({
    lineHeight: `${LINE}px`,
    fontSize: '14px',
  } as unknown as CSSStyleDeclaration)
})

afterEach(() => {
  vi.restoreAllMocks()
})

function mountFrame(props: Record<string, unknown> = {}) {
  return mount(ChatComposerFrame, {
    props: { modelValue: '', inputId: 'say', sendShortcut: 'enter' as const, ...props },
  })
}

function textareaOf(wrapper: ReturnType<typeof mountFrame>) {
  return wrapper.find('textarea').element as HTMLTextAreaElement
}

// 给元素贴上排版结果：可见高度、内容高度、盒子高度。
function stubGeometry(
  el: HTMLElement,
  { clientHeight, scrollHeight, height }: { clientHeight: number; scrollHeight: number; height: number },
) {
  Object.defineProperty(el, 'clientHeight', { value: clientHeight, configurable: true })
  Object.defineProperty(el, 'scrollHeight', { value: scrollHeight, configurable: true })
  el.getBoundingClientRect = () =>
    ({ height, width: 420, top: 0, left: 0, right: 420, bottom: height }) as DOMRect
}

// clientY 是 MouseEvent 原型上的只读访问器，VTU 的 trigger 赋值不上，必须构造真实事件。
function pressResizer(el: Element, clientY: number) {
  el.dispatchEvent(new MouseEvent('mousedown', { bubbles: true, cancelable: true, clientY }))
}

function dragTo(clientY: number) {
  window.dispatchEvent(new MouseEvent('mousemove', { clientY }))
  window.dispatchEvent(new MouseEvent('mouseup', { clientY }))
}

async function typeInto(wrapper: ReturnType<typeof mountFrame>, text: string) {
  await wrapper.find('textarea').setValue(text)
  await nextTick()
}

describe('ChatComposerFrame 弹性高度', () => {
  it('默认 3~10 行：上下限写成 CSS 夹值，rows 与下限同行数', () => {
    const wrapper = mountFrame()
    const style = textareaOf(wrapper).style

    expect(textareaOf(wrapper).getAttribute('rows')).toBe('3')
    expect(style.minHeight).toBe(`${3 * LINE}px`)
    expect(style.maxHeight).toBe(`${10 * LINE}px`)
    expect(style.height).toBe('')
  })

  it('行数上下限可按界面配置（快捷助手 2~6 行）', () => {
    const wrapper = mountFrame({ minLines: 2, maxLines: 6 })
    const style = textareaOf(wrapper).style

    expect(textareaOf(wrapper).getAttribute('rows')).toBe('2')
    expect(style.minHeight).toBe(`${2 * LINE}px`)
    expect(style.maxHeight).toBe(`${6 * LINE}px`)
  })

  it('内容不足下限时由 CSS 下限托住，JS 不强行撑高', async () => {
    const wrapper = mountFrame()
    const el = textareaOf(wrapper)
    stubGeometry(el, { clientHeight: 3 * LINE, scrollHeight: 3 * LINE, height: 3 * LINE })

    await typeInto(wrapper, '一行话')

    expect(el.style.height).toBe(`${3 * LINE}px`)
    expect(el.style.minHeight).toBe(`${3 * LINE}px`)
  })

  it('内容超过 10 行时写回内容高度，交给 max-height 封顶并出现滚动条', async () => {
    const wrapper = mountFrame()
    const el = textareaOf(wrapper)
    const tall = 19 * LINE
    stubGeometry(el, { clientHeight: 10 * LINE, scrollHeight: tall, height: 10 * LINE })

    await typeInto(wrapper, '很长的草稿'.repeat(40))

    // JS 只负责报告内容真实高度；封顶与滚动由 max-height 完成。
    expect(el.style.height).toBe(`${tall}px`)
    expect(el.style.maxHeight).toBe(`${10 * LINE}px`)
  })

  it('隐藏态（KeepAlive detach）读到的 0 高度不会被写回，避免输入框塌成一条线', async () => {
    const wrapper = mountFrame()
    const el = textareaOf(wrapper)
    stubGeometry(el, { clientHeight: 0, scrollHeight: 0, height: 0 })

    await typeInto(wrapper, '切回来的草稿')

    expect(el.style.height).toBe('')
  })

  it('拖拽手柄即切入手动态：解除上限且此后不再自适应', async () => {
    const wrapper = mountFrame()
    const el = textareaOf(wrapper)
    stubGeometry(el, { clientHeight: 3 * LINE, scrollHeight: 3 * LINE, height: 3 * LINE })

    pressResizer(wrapper.find('[data-test="composer-resizer"]').element, 300)
    dragTo(200)
    await nextTick()

    expect(el.style.height).toBe(`${3 * LINE + 100}px`)
    expect(el.style.maxHeight).toBe('none')

    const manualHeight = el.style.height
    stubGeometry(el, { clientHeight: 163, scrollHeight: 400, height: 163 })
    await typeInto(wrapper, '手动态下继续输入')

    expect(el.style.height).toBe(manualHeight)
  })

  it('双击手柄交回自适应：重新按内容测量并恢复 10 行上限', async () => {
    const wrapper = mountFrame()
    const el = textareaOf(wrapper)
    stubGeometry(el, { clientHeight: 3 * LINE, scrollHeight: 3 * LINE, height: 3 * LINE })

    pressResizer(wrapper.find('[data-test="composer-resizer"]').element, 300)
    dragTo(100)
    await nextTick()
    expect(el.style.maxHeight).toBe('none')

    const grown = 7 * LINE
    stubGeometry(el, { clientHeight: 200, scrollHeight: grown, height: 200 })
    await wrapper.find('[data-test="composer-resizer"]').trigger('dblclick')
    await nextTick()

    expect(el.style.height).toBe(`${grown}px`)
    expect(el.style.maxHeight).toBe(`${10 * LINE}px`)
    expect(el.style.minHeight).toBe(`${3 * LINE}px`)
  })

  it('拖拽边界仍是 36px ~ 600px', async () => {
    const wrapper = mountFrame()
    const el = textareaOf(wrapper)
    stubGeometry(el, { clientHeight: 3 * LINE, scrollHeight: 3 * LINE, height: 3 * LINE })
    const resizer = wrapper.find('[data-test="composer-resizer"]')

    pressResizer(resizer.element, 500)
    dragTo(-2000)
    await nextTick()
    expect(el.style.height).toBe('600px')

    pressResizer(resizer.element, 100)
    dragTo(5000)
    await nextTick()
    expect(el.style.height).toBe('36px')
  })

  it('紧凑界面隐藏拖拽手柄，但弹性高度照常生效', () => {
    const wrapper = mountFrame({ resizable: false })
    expect(wrapper.find('[data-test="composer-resizer"]').exists()).toBe(false)
    expect(textareaOf(wrapper).style.maxHeight).toBe(`${10 * LINE}px`)
  })
})

describe('ChatComposerFrame 发送区', () => {
  it('Enter 按快捷键提交，Shift+Enter 交给换行', async () => {
    const wrapper = mountFrame()

    await wrapper.find('textarea').trigger('keydown', { key: 'Enter' })
    expect(wrapper.emitted('submit')).toHaveLength(1)

    await wrapper.find('textarea').trigger('keydown', { key: 'Enter', shiftKey: true })
    expect(wrapper.emitted('submit')).toHaveLength(1)
  })

  it('补全浮层取走的按键不再触发提交', async () => {
    const wrapper = mountFrame({ interceptKeydown: () => true })

    await wrapper.find('textarea').trigger('keydown', { key: 'Enter' })

    expect(wrapper.emitted('submit')).toBeUndefined()
  })

  it('快捷键菜单由调用方持有状态，组件只负责呈现与回传', async () => {
    const wrapper = mountFrame({ sendMenuOpen: false })

    await wrapper.find('[data-test="send-shortcut-toggle"]').trigger('click')
    expect(wrapper.emitted('update:sendMenuOpen')?.[0]).toEqual([true])

    await wrapper.setProps({ sendMenuOpen: true })
    await wrapper.find('[data-test="shortcut-ctrl-enter"]').trigger('click')
    expect(wrapper.emitted('set-shortcut')?.[0]).toEqual(['ctrl-enter'])
  })

  it('纯输入界面可关掉快捷键菜单，只留主按钮', () => {
    const wrapper = mountFrame({ showShortcutMenu: false, sendLabel: '创建并开始对话' })

    expect(wrapper.find('[data-test="send-shortcut-toggle"]').exists()).toBe(false)
    expect(wrapper.find('[data-test="composer-send-btn"]').text()).toBe('创建并开始对话')
  })

  it('canSend 关掉时主按钮禁用（运行中的停止态由调用方给 canSend）', () => {
    const wrapper = mountFrame({ canSend: false, running: true, sendLabel: '停止' })

    expect(wrapper.find('[data-test="composer-send-btn"]').attributes('disabled')).toBeDefined()
    expect(wrapper.find('.composer-action').classes()).toContain('stop-button')
  })
})
