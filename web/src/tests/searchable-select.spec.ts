// SearchableSelect 的契约：可搜索下拉的全部「容易漏的那几条」都收在这个组件里，
// 所以契约也只在这里测一次（四个业务下拉的等价性由 new-session-panel.spec.ts 覆盖）。
//
// 覆盖点（对应 docs/architecture/frontend-ui-system.md §五「两行下拉项」「可搜索
// 下拉」两行）：
//  - 过滤与高亮共用一条查询串，且次级说明（路径 / 描述）参与匹配；
//  - 收起态的触发器同排显示名称与灰色次级说明；`labelOnly` 时只留主标题，浮层仍是两行；
//  - 分类 chip 走 entity-chip 的分类轨（`entity-chip--<kind>`，不写 type）；
//  - 值在选项里找不到时（allow-create 现建的文本、指向已删除记录的旧值）触发器
//    退回原值字符串，不能空成一片。
import { afterEach, describe, expect, it } from 'vitest'
import { enableAutoUnmount, mount } from '@vue/test-utils'
import SearchableSelect from '../shared/components/SearchableSelect.vue'
import { optionHtml, optionLabels, typeQuery } from './helpers/elSelect'
import type { SelectOption } from '../shared/composables/useSearchableOptions'

const options: SelectOption<number>[] = [
  { value: 1, label: 'alpha', sublabel: '/srv/alpha' },
  { value: 2, label: 'beta', sublabel: '/srv/images-beta', tag: '角色', kind: 'role' },
]

function setup(modelValue: number | null = 1) {
  return mount(SearchableSelect, {
    props: { modelValue, options, noDataText: '没有匹配的选项' },
    attrs: { 'data-test': 'picker' },
  })
}

// 浮层 Teleport 到 body：不逐个卸载的话，上一个用例留下的浮层会被下一个捞到。
enableAutoUnmount(afterEach)

describe('SearchableSelect', () => {
  it('filters on the sublabel as well and highlights the hit', async () => {
    const wrapper = setup()
    // 关键词只比对 label 的库默认过滤在这里会一无所获——路径挂在次级说明上。
    await typeQuery(wrapper, 'picker', 'images')
    expect(optionLabels(wrapper, 'picker')).toEqual(['beta'])
    expect(optionHtml(wrapper, 'picker')).toContain('<span class="entity-option-hit">images</span>')

    await typeQuery(wrapper, 'picker', 'be')
    expect(optionLabels(wrapper, 'picker')).toEqual(['beta'])
  })

  it('keeps the trigger showing name plus sublabel while collapsed', () => {
    const wrapper = setup()
    expect(wrapper.text()).toContain('alpha')
    expect(wrapper.text()).toContain('/srv/alpha')
  })

  it('drops the sublabel from the trigger with labelOnly, keeps both lines in the list', async () => {
    const wrapper = mount(SearchableSelect, {
      props: { modelValue: 1, options, labelOnly: true },
      attrs: { 'data-test': 'picker' },
    })
    // 触发器只留主标题…
    expect(wrapper.text()).toContain('alpha')
    expect(wrapper.text()).not.toContain('/srv/alpha')
    // …浮层里的两行与过滤照旧（labelOnly 只管回显，不改选项本体）
    await typeQuery(wrapper, 'picker', 'images')
    expect(optionLabels(wrapper, 'picker')).toEqual(['beta'])
    expect(optionHtml(wrapper, 'picker')).toContain('entity-option-sub')
    expect(optionHtml(wrapper, 'picker')).toContain('<span class="entity-option-hit">images</span>')
  })

  it('falls back to the raw value when no option matches it', () => {
    // allow-create 现建的自由文本、或旧值指向已删除的记录。
    const wrapper = setup(99)
    expect(wrapper.text()).toContain('99')
  })

  it('renders enum chips on the category track', () => {
    const wrapper = setup()
    expect(optionHtml(wrapper, 'picker', 1)).toContain('entity-chip--role')
  })

  it('leaves nothing to pick when the query matches neither line', async () => {
    const wrapper = setup()
    await typeQuery(wrapper, 'picker', 'zzz')
    expect(optionLabels(wrapper, 'picker')).toEqual([])
  })
})
