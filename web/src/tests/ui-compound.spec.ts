import { mount } from '@vue/test-utils'
import { describe, expect, it } from 'vitest'
import {
  UiDialog,
  UiFormDialog,
  UiConfirmDialog,
} from '../shared/ui/compound'

describe('UiDialog', () => {
  it('renders title and closes on Esc key', async () => {
    const wrapper = mount(UiDialog, {
      props: { title: '测试弹窗' },
      slots: { default: '<p>弹窗内容</p>' },
      attachTo: document.body,
    })
    expect(wrapper.text()).toContain('测试弹窗')
    expect(wrapper.text()).toContain('弹窗内容')

    await wrapper.trigger('keydown', { key: 'Escape' })
    expect(wrapper.emitted('close')).toHaveLength(1)
    wrapper.unmount()
  })
})

describe('UiFormDialog', () => {
  it('renders buttons, error and handles submit and close', async () => {
    const wrapper = mount(UiFormDialog, {
      props: {
        title: '新建项目',
        confirmLabel: '立即创建',
        cancelLabel: '放弃',
        error: '路径不存在',
      },
      slots: { default: '<input id="test-input" />' },
      attachTo: document.body,
    })
    expect(wrapper.text()).toContain('新建项目')
    expect(wrapper.text()).toContain('路径不存在')
    expect(wrapper.text()).toContain('立即创建')
    expect(wrapper.text()).toContain('放弃')

    const confirmBtn = wrapper.find('[data-test="dialog-confirm-btn"]')
    await confirmBtn.trigger('click')
    expect(wrapper.emitted('submit')).toHaveLength(1)

    const cancelBtn = wrapper.find('[data-test="dialog-cancel-btn"]')
    await cancelBtn.trigger('click')
    expect(wrapper.emitted('close')).toHaveLength(1)
    wrapper.unmount()
  })
})

describe('UiConfirmDialog', () => {
  it('renders message, detail and emits confirm/cancel', async () => {
    const wrapper = mount(UiConfirmDialog, {
      props: {
        title: '删除任务',
        message: '确定要删除任务「示例」吗？',
        detail: '删除后无法恢复。',
        confirmLabel: '删除',
      },
      attachTo: document.body,
    })
    expect(wrapper.text()).toContain('删除任务')
    expect(wrapper.text()).toContain('确定要删除任务「示例」吗？')
    expect(wrapper.text()).toContain('删除后无法恢复。')

    await wrapper.find('[data-test="confirm-accept-btn"]').trigger('click')
    expect(wrapper.emitted('confirm')).toHaveLength(1)

    await wrapper.find('[data-test="confirm-cancel-btn"]').trigger('click')
    expect(wrapper.emitted('close')).toHaveLength(1)
    wrapper.unmount()
  })

  it('shows an error and blocks closing while loading', async () => {
    const wrapper = mount(UiConfirmDialog, {
      props: {
        title: '删除角色',
        message: '确定要删除吗？',
        error: '删除角色失败',
        loading: true,
      },
      attachTo: document.body,
    })
    expect(wrapper.text()).toContain('删除角色失败')

    await wrapper.find('[data-test="confirm-cancel-btn"]').trigger('click')
    await wrapper.find('[data-test="confirm-accept-btn"]').trigger('click')
    await wrapper.trigger('keydown', { key: 'Escape' })
    expect(wrapper.emitted('close')).toBeUndefined()
    expect(wrapper.emitted('confirm')).toBeUndefined()
    wrapper.unmount()
  })
})
