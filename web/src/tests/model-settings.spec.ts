// Tests for the model settings section: it renders services/models, fetches
// candidate models from a service, and runs a model test.
import { afterEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createMemoryHistory, createRouter } from 'vue-router'
import ModelServiceView from '../features/models/ModelServiceView.vue'
import { useAuthStore } from '../stores/auth'
import { installTestCSRF, testCSRFToken } from './csrf-fixture'
import { pickOption } from './helpers/elSelect'

type Call = { method: string; path: string; body: any; headers: Record<string, string> }

const services = {
  services: [
    {
      id: 1,
      name: 'Local',
      baseUrl: 'http://localhost:11434/v1',
      hasKey: false,
      secretRef: '',
      enabled: true,
      models: [
        {
          id: 10,
          serviceId: 1,
          modelId: 'llama3',
          name: 'Llama 3',
          modelType: 'llm',
          supportsText: true,
          supportsImage: false,
          supportsTools: true,
          contextTokens: 8192,
          outputTokens: 2048,
          dimensions: 0,
          enabled: true,
          usable: true,
        },
        {
          id: 11,
          serviceId: 1,
          modelId: 'bge-m3',
          name: 'BGE M3',
          modelType: 'embedding',
          supportsText: false,
          supportsImage: false,
          supportsTools: false,
          contextTokens: 8192,
          outputTokens: 0,
          dimensions: 1024,
          enabled: true,
          usable: true,
        },
      ],
    },
  ],
}

function stubFetch(extra: Record<string, unknown> = {}) {
  const calls: Call[] = []
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const path = String(input).replace('/api', '')
      const method = init?.method ?? 'GET'
      const body = init?.body ? JSON.parse(String(init.body)) : undefined
      const headers = (init?.headers ?? {}) as Record<string, string>
      calls.push({ method, path, body, headers })
      const key = `${method} ${path}`
      if (key in extra) return { status: 200, json: async () => extra[key] } as Response
      if (key === 'GET /model-services') return { status: 200, json: async () => services } as Response
      return { status: 200, json: async () => ({}) } as Response
    }),
  )
  return calls
}

async function mountView() {
  const pinia = createPinia()
  setActivePinia(pinia)
  useAuthStore().$patch({ authenticated: true })
  installTestCSRF()
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/models', name: 'models', component: ModelServiceView },
      { path: '/models/:serviceId', name: 'models-service', component: ModelServiceView },
    ],
  })
  await router.push('/models/1')
  await router.isReady()
  const wrapper = mount(ModelServiceView, { global: { plugins: [pinia, router] } })
  await flushPromises()
  return wrapper
}

afterEach(() => {
  vi.unstubAllGlobals()
})

// el-message-box 挂在 body 上，不自动卸载会串到下一个用例。
enableAutoUnmount(afterEach)

describe('ModelSettings', () => {
  it('renders services and their models', async () => {
    stubFetch()
    const wrapper = await mountView()
    expect(wrapper.text()).toContain('Local')
    expect(wrapper.text()).toContain('Llama 3')
  })

  it('fetches candidate models and adds a selected one', async () => {
    const calls = stubFetch({ 'POST /model-services/fetch-models': { models: [{ id: 'new-model' }] } })
    const wrapper = await mountView()

    await wrapper.find('[data-fetch-models="1"]').trigger('click')
    await flushPromises()
    // The probe is a POST: it must carry the CSRF header, which is what the
    // user-visible 403 invalid_csrf_token used to be about.
    const probe = calls.find((c) => c.method === 'POST' && c.path === '/model-services/fetch-models')
    expect(probe?.headers['X-CSRF-Token']).toBe(testCSRFToken)
    const candidate = wrapper.find('[data-candidate="new-model"] input')
    expect(candidate.exists()).toBe(true)
    await candidate.setValue(true)

    await wrapper.find('[data-add-selected="1"]').trigger('click')
    await flushPromises()
    const add = calls.find((c) => c.method === 'POST' && c.path === '/model-services/1/models')
    expect(add?.body).toMatchObject({ modelId: 'new-model', enabled: true })
  })

  it('tests a model with the saved service config', async () => {
    const calls = stubFetch({ 'POST /models/test': { modelId: 'llama3', latencyMs: 5 } })
    const wrapper = await mountView()

    await wrapper.find('[data-test-model="10"]').trigger('click')
    await flushPromises()
    const probe = calls.find((c) => c.method === 'POST' && c.path === '/models/test')
    expect(probe).toBeDefined()
    expect(probe?.headers['X-CSRF-Token']).toBe(testCSRFToken)
    expect(wrapper.text()).toContain('正常')
  })

  it('tests an embedding model and reports dimensions', async () => {
    const calls = stubFetch({ 'POST /models/test': { modelId: 'bge-m3', latencyMs: 7, dimensions: 1024 } })
    const wrapper = await mountView()

    await wrapper.find('[data-test-model="11"]').trigger('click')
    await flushPromises()
    const probe = calls.find((c) => c.method === 'POST' && c.path === '/models/test')
    expect(probe?.body).toMatchObject({ modelId: 'bge-m3', modelType: 'embedding', dimensions: 1024 })
    expect(wrapper.text()).toContain('1024 维')
  })

  it('manually adds an embedding model and filters by model type', async () => {
    const calls = stubFetch()
    const wrapper = await mountView()

    await wrapper.find('[data-test="btn-add-model-1"]').trigger('click')
    await flushPromises()
    const embedOption = wrapper
      .findAll('[data-test="segment-model-type"] .el-segmented__item')
      .find((el) => el.text().includes('Embedding'))
    expect(embedOption).toBeDefined()
    await embedOption!.find('input').setValue(true)
    await flushPromises()
    await wrapper.find('[data-test="input-model-id"]').setValue('text-embedding-local')
    await wrapper.find('[data-test="input-model-name"]').setValue('Local Embed')
    const dimInput = wrapper.find('[data-test="input-model-dimensions"] input')
    await dimInput.setValue('768')
    await dimInput.trigger('change')

    await wrapper.find('[data-test="btn-save-model"]').trigger('click')
    await flushPromises()

    const add = calls.find((c) => c.method === 'POST' && c.path === '/model-services/1/models')
    expect(add?.body).toMatchObject({
      modelId: 'text-embedding-local',
      name: 'Local Embed',
      modelType: 'embedding',
      supportsText: false,
      dimensions: 768,
    })

    await pickOption(wrapper, 'model-type-filter', 'embedding')
    expect(wrapper.find('[data-test="model-table"]').text()).toContain('BGE M3')
    expect(wrapper.find('[data-test="model-table"]').text()).not.toContain('Llama 3')
  })

  it('auto-detects embedding candidates and preserves type on add', async () => {
    const calls = stubFetch({
      'POST /model-services/fetch-models': { models: [{ id: 'bge-large-zh' }] },
    })
    const wrapper = await mountView()

    await wrapper.find('[data-fetch-models="1"]').trigger('click')
    await flushPromises()
    expect(wrapper.find('[data-candidate-type="bge-large-zh"]').text()).toContain('Embedding')

    await wrapper.find('[data-candidate="bge-large-zh"] input').setValue(true)
    await wrapper.find('[data-add-selected="1"]').trigger('click')
    await flushPromises()

    const add = calls.find((c) => c.method === 'POST' && c.path === '/model-services/1/models')
    expect(add?.body).toMatchObject({
      modelId: 'bge-large-zh',
      modelType: 'embedding',
      supportsText: false,
    })
  })

  it('deletes a service only after confirming in the shared dialog', async () => {
    const calls = stubFetch()
    const wrapper = await mountView()

    const deleteBtn = wrapper.find('[data-test="btn-delete-service-1"]')
    expect(deleteBtn.exists()).toBe(true)
    await deleteBtn.trigger('click')
    // ElMessageBox 挂在 document 上，不在组件树里。
    expect(document.body.textContent).toContain('确定要删除服务「Local」吗？')
    expect(calls.some((c) => c.method === 'DELETE')).toBe(false)

    const confirm = Array.from(document.querySelectorAll<HTMLElement>('.el-message-box__btns button')).find(
      (btn) => btn.textContent?.trim() === '删除',
    )
    expect(confirm).toBeDefined()
    confirm?.click()
    await flushPromises()
    expect(calls.some((c) => c.method === 'DELETE' && c.path === '/model-services/1')).toBe(true)
  })

  it('toggles model enabled state via the inline switch', async () => {
    const calls = stubFetch()
    const wrapper = await mountView()

    const sw = wrapper.find('[data-test="switch-model-enabled-10"]')
    expect(sw.exists()).toBe(true)
    await sw.trigger('click')
    await flushPromises()

    const update = calls.find((c) => c.method === 'PUT' && c.path === '/models/10')
    expect(update?.body).toMatchObject({ enabled: false })
  })
})
