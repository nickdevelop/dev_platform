// Unit tests for ProjectSessionItem: two-row layout, compact agent logo with brand color,
// model tag, formatted time, delete action and keyboard accessibility.
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import ProjectSessionItem from '../features/projects/ProjectSessionItem.vue'
import { useAgentsStore } from '../stores/agents'
import { useSessionsStore } from '../stores/sessions'
import { backendFixtures } from './backend-fixtures'
import type { AgentSession } from '../api/sessions'

function mockSession(overrides: Partial<AgentSession> = {}): AgentSession {
  return {
    id: 'ses-1',
    projectId: 1,
    backend: 'opencode-v2',
    instanceId: 'inst-1',
    nativeSessionId: 'native-1',
    title: 'Test Session',
    status: 'active',
    turn: 'idle',
    capabilities: {
      streaming: false,
      sessionDiscovery: false,
      sessionContinue: false,
      stop: false,
      interrupt: false,
      modelSelection: false,
      toolCallEvents: false,
      toolConfirmation: false,
      sessionHistory: false,
      rawEvents: false,
    },
    createdAt: '2026-10-24T10:00:00Z',
    updatedAt: '2026-10-24T10:00:00Z',
    ...overrides,
  }
}

describe('ProjectSessionItem', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    const agentsStore = useAgentsStore()
    agentsStore.backends = [
      ...backendFixtures(),
      {
        backend: 'deepseek',
        capabilities: {
          streaming: true,
          sessionDiscovery: false,
          sessionContinue: false,
          stop: true,
          interrupt: false,
          modelSelection: true,
          toolCallEvents: true,
          toolConfirmation: false,
          sessionHistory: false,
          rawEvents: false,
        },
        enabled: true,
        label: 'DeepSeek',
        shortName: 'DS',
        order: 3,
        color: '#1E40AF',
      },
    ]
  })

  it('renders Row 1 with the agent icon and session title', () => {
    const session = mockSession({ backend: 'opencode-v2', title: 'Feature Login' })
    const wrapper = mount(ProjectSessionItem, {
      props: { session },
    })

    const topRow = wrapper.find('.session-row-top')
    expect(topRow.exists()).toBe(true)

    // The official OpenCode logo replaces the short name.
    const logo = topRow.find('.agent-logo')
    expect(logo.find('img').attributes('src')).toBe('/api/agent-backends/opencode-v2/icon')
    expect(logo.text()).toBe('')

    // Title
    expect(topRow.find('.title').text()).toBe('Feature Login')
    expect(wrapper.find('[data-test="running-indicator"]').exists()).toBe(false)
  })

  it('falls back to the DS chip for DeepSeek when it declares no logo', () => {
    const dsWrapper = mount(ProjectSessionItem, {
      props: { session: mockSession({ backend: 'deepseek' }) },
    })
    expect(dsWrapper.find('.agent-logo img').exists()).toBe(false)
    expect(dsWrapper.find('.agent-logo').text()).toBe('DS')
    expect(dsWrapper.find('.agent-logo').attributes('style')).toContain('--logo-base: #1E40AF')
  })

  it('shows the PI icon for Pi Agent and the short name when the logo fails to load', async () => {
    const piWrapper = mount(ProjectSessionItem, {
      props: { session: mockSession({ backend: 'pi' }) },
    })
    expect(piWrapper.find('.agent-logo img').attributes('src')).toBe('/api/agent-backends/pi/icon')

    await piWrapper.find('.agent-logo img').trigger('error')
    expect(piWrapper.find('.agent-logo img').exists()).toBe(false)
    expect(piWrapper.find('.agent-logo').text()).toBe('PI')
    expect(piWrapper.find('.agent-logo').attributes('style')).toContain('--logo-base: #F97316')
  })

  it('falls back to untitledLabel when session title is empty', () => {
    const wrapper = mount(ProjectSessionItem, {
      props: { session: mockSession({ title: '' }) },
    })
    expect(wrapper.find('.title').text()).toBe('未命名会话')
  })

  it('strips line breaks from session title in text, title tooltip and aria-label', () => {
    const wrapper = mount(ProjectSessionItem, {
      props: { session: mockSession({ title: '\n第一行\r\n第二行\n第三行\r\n' }) },
    })
    expect(wrapper.find('.title').text()).toBe('第一行 第二行 第三行')
    expect(wrapper.find('.title').attributes('title')).toBe('第一行 第二行 第三行')
    expect(wrapper.find('.session-open').attributes('aria-label')).toBe('第一行 第二行 第三行')

    const whitespaceOnly = mount(ProjectSessionItem, {
      props: { session: mockSession({ title: '\r\n  \n' }) },
    })
    expect(whitespaceOnly.find('.title').text()).toBe('未命名会话')
    expect(whitespaceOnly.find('.title').attributes('title')).toBe('未命名会话')
    expect(whitespaceOnly.find('.session-open').attributes('aria-label')).toBe('未命名会话')
  })

  it('shows running indicator when session turn is running', () => {
    const wrapper = mount(ProjectSessionItem, {
      props: { session: mockSession({ turn: 'running' }) },
    })
    expect(wrapper.find('[data-test="running-indicator"]').exists()).toBe(true)
  })

  it('shows running indicator when store sessionTurns becomes running', async () => {
    const sessionsStore = useSessionsStore()
    const session = mockSession({ id: 'ses-dynamic', turn: 'idle' })
    const wrapper = mount(ProjectSessionItem, {
      props: { session },
    })
    expect(wrapper.find('[data-test="running-indicator"]').exists()).toBe(false)

    sessionsStore.setTurn('ses-dynamic', 'running')
    await wrapper.vm.$nextTick()
    expect(wrapper.find('[data-test="running-indicator"]').exists()).toBe(true)

    sessionsStore.setTurn('ses-dynamic', 'idle')
    await wrapper.vm.$nextTick()
    expect(wrapper.find('[data-test="running-indicator"]').exists()).toBe(false)
  })

  it('renders Row 2 with model tag, time and delete button', () => {
    const today = new Date()
    today.setHours(15, 45, 30, 0)
    const session = mockSession({
      model: 'anthropic/claude-3-5-sonnet',
      updatedAt: today.toISOString(),
    })
    const wrapper = mount(ProjectSessionItem, {
      props: { session },
    })

    const bottomRow = wrapper.find('.session-row-bottom')
    expect(bottomRow.exists()).toBe(true)

    // Model tag extracts model label on the left
    const bottomLeft = bottomRow.find('.session-bottom-left')
    const modelTag = bottomLeft.find('[data-test="session-model"]')
    expect(modelTag.exists()).toBe(true)
    expect(modelTag.text()).toBe('claude-3-5-sonnet')
    expect(modelTag.attributes('title')).toBe('anthropic/claude-3-5-sonnet')

    // Time tag is right-aligned in session-bottom-right alongside delete button
    const bottomRight = bottomRow.find('.session-bottom-right')
    expect(bottomRight.find('.session-time').text()).toBe('15:45:30')

    // Delete button exists in bottom-right reserving action space
    expect(bottomRight.find('[data-test="delete-session-btn"]').exists()).toBe(true)
  })

  it('formats past dates as YYYY-MM-DD on time tag', () => {
    const past = new Date(Date.now() - 3 * 24 * 3600 * 1000)
    const wrapper = mount(ProjectSessionItem, {
      props: { session: mockSession({ updatedAt: past.toISOString() }) },
    })
    expect(wrapper.find('.session-time').text()).toMatch(/^\d{4}-\d{2}-\d{2}$/)
  })

  it('emits select when clicking the session or pressing Enter', async () => {
    const wrapper = mount(ProjectSessionItem, {
      props: { session: mockSession({ id: 'ses-42' }) },
    })

    await wrapper.find('.session-open').trigger('click')
    expect(wrapper.emitted('select')).toEqual([['ses-42']])

    await wrapper.find('.session-open').trigger('keydown.enter')
    expect(wrapper.emitted('select')).toEqual([['ses-42'], ['ses-42']])
  })

  it('emits delete when clicking delete button without bubbling select', async () => {
    const wrapper = mount(ProjectSessionItem, {
      props: { session: mockSession({ id: 'ses-42' }) },
    })

    const deleteBtn = wrapper.find('[data-test="delete-session-btn"]')
    await deleteBtn.trigger('click')

    expect(wrapper.emitted('delete')).toEqual([['ses-42']])
    expect(wrapper.emitted('select')).toBeUndefined()
  })

  it('applies selected styles when isSelected is true', () => {
    const wrapper = mount(ProjectSessionItem, {
      props: { session: mockSession(), isSelected: true },
    })
    expect(wrapper.find('.session-open').classes()).toContain('border-platform-primary')
  })

  it('renders BOT badge when session source is bot', () => {
    const wrapper = mount(ProjectSessionItem, {
      props: { session: mockSession({ source: 'bot', botChannelId: 7 }) },
    })
    const badge = wrapper.find('[data-test="session-bot-badge"]')
    expect(badge.exists()).toBe(true)
    expect(badge.text()).toBe('BOT')
  })

  it('uses two-line title clamp and compact horizontal padding', () => {
    const wrapper = mount(ProjectSessionItem, {
      props: { session: mockSession({ title: 'A very long session title that wraps onto two lines' }) },
    })
    expect(wrapper.find('.session-open').classes()).toContain('px-1')
    expect(wrapper.find('.title').classes()).toContain('line-clamp-2')
  })

  it('renders recent variant with project name instead of model tag and preserves time and delete button', () => {
    const today = new Date()
    today.setHours(9, 12, 34, 0)
    const wrapper = mount(ProjectSessionItem, {
      props: {
        session: mockSession({ model: 'anthropic/claude-3-5-sonnet', updatedAt: today.toISOString() }),
        variant: 'recent',
        projectName: 'dev_platform',
        worktreeLabel: 'feat/demo',
      },
    })

    const bottomLeft = wrapper.find('.session-bottom-left')
    const projectTag = bottomLeft.find('[data-test="session-project"]')
    expect(projectTag.exists()).toBe(true)
    expect(projectTag.text()).toBe('dev_platform')
    expect(bottomLeft.find('[data-test="session-model"]').exists()).toBe(false)
    expect(bottomLeft.find('[data-test="session-worktree"]').exists()).toBe(false)

    const bottomRight = wrapper.find('.session-bottom-right')
    expect(bottomRight.find('.session-time').text()).toBe('09:12:34')
    expect(bottomRight.find('[data-test="delete-session-btn"]').exists()).toBe(true)
  })
})
