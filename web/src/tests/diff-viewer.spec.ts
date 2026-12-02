import { afterEach, describe, expect, it, vi } from 'vitest'
import { mount } from '@vue/test-utils'
import { ElMessage } from 'element-plus'
import DiffViewer from '../features/files/DiffViewer.vue'
import * as filesApi from '../api/files'
import type { GitFileDiffResponse } from '../features/files/types'
import { monacoTestRegistry } from './setup/monaco'

describe('DiffViewer.vue', () => {
  afterEach(() => {
    vi.restoreAllMocks()
  })

  const sampleDiff: GitFileDiffResponse = {
    path: 'src/main.ts',
    status: 'modified',
    additions: 2,
    deletions: 1,
    isBinary: false,
    originalContent: 'import { createApp } from \'vue\'\nconst port = 3000\nconst app = createApp({})\nconst x = 1\nconst y = 2\n',
    modifiedContent: 'import { createApp } from \'vue\'\nconst port = 8080\nconsole.log(\'started\')\nconst x = 1\nconst y = 3\n',
    patch: `diff --git a/src/main.ts b/src/main.ts
index 1234..5678 100644
--- a/src/main.ts
+++ b/src/main.ts
@@ -1,3 +1,4 @@
 import { createApp } from 'vue'
-const port = 3000
+const port = 8080
+console.log('started')
 const app = createApp({})
`,
  }

  it('fetches and renders monaco diff editor with navigation and edit controls (no side-by-side/copy/refresh)', async () => {
    const diffSpy = vi.spyOn(filesApi, 'getGitFileDiff').mockResolvedValue(sampleDiff)

    const wrapper = mount(DiffViewer, {
      props: {
        projectId: 1,
        filePath: 'src/main.ts',
        commitRef: 'a1b2c3d4e5f6',
        commitMessage: 'fix: update server port',
      },
    })

    await vi.waitFor(() => expect(wrapper.find('[data-test="monaco-diff-host"]').exists()).toBe(true))

    expect(diffSpy).toHaveBeenCalledWith(1, 'src/main.ts', 'a1b2c3d4e5f6', undefined)

    // Expect additions and deletions stats
    expect(wrapper.text()).toContain('+2')
    expect(wrapper.text()).toContain('-1')

    // Expect commit badge info
    expect(wrapper.text()).toContain('a1b2c3d')
    expect(wrapper.text()).toContain('fix: update server port')

    const diffHost = wrapper.find('[data-test="monaco-diff-host"]')
    expect(diffHost.attributes('data-language')).toBe('typescript')
    expect(diffHost.attributes('data-original')).toContain('const port = 3000')
    expect(diffHost.attributes('data-modified')).toContain('const port = 8080')
    expect(monacoTestRegistry.lastDiffEditor._options.unicodeHighlight).toEqual({ ambiguousCharacters: false })

    // Removed buttons should not exist
    expect(wrapper.find('[data-test="diff-toggle-mode-btn"]').exists()).toBe(false)
    expect(wrapper.text()).not.toContain('复制')
    expect(wrapper.text()).not.toContain('刷新')

    // Diff navigation buttons
    const prevBtn = wrapper.find('[data-test="diff-prev-btn"]')
    const nextBtn = wrapper.find('[data-test="diff-next-btn"]')
    expect(prevBtn.exists()).toBe(true)
    expect(nextBtn.exists()).toBe(true)
    expect(wrapper.find('[data-test="diff-nav-count"]').text()).toBe('1/2')

    await nextBtn.trigger('click')
    expect(wrapper.find('[data-test="diff-nav-count"]').text()).toBe('2/2')
    expect(diffHost.attributes('data-focused-line')).toBe('5')

    await prevBtn.trigger('click')
    expect(wrapper.find('[data-test="diff-nav-count"]').text()).toBe('1/2')
    expect(diffHost.attributes('data-focused-line')).toBe('2')

    wrapper.unmount()
  })

  it('switches to edit mode when file exists in workspace, or warns when deleted/missing', async () => {
    vi.spyOn(filesApi, 'getGitFileDiff').mockResolvedValue(sampleDiff)
    const contentSpy = vi.spyOn(filesApi, 'getFileContent').mockResolvedValue({
      path: 'src/main.ts',
      size: 100,
      lines: 5,
      mimeType: 'text/typescript',
      isBinary: false,
      content: sampleDiff.modifiedContent,
    })

    const wrapper = mount(DiffViewer, {
      props: {
        projectId: 1,
        filePath: 'src/main.ts',
      },
    })

    await vi.waitFor(() => expect(wrapper.find('[data-test="diff-edit-btn"]').exists()).toBe(true))
    await wrapper.find('[data-test="diff-edit-btn"]').trigger('click')

    await vi.waitFor(() => expect(wrapper.emitted('edit')).toBeTruthy())
    expect(contentSpy).toHaveBeenCalledWith(1, 'src/main.ts', undefined)

    // Missing file in workspace
    contentSpy.mockRejectedValueOnce(new Error('404 not found'))
    const warnSpy = vi.spyOn(ElMessage, 'warning').mockImplementation(() => ({ close: () => {} }) as any)

    await wrapper.find('[data-test="diff-edit-btn"]').trigger('click')
    await vi.waitFor(() => expect(warnSpy).toHaveBeenCalledWith('文件不存在，无法切换到编辑模式'))

    wrapper.unmount()
  })

  it('warns when trying to edit a deleted file diff', async () => {
    vi.spyOn(filesApi, 'getGitFileDiff').mockResolvedValue({
      ...sampleDiff,
      status: 'deleted',
      modifiedContent: '',
    })
    const warnSpy = vi.spyOn(ElMessage, 'warning').mockImplementation(() => ({ close: () => {} }) as any)

    const wrapper = mount(DiffViewer, {
      props: {
        projectId: 1,
        filePath: 'src/removed.ts',
      },
    })

    await vi.waitFor(() => expect(wrapper.find('[data-test="diff-edit-btn"]').exists()).toBe(true))
    await wrapper.find('[data-test="diff-edit-btn"]').trigger('click')

    expect(warnSpy).toHaveBeenCalledWith('文件已从工作区删除，无法切换到编辑模式')
    expect(wrapper.emitted('edit')).toBeFalsy()
    wrapper.unmount()
  })

  it('handles binary files with friendly notice', async () => {
    vi.spyOn(filesApi, 'getGitFileDiff').mockResolvedValue({
      path: 'assets/logo.png',
      status: 'modified',
      additions: 0,
      deletions: 0,
      isBinary: true,
      patch: 'Binary files a/assets/logo.png and b/assets/logo.png differ\n',
    })

    const wrapper = mount(DiffViewer, {
      props: {
        projectId: 1,
        filePath: 'assets/logo.png',
      },
    })

    await vi.waitFor(() => expect(wrapper.text()).toContain('二进制文件变更'))
    expect(wrapper.text()).toContain('无法在文本编辑器中展示二进制文件的差异')
    wrapper.unmount()
  })
})
