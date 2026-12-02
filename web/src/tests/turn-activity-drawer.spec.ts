import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import TurnActivityDrawer from '../features/chat/rendering/TurnActivityDrawer.vue'
import { installTestCSRF } from './csrf-fixture'

installTestCSRF()

describe('TurnActivityDrawer', () => {
  beforeEach(() => {
    vi.stubGlobal('fetch', async (url: string) => {
      if (url.includes('/turns/activity')) {
        return {
          ok: true,
          status: 200,
          json: async () => ({
            turnId: 't-1',
            phase: 'ended',
            outcome: 'completed',
            durationMs: 1400,
            source: 'live',
            changes: {
              sessionId: 's1',
              turnId: 't-1',
              isGit: true,
              files: [
                { path: 'src/app.go', status: 'modified', additions: 5, deletions: 2, touchedInTurn: true },
              ],
              totalAdditions: 5,
              totalDeletions: 2,
            },
            steps: [
              {
                id: 'st-1',
                kind: 'tool',
                action: 'read',
                toolName: 'read',
                target: 'src/app.go',
                status: 'done',
                durationMs: 25,
                outputPreview: 'package main',
              },
            ],
          }),
        } as Response
      }
      return { ok: true, status: 200, json: async () => ({}) } as Response
    })
  })

  it('loads turn activity and emits open-diff when a changed file is clicked', async () => {
    const wrapper = mount(TurnActivityDrawer, {
      props: {
        visible: true,
        projectId: 1,
        sessionId: 's1',
        turnId: 't-1',
        running: false,
      },
      global: {
        stubs: {
          ElDrawer: {
            props: ['modelValue', 'title'],
            template: '<div v-if="modelValue" data-test="stub-drawer"><slot /></div>',
          },
        },
      },
    })

    await flushPromises()

    expect(wrapper.find('[data-test="activity-step-0"]').text()).toContain('src/app.go')
    const changeBtn = wrapper.find('[data-test="drawer-turn-changes"] button')
    expect(changeBtn.exists()).toBe(true)
    await changeBtn.trigger('click')
    expect(wrapper.emitted('open-diff')).toEqual([['src/app.go']])
  })

  it('fetches turn activity strictly once when opened from closed state', async () => {
    const fetchSpy = vi.fn(async () => ({
      ok: true,
      status: 200,
      json: async () => ({
        turnId: 't-1',
        phase: 'ended',
        durationMs: 100,
        source: 'live',
        steps: [],
      }),
    }) as unknown as Response)
    vi.stubGlobal('fetch', fetchSpy)

    const wrapper = mount(TurnActivityDrawer, {
      props: {
        visible: false,
        projectId: 1,
        sessionId: 's1',
        turnId: 't-1',
        running: false,
      },
      global: {
        stubs: {
          ElDrawer: {
            props: ['modelValue', 'title'],
            template: '<div v-if="modelValue" data-test="stub-drawer"><slot /></div>',
          },
        },
      },
    })

    await flushPromises()
    expect(fetchSpy).toHaveBeenCalledTimes(0)

    await wrapper.setProps({ visible: true })
    await flushPromises()
    expect(fetchSpy).toHaveBeenCalledTimes(1)
  })

  it('tolerates null changes.files and null steps in activity payload', async () => {
    vi.stubGlobal('fetch', async (url: string) => {
      if (url.includes('/turns/activity')) {
        return {
          ok: true,
          status: 200,
          json: async () => ({
            turnId: 't-empty',
            phase: 'ended',
            durationMs: 0,
            source: 'live',
            changes: { sessionId: 's1', turnId: 't-empty', isGit: true, files: null, totalAdditions: 0, totalDeletions: 0 },
            steps: null,
          }),
        } as Response
      }
      return { ok: true, status: 200, json: async () => ({}) } as Response
    })

    const wrapper = mount(TurnActivityDrawer, {
      props: { visible: true, projectId: 1, sessionId: 's1', turnId: 't-empty', running: false },
      global: {
        stubs: {
          ElDrawer: {
            props: ['modelValue', 'title'],
            template: '<div v-if="modelValue" data-test="stub-drawer"><slot /></div>',
          },
        },
      },
    })

    await flushPromises()
    expect(wrapper.find('.activity-empty').exists()).toBe(true)
    expect(wrapper.find('[data-test="drawer-turn-changes"]').exists()).toBe(false)
  })
})
