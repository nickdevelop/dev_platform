// Agent-produced files that live outside the project/worktree (a `/tmp` artifact, an
// agent scratch dir) reach the preview panel as server-absolute paths. The leading
// slash is the only thing that tells the backend to leave the project root, so the
// whole chain — dock tab identity, content request and iframe preview URL — has to
// carry it. Losing it used to turn `/root/.agent/…/demo.html` into
// `root/.agent/…/demo.html`, which the backend resolved against the project root and
// answered with a 404.
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { nextTick } from 'vue'
import { buildFileTabKey, useWorkspaceDockStore } from '../stores/workspaceDock'
import { getPreviewFileUrl } from '../api/files'
import * as filesApi from '../api/files'
import { getDirectory, resolveRelativePath } from '../shared/utils/markdownPath'
import { isAbsoluteWorkspacePath, normalizeWorkspacePath } from '../shared/utils/workspacePath'
import FileViewer from '../features/files/FileViewer.vue'
import CodeView from '../features/files/CodeView.vue'
import MarkdownArtifactView from '../features/files/MarkdownArtifactView.vue'
import WorkspaceDockPanel from '../features/workspace/WorkspaceDockPanel.vue'

const EXTERNAL = '/root/.gemini/antigravity-cli/brain/0860/scratch/org-forms-redesign-demo.html'

describe('workspacePath normalisation', () => {
  it('keeps the leading slash that marks a server-absolute path', () => {
    expect(normalizeWorkspacePath(EXTERNAL)).toBe(EXTERNAL)
    expect(normalizeWorkspacePath('//tmp//agent_runs//demo.py')).toBe('/tmp/agent_runs/demo.py')
    expect(normalizeWorkspacePath('/tmp/agent_runs/demo.py')).toBe('/tmp/agent_runs/demo.py')
    expect(normalizeWorkspacePath('src//App.vue')).toBe('src/App.vue')
    expect(normalizeWorkspacePath('src/App.vue')).toBe('src/App.vue')
    expect(normalizeWorkspacePath('C:\\work\\demo.html')).toBe('C:/work/demo.html')
  })

  it('recognises absolute paths in both POSIX and Windows shapes', () => {
    expect(isAbsoluteWorkspacePath('/tmp/a.py')).toBe(true)
    expect(isAbsoluteWorkspacePath('C:/work/a.html')).toBe(true)
    expect(isAbsoluteWorkspacePath('src/App.vue')).toBe(false)
    expect(isAbsoluteWorkspacePath('./src/App.vue')).toBe(false)
  })
})

describe('relative link resolution inside external documents', () => {
  it('keeps an absolute base directory absolute', () => {
    expect(getDirectory('/root/.agent/brain/scratch/demo.md')).toBe('/root/.agent/brain/scratch')
    expect(resolveRelativePath('/root/.agent/brain/scratch', './shot.png')).toBe('/root/.agent/brain/scratch/shot.png')
    expect(resolveRelativePath('/root/.agent/brain/scratch', '../assets/shot.png')).toBe('/root/.agent/brain/assets/shot.png')
  })

  it('keeps the workspace-relative contract for project files', () => {
    expect(resolveRelativePath('docs/guide', '/absolute/path.png')).toBe('absolute/path.png')
    expect(resolveRelativePath('docs/guide', './intro.md')).toBe('docs/guide/intro.md')
  })
})

describe('workspaceDock external tabs', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    localStorage.clear()
  })

  it('flags tabs opened from a server-absolute path as external', () => {
    const dock = useWorkspaceDockStore()
    dock.setSessionScope(1, 0)

    const external = dock.openFile({ projectId: 1, worktreeId: 0, path: EXTERNAL })
    expect(external.path).toBe(EXTERNAL)
    expect(external.external).toBe(true)
    expect(external.name).toBe('org-forms-redesign-demo.html')

    const inside = dock.openFile({ projectId: 1, worktreeId: 0, path: 'src/App.vue' })
    expect(inside.external).toBe(false)
  })

  it('does not collide an external path with the same-named workspace-relative one', () => {
    expect(buildFileTabKey(1, 0, '/tmp/demo.py')).not.toBe(buildFileTabKey(1, 0, 'tmp/demo.py'))

    const dock = useWorkspaceDockStore()
    dock.setSessionScope(1, 0)
    dock.openFile({ projectId: 1, worktreeId: 0, path: '/tmp/demo.py' })
    dock.openFile({ projectId: 1, worktreeId: 0, path: 'tmp/demo.py' })
    expect(dock.openTabs.length).toBe(2)
  })

  it('re-uses one tab when the same external file is opened twice with different separators', () => {
    const dock = useWorkspaceDockStore()
    dock.setSessionScope(1, 0)
    dock.openFile({ projectId: 1, worktreeId: 0, path: EXTERNAL })
    const second = dock.openFile({ projectId: 1, worktreeId: 0, path: `//${EXTERNAL.slice(1)}` })
    expect(dock.openTabs.length).toBe(1)
    expect(second.path).toBe(EXTERNAL)
  })
})

describe('preview URL for external files', () => {
  it('keeps workspace-relative paths as they are', () => {
    expect(getPreviewFileUrl(42, 'tk', 'docs/page.html')).toBe('/api/projects/42/files/preview/tk/docs/page.html')
  })

  it('percent-encodes the leading slash of a server-absolute path', () => {
    // The slash has to survive: a bare `//` would be merged away by a reverse proxy
    // that collapses duplicate slashes, and the backend needs the slash to tell an
    // external path from a project-relative one.
    expect(getPreviewFileUrl(42, 'tk', EXTERNAL)).toBe(
      `/api/projects/42/files/preview/tk/%2F${EXTERNAL.slice(1)}`,
    )
  })
})

describe('FileViewer with a workspace-external file', () => {
  beforeEach(() => {
    vi.restoreAllMocks()
  })

  it('requests the absolute path instead of a project-relative one', async () => {
    const contentSpy = vi.spyOn(filesApi, 'getFileContent').mockResolvedValue({
      path: EXTERNAL,
      size: 12,
      lines: 1,
      mimeType: 'text/html',
      isBinary: false,
      content: '<h1>demo</h1>',
    })

    const wrapper = mount(FileViewer, {
      props: { projectId: 1, activePath: EXTERNAL, hideTabs: true },
    })
    await flushPromises()

    expect(contentSpy).toHaveBeenCalledWith(1, EXTERNAL, undefined)
    expect(wrapper.findComponent(CodeView).exists()).toBe(true)
  })

  it('renders it read-only with an explanation', async () => {
    vi.spyOn(filesApi, 'getFileContent').mockResolvedValue({
      path: EXTERNAL,
      size: 12,
      lines: 1,
      mimeType: 'text/html',
      isBinary: false,
      content: '<h1>demo</h1>',
    })

    const wrapper = mount(FileViewer, {
      props: { projectId: 1, activePath: EXTERNAL, hideTabs: true },
    })
    await vi.waitFor(() => expect(wrapper.findComponent(CodeView).exists()).toBe(true))

    expect(wrapper.findComponent(CodeView).props('editable')).toBe(false)
    expect(wrapper.findComponent(CodeView).props('readonlyReason')).toBe('工作区之外的文件，仅供查看')
  })

  it('still allows editing a workspace file', async () => {
    vi.spyOn(filesApi, 'getFileContent').mockResolvedValue({
      path: 'docs/page.html',
      size: 12,
      lines: 1,
      mimeType: 'text/html',
      isBinary: false,
      content: '<h1>demo</h1>',
    })

    const wrapper = mount(FileViewer, {
      props: { projectId: 1, activePath: 'docs/page.html', hideTabs: true },
    })
    await vi.waitFor(() => expect(wrapper.findComponent(CodeView).exists()).toBe(true))

    expect(wrapper.findComponent(CodeView).props('editable')).toBe(true)
    expect(wrapper.findComponent(CodeView).props('readonlyReason')).toBe('')
  })
})

describe('file anchors inside a markdown preview', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
  })

  it('keeps a file:// anchor as a workspace-external absolute path', async () => {
    const wrapper = mount(MarkdownArtifactView, {
      props: {
        projectId: 1,
        filePath: '/root/.agent/brain/scratch/notes.md',
        content: '产物：[demo](file:///tmp/agent_runs/demo.py#L10)',
      },
    })
    await flushPromises()

    const previewBtn = wrapper.findAll('.mode-btn').find((btn) => btn.text().includes('预览'))
    await previewBtn?.trigger('click')
    await flushPromises()

    const link = wrapper.find('[data-test="markdown-preview"] a')
    expect(link.exists()).toBe(true)
    await link.trigger('click')

    expect(wrapper.emitted('open-file')?.[0]).toEqual(['/tmp/agent_runs/demo.py'])
  })
})

describe('external marker in the dock tab strip', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    localStorage.clear()
  })

  it('flags only the workspace-external tab', async () => {
    const dock = useWorkspaceDockStore()
    dock.setSessionScope(1, 0)
    dock.openFile({ projectId: 1, worktreeId: 0, path: EXTERNAL })
    dock.openFile({ projectId: 1, worktreeId: 0, path: 'src/App.vue' })

    const wrapper = mount(WorkspaceDockPanel, {
      global: { stubs: { FileSidebar: true, FileViewer: true, QuickFileSearchDialog: true } },
    })
    await nextTick()

    const badges = wrapper.findAll('[data-test="tab-external-badge"]')
    expect(badges).toHaveLength(1)
    expect(badges[0].text()).toBe('外部')
    // The full server path stays reachable from the tab tooltip.
    const tabs = wrapper.findAll('[data-test="tab-file"]')
    expect(tabs[0].attributes('title')).toBe(EXTERNAL)
  })
})
