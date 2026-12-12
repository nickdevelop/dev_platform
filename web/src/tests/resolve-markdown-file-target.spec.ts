import { describe, expect, it } from 'vitest'
import { resolveMarkdownFileTarget } from '../features/chat/rendering/resolveMarkdownFileTarget'

describe('resolveMarkdownFileTarget', () => {
  it('resolves project-prefixed file:// URI with line anchor to relative path', () => {
    expect(
      resolveMarkdownFileTarget('file:///data/projects/app/src/main.ts#L42', [
        '/data/projects/app',
      ]),
    ).toEqual({
      path: 'src/main.ts',
      initialLine: 42,
    })
  })

  it('decodes URI segments and normalizes relative ./ paths', () => {
    expect(
      resolveMarkdownFileTarget('./docs/%E8%AE%BE%E8%AE%A1.md#15', ['/workspace/repo']),
    ).toEqual({
      path: 'docs/设计.md',
      initialLine: 15,
    })
  })

  it('preserves leading slash for external absolute paths outside candidate dirs', () => {
    expect(
      resolveMarkdownFileTarget('file:///etc/hosts', ['/workspace/repo']),
    ).toEqual({
      path: '/etc/hosts',
      initialLine: undefined,
    })
  })

  it('returns null for empty targets or exact directory root', () => {
    expect(resolveMarkdownFileTarget('', ['/workspace/repo'])).toBeNull()
    expect(resolveMarkdownFileTarget('/workspace/repo', ['/workspace/repo'])).toBeNull()
  })
})
