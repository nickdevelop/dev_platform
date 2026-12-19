import { beforeEach, describe, expect, it } from 'vitest'
import { mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import UnifiedLeftNav from '../features/workspace/UnifiedLeftNav.vue'
import ProjectTree from '../features/projects/ProjectTree.vue'

describe('UnifiedLeftNav project forwarding', () => {
  beforeEach(() => {
    localStorage.clear()
    setActivePinia(createPinia())
  })

  it('forwards the project settings request from ProjectTree to the shell', () => {
    const wrapper = mount(UnifiedLeftNav, {
      props: { activeProjectId: null, activeSessionId: null, width: 248 },
      global: { stubs: { ProjectTree: true } },
    })

    wrapper.findComponent(ProjectTree).vm.$emit('open-settings', 7)

    expect(wrapper.emitted('open-project-settings')).toEqual([[7]])
  })
})
