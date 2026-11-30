// 单测里操作 el-select 的共用探针。
//
// 为什么需要它：`UiSelectMenu` 时代下拉就是一个隐藏的原生 `<select>`，用例可以
// `find('[data-test=...]').setValue('2')`；el-select 没有这个原生控件，选项又渲染在
// Teleport 到 body 的浮层里（`wrapper.find` 会先命中浮层的 DIV），所以按组件树定位、
// 用 v-model 事件代替敲键盘。
import { flushPromises, type DOMWrapper, type VueWrapper } from '@vue/test-utils'
import { ElOption, ElSelect } from 'element-plus'

/** 按 data-test 定位某个下拉。 */
export function selectByTestId(wrapper: VueWrapper, testId: string) {
  const found = wrapper
    .findAllComponents(ElSelect)
    .find((entry) => entry.attributes('data-test') === testId)
  if (!found) throw new Error(`下拉未渲染：${testId}`)
  return found
}

/** 选中一项：等价于「用户点了这一项」，走 el-select 的 v-model 事件。 */
export async function pickOption(wrapper: VueWrapper, testId: string, value: unknown) {
  await selectByTestId(wrapper, testId).vm.$emit('update:modelValue', value)
  await flushPromises()
}

/** 当前选中值。原来是原生 select 的 element.value 字符串，现在是 modelValue 本身。 */
export function selectedValue(wrapper: VueWrapper, testId: string) {
  return selectByTestId(wrapper, testId).props('modelValue')
}

/** 下拉当前可见的选项主标题（过滤后的结果就体现在这里）。 */
export function optionLabels(wrapper: VueWrapper, testId: string) {
  return selectByTestId(wrapper, testId)
    .findAllComponents(ElOption)
    .map((entry) => entry.props('label'))
}

/** 下拉触发器里的搜索框（filterable 的输入框在触发器上，不在浮层里）。 */
export function searchInput(wrapper: VueWrapper, testId: string): DOMWrapper<Element> {
  const input = selectByTestId(wrapper, testId).find('input')
  if (!input.exists()) throw new Error(`下拉没有可输入的搜索框：${testId}`)
  return input
}

/** 往某个下拉的搜索框里打字：等价于「用户输入即过滤」。 */
export async function typeQuery(wrapper: VueWrapper, testId: string, text: string) {
  await searchInput(wrapper, testId).setValue(text)
  await flushPromises()
}

/** 第 index 个选项渲染出来的 HTML（命中高亮只能从渲染结果里看）。 */
export function optionHtml(wrapper: VueWrapper, testId: string, index = 0) {
  const options = selectByTestId(wrapper, testId).findAllComponents(ElOption)
  const option = options[index]
  if (!option) throw new Error(`下拉 ${testId} 没有第 ${index} 个选项（共 ${options.length} 个）`)
  return option.element.innerHTML
}
