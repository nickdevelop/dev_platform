import { describe, expect, it } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import CronBuilder from '../shared/components/CronBuilder.vue'
import { pickOption, selectByTestId, selectedValue } from './helpers/elSelect'

describe('CronBuilder.vue', () => {
  it('renders default daily mode and initial expression', async () => {
    const wrapper = mount(CronBuilder, {
      props: {
        modelValue: '0 0 9 * * ? *',
      },
    })
    await flushPromises()

    expect(selectByTestId(wrapper, 'cron-mode-select').exists()).toBe(true)
    expect(selectedValue(wrapper, 'cron-mode-select')).toBe('daily')

    const input = wrapper.find('[data-test="cron-input"]')
    expect(input.exists()).toBe(true)
    expect((input.element as HTMLInputElement).value).toBe('0 0 9 * * ? *')

    const explanation = wrapper.find('[data-test="cron-explanation"]')
    expect(explanation.text()).toContain('每天 09:00:00 执行一次')

    // Verifies next 10 runs are displayed
    const runsPanel = wrapper.find('[data-test="cron-next-runs"]')
    expect(runsPanel.exists()).toBe(true)
    const runItems = runsPanel.findAll('li')
    expect(runItems.length).toBe(10)
  })

  it('generates minute interval expression and explanation', async () => {
    const wrapper = mount(CronBuilder, {
      props: {
        modelValue: '0 0 9 * * ? *',
      },
    })
    await flushPromises()

    await pickOption(wrapper, 'cron-mode-select', 'minute')

    expect(selectByTestId(wrapper, 'cron-minute-select').exists()).toBe(true)
    await pickOption(wrapper, 'cron-minute-select', 15)

    expect(wrapper.emitted('update:modelValue')?.at(-1)).toEqual(['0 0/15 * * * ? *'])
    expect(wrapper.find('[data-test="cron-explanation"]').text()).toBe('每隔 15 分钟执行一次')
  })

  it('generates hour interval expression and explanation', async () => {
    const wrapper = mount(CronBuilder, {
      props: {
        modelValue: '0 0 9 * * ? *',
      },
    })
    await flushPromises()

    await pickOption(wrapper, 'cron-mode-select', 'hour')

    expect(selectByTestId(wrapper, 'cron-hour-select').exists()).toBe(true)
    await pickOption(wrapper, 'cron-hour-select', 2)

    expect(wrapper.emitted('update:modelValue')?.at(-1)).toEqual(['0 0 0/2 * * ? *'])
    expect(wrapper.find('[data-test="cron-explanation"]').text()).toContain('每隔 2 小时的第 00 分执行一次')
  })

  it('generates workday expression and explanation', async () => {
    const wrapper = mount(CronBuilder, {
      props: {
        modelValue: '0 0 9 * * ? *',
      },
    })
    await flushPromises()

    await pickOption(wrapper, 'cron-mode-select', 'workday')

    await pickOption(wrapper, 'cron-hour-picker', 18)

    expect(wrapper.emitted('update:modelValue')?.at(-1)).toEqual(['0 0 18 * * 1-5 *'])
    expect(wrapper.find('[data-test="cron-explanation"]').text()).toContain('每周一至周五 (工作日) 18:00:00 执行')
  })

  it('generates weekly expression with multiple selected days', async () => {
    const wrapper = mount(CronBuilder, {
      props: {
        modelValue: '0 0 9 * * ? *',
      },
    })
    await flushPromises()

    await pickOption(wrapper, 'cron-mode-select', 'weekly')

    // Default weekday is [1] (Mon). Click Friday (5).
    const buttons = wrapper.findAll('.cron-controls button')
    const friBtn = buttons.find((b) => b.text().includes('周五'))
    expect(friBtn?.exists()).toBe(true)
    await friBtn?.trigger('click')
    await flushPromises()

    expect(wrapper.emitted('update:modelValue')?.at(-1)).toEqual(['0 0 9 ? * 1,5 *'])
    expect(wrapper.find('[data-test="cron-explanation"]').text()).toContain('每周 (周一、周五) 09:00:00 执行')
  })

  it('parses incoming expression and switches mode automatically', async () => {
    const wrapper = mount(CronBuilder, {
      props: {
        modelValue: '0 */30 * * * ? *',
      },
    })
    await flushPromises()

    expect(selectedValue(wrapper, 'cron-mode-select')).toBe('minute')
    expect(wrapper.find('[data-test="cron-explanation"]').text()).toBe('每隔 30 分钟执行一次')

    // Workday 5-part legacy cron: 30 8 * * 1-5
    await wrapper.setProps({ modelValue: '30 8 * * 1-5' })
    await flushPromises()
    expect(selectedValue(wrapper, 'cron-mode-select')).toBe('workday')
    expect(wrapper.find('[data-test="cron-explanation"]').text()).toBe('每周一至周五 (工作日) 08:30:00 执行')

    // Custom 7-part expression falls back to custom mode
    await wrapper.setProps({ modelValue: '5 4 3 2 1 ? 2026' })
    await flushPromises()
    expect(selectedValue(wrapper, 'cron-mode-select')).toBe('custom')
    expect(wrapper.find('[data-test="cron-explanation"]').text()).toContain('按表达式执行: 5 4 3 2 1 ? 2026')
  })

  it('shows error notice for invalid cron expressions', async () => {
    const wrapper = mount(CronBuilder, {
      props: {
        modelValue: 'invalid-cron',
      },
    })
    await flushPromises()

    expect(wrapper.find('[data-test="cron-explanation"]').text()).toContain('格式错误')
    expect(wrapper.find('[data-test="cron-next-runs"]').text()).toContain('无法产生执行时刻')
  })

  it('allows clicking individual field tabs like second, day, year', async () => {
    const wrapper = mount(CronBuilder, {
      props: {
        modelValue: '0 0 9 * * ? *',
      },
    })
    await flushPromises()

    // Switch to 'second' tab
    const tabs = wrapper.findAll('.tab-btn')
    const secondTab = tabs.find((t) => t.text() === '秒')
    expect(secondTab?.exists()).toBe(true)
    await secondTab?.trigger('click')
    await flushPromises()

    expect(wrapper.text()).toContain('每秒 (*)')
    expect(wrapper.text()).toContain('循环从')
  })
})
