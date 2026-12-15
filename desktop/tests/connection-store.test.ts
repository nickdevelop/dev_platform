import { describe, it, before, after } from 'node:test'
import * as assert from 'node:assert'
import * as fs from 'node:fs'
import * as path from 'node:path'
import * as os from 'node:os'
import { ConnectionStore } from '../src/main/connection-store'

describe('ConnectionStore', () => {
  let tempDir: string

  before(() => {
    tempDir = fs.mkdtempSync(path.join(os.tmpdir(), 'desktop-test-connections-'))
  })

  after(() => {
    try {
      fs.rmSync(tempDir, { recursive: true, force: true })
    } catch {}
  })

  it('initializes with default local connection, openIds, and shortcutConnectionId', () => {
    const store = new ConnectionStore(tempDir)
    const connections = store.getConnections()
    assert.strictEqual(connections.length, 1)
    assert.strictEqual(connections[0].id, 'local')
    assert.strictEqual(connections[0].type, 'local')
    assert.strictEqual(connections[0].name, '本地内置服务')

    const active = store.getActiveConnection()
    assert.strictEqual(active.id, 'local')
    assert.deepStrictEqual(store.getOpenIds(), ['local'])
    assert.strictEqual(store.getShortcutConnectionId(), 'local')
  })

  it('migrates legacy connections.json without openIds or shortcutConnectionId', () => {
    const legacyDir = fs.mkdtempSync(path.join(os.tmpdir(), 'desktop-test-legacy-'))
    try {
      fs.writeFileSync(
        path.join(legacyDir, 'connections.json'),
        JSON.stringify({
          activeId: 'rem-legacy',
          connections: [
            { id: 'local', name: '本地内置服务', type: 'local', createdAt: 1000 },
            { id: 'rem-legacy', name: '旧远程服', type: 'remote', url: 'http://10.0.0.1:8080', createdAt: 2000 },
          ],
        }),
        'utf-8',
      )

      const store = new ConnectionStore(legacyDir)
      assert.strictEqual(store.getActiveConnection().id, 'rem-legacy')
      assert.deepStrictEqual(store.getOpenIds(), ['rem-legacy'])
      assert.strictEqual(store.getShortcutConnectionId(), 'local')

      // Invalid openIds and missing activeId should sanitize cleanly
      fs.writeFileSync(
        path.join(legacyDir, 'connections.json'),
        JSON.stringify({
          activeId: 'rem-legacy',
          openIds: ['non-existent', 'local', 'local'],
          shortcutConnectionId: 'missing-shortcut',
          connections: [
            { id: 'local', name: '本地内置服务', type: 'local', createdAt: 1000 },
            { id: 'rem-legacy', name: '旧远程服', type: 'remote', url: 'http://10.0.0.1:8080', createdAt: 2000 },
          ],
        }),
        'utf-8',
      )

      const store2 = new ConnectionStore(legacyDir)
      assert.deepStrictEqual(store2.getOpenIds(), ['local', 'rem-legacy'])
      assert.strictEqual(store2.getShortcutConnectionId(), 'local')
    } finally {
      fs.rmSync(legacyDir, { recursive: true, force: true })
    }
  })

  it('saves and encrypts/decrypts token for remote connection', () => {
    const store = new ConnectionStore(tempDir)
    const saved = store.saveConnection({
      name: '研发服务器-A',
      type: 'remote',
      url: 'http://192.168.1.88:8080',
      token: 'secret-password-123',
    })

    assert.ok(saved.id)
    assert.strictEqual(saved.token, '***') // Sanitized

    const list = store.getConnections()
    assert.strictEqual(list.length, 2)
    const remote = list.find((c) => c.id === saved.id)
    assert.ok(remote)
    assert.strictEqual(remote.name, '研发服务器-A')
    assert.strictEqual(remote.token, '***')

    // Raw connection retrieves decrypted token
    const raw = store.getRawConnection(saved.id)
    assert.ok(raw)
    assert.strictEqual(raw.resolvedToken, 'secret-password-123')
  })

  it('opens, switches, and closes connections with proper active fallback', () => {
    const isolatedDir = fs.mkdtempSync(path.join(os.tmpdir(), 'desktop-test-open-close-'))
    try {
      const store = new ConnectionStore(isolatedDir)
      const rem1 = store.saveConnection({ name: '远程1', type: 'remote', url: 'http://rem1:8080' })
      const rem2 = store.saveConnection({ name: '远程2', type: 'remote', url: 'http://rem2:8080' })

      assert.strictEqual(store.openConnection(rem1.id), true)
      assert.strictEqual(store.openConnection(rem2.id), true)
      assert.deepStrictEqual(store.getOpenIds(), ['local', rem1.id, rem2.id])
      assert.strictEqual(store.getActiveConnection().id, rem2.id)
      assert.ok(store.getActiveConnection().lastConnectedAt)

      // Closing sole local when others exist is allowed; closing sole local alone is blocked
      const closeActive = store.closeConnection(rem2.id)
      assert.strictEqual(closeActive.closed, true)
      assert.strictEqual(closeActive.nextActiveId, rem1.id)
      assert.deepStrictEqual(store.getOpenIds(), ['local', rem1.id])

      // Close local while rem1 is still open
      const closeLocal = store.closeConnection('local')
      assert.strictEqual(closeLocal.closed, true)
      assert.deepStrictEqual(store.getOpenIds(), [rem1.id])

      // Close the last remaining remote -> auto-restores 'local'
      const closeLast = store.closeConnection(rem1.id)
      assert.strictEqual(closeLast.closed, true)
      assert.strictEqual(closeLast.nextActiveId, 'local')
      assert.deepStrictEqual(store.getOpenIds(), ['local'])

      // Cannot close the sole 'local' tab
      const closeSoleLocal = store.closeConnection('local')
      assert.strictEqual(closeSoleLocal.closed, false)
      assert.strictEqual(closeSoleLocal.nextActiveId, 'local')
    } finally {
      fs.rmSync(isolatedDir, { recursive: true, force: true })
    }
  })

  it('protects local connection from removal and cleans up openIds and shortcutConnectionId', () => {
    const isolatedDir = fs.mkdtempSync(path.join(os.tmpdir(), 'desktop-test-remove-'))
    try {
      const store = new ConnectionStore(isolatedDir)
      // Refuses to remove local
      const removedLocal = store.removeConnection('local')
      assert.strictEqual(removedLocal, false)

      const remote = store.saveConnection({
        name: '待删除服务器',
        type: 'remote',
        url: 'http://delete.me:8080',
      })

      store.openConnection(remote.id)
      assert.strictEqual(store.setShortcutConnectionId(remote.id), true)
      assert.strictEqual(store.getActiveConnection().id, remote.id)
      assert.strictEqual(store.getShortcutConnectionId(), remote.id)

      // Remove the currently active & shortcut remote connection
      const removedRemote = store.removeConnection(remote.id)
      assert.strictEqual(removedRemote, true)

      // Automatically falls back to local for both activeId and shortcutConnectionId
      assert.strictEqual(store.getActiveConnection().id, 'local')
      assert.strictEqual(store.getShortcutConnectionId(), 'local')
      assert.deepStrictEqual(store.getOpenIds(), ['local'])
    } finally {
      fs.rmSync(isolatedDir, { recursive: true, force: true })
    }
  })
})
