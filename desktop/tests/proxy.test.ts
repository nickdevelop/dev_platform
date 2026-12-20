import { describe, it, before, after } from 'node:test'
import * as assert from 'node:assert'
import * as http from 'node:http'
import * as net from 'node:net'
import * as fs from 'node:fs'
import * as path from 'node:path'
import * as os from 'node:os'
import { ConnectionProxy, ProxyManager } from '../src/main/proxy'
import { ConnectionStore } from '../src/main/connection-store'
import { LocalServiceManager } from '../src/main/service-manager'

function createMockServer(versionTag: string): Promise<{ server: http.Server; port: number; sseSockets: Set<net.Socket> }> {
  return new Promise((resolve) => {
    const sseSockets = new Set<net.Socket>()
    const server = http.createServer((req, res) => {
      if (req.url === '/api/health') {
        res.writeHead(200, { 'Content-Type': 'application/json' })
        res.end(JSON.stringify({ status: 'ok', version: versionTag }))
        return
      }
      if (req.url === '/mcp') {
        res.writeHead(200, { 'Content-Type': 'application/json' })
        res.end(JSON.stringify({ jsonrpc: '2.0', result: { ok: true, target: versionTag } }))
        return
      }
      if (req.url === '/api/sse') {
        res.writeHead(200, {
          'Content-Type': 'text/event-stream',
          'Cache-Control': 'no-cache',
          Connection: 'keep-alive',
        })
        res.write(`data: ${versionTag}\n\n`)
        if (res.socket) {
          sseSockets.add(res.socket)
          res.on('close', () => {
            if (res.socket) sseSockets.delete(res.socket)
          })
        }
        return
      }
      if (req.url === '/api/echo' && req.method === 'POST') {
        let body = ''
        req.on('data', (c) => (body += c))
        req.on('end', () => {
          res.writeHead(200, {
            'Content-Type': 'application/json',
            'X-Echo-Host': req.headers.host || '',
            'X-Echo-Origin': (req.headers.origin as string) || '',
          })
          res.end(JSON.stringify({ received: body, target: versionTag }))
        })
        return
      }
      res.writeHead(404)
      res.end('Not Found')
    })

    server.listen(0, '127.0.0.1', () => {
      const addr = server.address() as net.AddressInfo
      resolve({ server, port: addr.port, sseSockets })
    })
  })
}

function httpGet(targetUrl: string): Promise<{ status: number; headers: http.IncomingHttpHeaders; body: string }> {
  return new Promise((resolve, reject) => {
    http.get(targetUrl, (res) => {
      let body = ''
      res.on('data', (c) => (body += c))
      res.on('end', () => resolve({ status: res.statusCode || 0, headers: res.headers, body }))
    }).on('error', reject)
  })
}

describe('ProxyManager & ConnectionProxy', () => {
  let tempUserDataDir: string
  let tempWebDir: string
  let mockServerA: http.Server
  let mockPortA = 0
  let mockServerB: http.Server
  let mockPortB = 0
  let proxyManager: ProxyManager
  let store: ConnectionStore
  let serviceManager: LocalServiceManager

  before(async () => {
    tempUserDataDir = fs.mkdtempSync(path.join(os.tmpdir(), 'desktop-test-proxy-user-'))
    tempWebDir = fs.mkdtempSync(path.join(os.tmpdir(), 'desktop-test-proxy-web-'))

    fs.writeFileSync(path.join(tempWebDir, 'index.html'), '<!DOCTYPE html><html><body>Test UI</body></html>', 'utf-8')
    fs.writeFileSync(path.join(tempWebDir, 'test.js'), 'console.log("hello test");', 'utf-8')

    const srvA = await createMockServer('2.0.0-remote-a')
    mockServerA = srvA.server
    mockPortA = srvA.port

    const srvB = await createMockServer('2.0.0-remote-b')
    mockServerB = srvB.server
    mockPortB = srvB.port

    store = new ConnectionStore(tempUserDataDir)
    serviceManager = new LocalServiceManager()
    proxyManager = new ProxyManager(store, serviceManager, tempWebDir)
  })

  after(async () => {
    await proxyManager.stopAll()
    await new Promise<void>((resolve) => mockServerA.close(() => resolve()))
    await new Promise<void>((resolve) => mockServerB.close(() => resolve()))
    try {
      fs.rmSync(tempUserDataDir, { recursive: true, force: true })
      fs.rmSync(tempWebDir, { recursive: true, force: true })
    } catch {}
  })

  it('serves static assets from webDir and blocks path traversal', async () => {
    const localPort = await proxyManager.ensureProxy('local')
    assert.ok(localPort > 0)

    const jsRes = await httpGet(`http://127.0.0.1:${localPort}/test.js`)
    assert.strictEqual(jsRes.status, 200)
    assert.ok(jsRes.headers['content-type']?.includes('application/javascript'))
    assert.strictEqual(jsRes.body, 'console.log("hello test");')

    const spaRes = await httpGet(`http://127.0.0.1:${localPort}/projects/123/sessions`)
    assert.strictEqual(spaRes.status, 200)
    assert.ok(spaRes.headers['content-type']?.includes('text/html'))
    assert.ok(spaRes.body.includes('Test UI'))

    const traversalRes = await new Promise<{ status: number }>((resolve, reject) => {
      const req = http.request(
        { host: '127.0.0.1', port: localPort, path: '/..%2f..%2fetc%2fpasswd', method: 'GET' },
        (res) => {
          res.resume()
          res.on('end', () => resolve({ status: res.statusCode || 0 }))
        },
      )
      req.on('error', reject)
      req.end()
    })
    assert.strictEqual(traversalRes.status, 403)

    // Symlink pointing outside webDir must be rejected with 403.
    const outsideFile = path.join(tempUserDataDir, 'outside-secret.txt')
    fs.writeFileSync(outsideFile, 'secret', 'utf-8')
    const linkPath = path.join(tempWebDir, 'escape-link.txt')
    try {
      fs.symlinkSync(outsideFile, linkPath)
      const symlinkRes = await httpGet(`http://127.0.0.1:${localPort}/escape-link.txt`)
      assert.strictEqual(symlinkRes.status, 403)
    } finally {
      try {
        fs.unlinkSync(linkPath)
      } catch {}
    }
  })

  it('returns 503 when local service is not running', async () => {
    const localPort = await proxyManager.ensureProxy('local')
    const res = await httpGet(`http://127.0.0.1:${localPort}/api/health`)
    assert.strictEqual(res.status, 503)
    const parsed = JSON.parse(res.body)
    assert.strictEqual(parsed.error, 'service_unavailable')
  })

  it('forwards API and /mcp calls concurrently to distinct remote targets without cross-talk', async () => {
    const remA = store.saveConnection({
      name: '远程服 A',
      type: 'remote',
      url: `http://127.0.0.1:${mockPortA}`,
    })
    const remB = store.saveConnection({
      name: '远程服 B',
      type: 'remote',
      url: `http://127.0.0.1:${mockPortB}`,
    })

    const [portA, portB] = await Promise.all([
      proxyManager.ensureProxy(remA.id),
      proxyManager.ensureProxy(remB.id),
    ])

    assert.ok(portA > 0)
    assert.ok(portB > 0)
    assert.notStrictEqual(portA, portB)
    assert.strictEqual(proxyManager.getPort(remA.id), portA)
    assert.strictEqual(proxyManager.getPort(remB.id), portB)

    // Verify both proxies route independently and concurrently
    const [healthA, healthB, mcpA, mcpB] = await Promise.all([
      httpGet(`http://127.0.0.1:${portA}/api/health`),
      httpGet(`http://127.0.0.1:${portB}/api/health`),
      httpGet(`http://127.0.0.1:${portA}/mcp`),
      httpGet(`http://127.0.0.1:${portB}/mcp`),
    ])

    assert.strictEqual(JSON.parse(healthA.body).version, '2.0.0-remote-a')
    assert.strictEqual(JSON.parse(healthB.body).version, '2.0.0-remote-b')
    assert.strictEqual(JSON.parse(mcpA.body).result.target, '2.0.0-remote-a')
    assert.strictEqual(JSON.parse(mcpB.body).result.target, '2.0.0-remote-b')

    // Verify Host and Origin header rewriting
    const postRes = await new Promise<{ headers: http.IncomingHttpHeaders; body: any }>((resolve, reject) => {
      const req = http.request(
        `http://127.0.0.1:${portA}/api/echo`,
        {
          method: 'POST',
          headers: {
            'Content-Type': 'application/json',
            Origin: `http://127.0.0.1:${portA}`,
          },
        },
        (res) => {
          let body = ''
          res.on('data', (c) => (body += c))
          res.on('end', () => resolve({ headers: res.headers, body: JSON.parse(body) }))
        },
      )
      req.on('error', reject)
      req.write(JSON.stringify({ message: 'ping' }))
      req.end()
    })

    assert.strictEqual(postRes.body.target, '2.0.0-remote-a')
    assert.strictEqual(postRes.headers['x-echo-host'], `127.0.0.1:${mockPortA}`)
    assert.strictEqual(postRes.headers['x-echo-origin'], `http://127.0.0.1:${mockPortA}`)

    // Keep SSE open on both A and B, close A, and verify B stays alive
    let sseAClosed = false
    let sseBClosed = false
    await new Promise<void>((resolve) => {
      const reqA = http.get(`http://127.0.0.1:${portA}/api/sse`, (res) => {
        res.on('close', () => { sseAClosed = true })
        res.once('data', () => resolve())
      })
      reqA.on('error', () => { sseAClosed = true })
    })
    await new Promise<void>((resolve) => {
      const reqB = http.get(`http://127.0.0.1:${portB}/api/sse`, (res) => {
        res.on('close', () => { sseBClosed = true })
        res.once('data', () => resolve())
      })
      reqB.on('error', () => { sseBClosed = true })
    })

    await proxyManager.closeProxy(remA.id)
    assert.strictEqual(proxyManager.getPort(remA.id), null)
    assert.strictEqual(proxyManager.getPort(remB.id), portB)
    await new Promise((r) => setTimeout(r, 50))
    assert.strictEqual(sseAClosed, true)
    assert.strictEqual(sseBClosed, false)

    // B still serves requests cleanly
    const healthBAfter = await httpGet(`http://127.0.0.1:${portB}/api/health`)
    assert.strictEqual(JSON.parse(healthBAfter.body).version, '2.0.0-remote-b')
  })

  it('restarts proxy connections when remote URL is updated without affecting other connections', async () => {
    const rem = store.saveConnection({
      name: '可编辑远程服',
      type: 'remote',
      url: `http://127.0.0.1:${mockPortA}`,
    })
    const port = await proxyManager.ensureProxy(rem.id)

    let sseClosed = false
    await new Promise<void>((resolve) => {
      const req = http.get(`http://127.0.0.1:${port}/api/sse`, (res) => {
        res.on('close', () => { sseClosed = true })
        res.once('data', () => resolve())
      })
      req.on('error', () => { sseClosed = true })
    })

    store.saveConnection({
      id: rem.id,
      name: rem.name,
      type: 'remote',
      url: `http://127.0.0.1:${mockPortB}`,
    })
    const newPort = await proxyManager.restartProxy(rem.id)
    assert.strictEqual(newPort, port)
    await new Promise((r) => setTimeout(r, 50))
    assert.strictEqual(sseClosed, true)

    const health = await httpGet(`http://127.0.0.1:${newPort}/api/health`)
    assert.strictEqual(JSON.parse(health.body).version, '2.0.0-remote-b')
  })

  it('returns 502 instead of crashing when WebSocket upgrade upstream is unreachable', async () => {
    const unusedPort = await new Promise<number>((resolve) => {
      const s = net.createServer()
      s.listen(0, '127.0.0.1', () => {
        const port = (s.address() as net.AddressInfo).port
        s.close(() => resolve(port))
      })
    })

    const deadRemote = store.saveConnection({
      name: '不可达远程服',
      type: 'remote',
      url: `http://127.0.0.1:${unusedPort}`,
    })
    const port = await proxyManager.ensureProxy(deadRemote.id)

    const statusLine = await new Promise<string>((resolve, reject) => {
      const client = net.connect({ host: '127.0.0.1', port }, () => {
        client.write(
          `GET /api/terminal/ws/1 HTTP/1.1\r\nHost: 127.0.0.1:${port}\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\nSec-WebSocket-Version: 13\r\n\r\n`,
        )
      })
      let data = ''
      client.on('data', (chunk) => { data += chunk.toString('utf-8') })
      client.on('end', () => resolve(data))
      client.on('close', () => resolve(data))
      client.on('error', reject)
    })

    assert.ok(statusLine.startsWith('HTTP/1.1 502'), `expected 502 response, got: ${statusLine}`)
  })

  it('ConnectionProxy closes cleanly even with active SSE streams', async () => {
    const dedicatedProxy = new ConnectionProxy(
      () => ({ host: '127.0.0.1', port: mockPortA, isHttps: false, basePath: '', allowInsecureTls: false }),
      tempWebDir,
    )
    const port = await dedicatedProxy.start(0)

    await new Promise<void>((resolve) => {
      const req = http.get(`http://127.0.0.1:${port}/api/sse`, (res) => {
        assert.strictEqual(res.statusCode, 200)
        res.once('data', () => resolve())
      })
      req.on('error', () => {})
    })

    const stopTimeout = new Promise<never>((_, reject) =>
      setTimeout(() => reject(new Error('proxy.stop() hung with active SSE stream')), 2000),
    )
    await Promise.race([dedicatedProxy.stop(), stopTimeout])
  })
})
