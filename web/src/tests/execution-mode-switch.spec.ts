import { describe, expect, it } from 'vitest'
import { mount } from '@vue/test-utils'
import ExecutionModeSwitch from '../features/chat/composer/ExecutionModeSwitch.vue'

describe('ExecutionModeSwitch', () => {
  it('renders Build and Plan buttons and emits mode changes', async () => {
    const wrapper = mount(ExecutionModeSwitch, {
      props: { modelValue: 'build' },
    })

    expect(wrapper.get('[data-test="exec-mode-build"]').classes()).toContain('is-active')
    expect(wrapper.get('[data-test="exec-mode-plan"]').classes()).not.toContain('is-active')

    await wrapper.get('[data-test="exec-mode-plan"]').trigger('click')
    expect(wrapper.emitted('update:modelValue')).toEqual([['plan']])
  })

  it('ignores clicks when disabled', async () => {
    const wrapper = mount(ExecutionModeSwitch, {
      props: { modelValue: 'plan', disabled: true },
    })

    await wrapper.get('[data-test="exec-mode-build"]').trigger('click')
    expect(wrapper.emitted('update:modelValue')).toBeUndefined()
  })
})
